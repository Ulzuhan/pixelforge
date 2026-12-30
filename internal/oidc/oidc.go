// Package oidc is src/lib/oidc.ts and src/lib/backchannel.ts: the
// authorization code flow with PKCE against any provider that publishes a
// discovery document, and verification of its back-channel logout tokens.
//
// No provider URL shapes live here. Every endpoint comes from
// `<issuer>/.well-known/openid-configuration`, and each one is then pointed
// at the address its caller can reach:
//
//	PUBLIC    where the browser is sent (authorization, end of session),
//	          the issuer's origin;
//	INTERNAL  where this server talks to the provider (discovery, token,
//	          userinfo, JWKS), PIXELFORGE_OIDC_INTERNAL_BASE or the public one.
//
// The paths are the provider's, the hosts are ours.
//
// The ID token is not signature-checked: it arrives from the token endpoint in
// a direct server-to-server call, the case where OIDC Core 3.1.3.7 allows
// skipping that check, and the user's details are read from /userinfo anyway.
//
// One Client per process, like the module-level caches of the Node files:
// the discovery document, the JWKS and the logout `jti`s already seen.
// (Ported first for TabUp; PixelForge's Node files are the same code.)
package oidc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/config"
	"github.com/Ulzuhan/pixelforge/internal/jsstr"
	"github.com/Ulzuhan/pixelforge/internal/sessioncheck"
)

const (
	// Timeout is OIDC_TIMEOUT_MS: what each request to the provider may take.
	Timeout = 10 * time.Second
	// discoveryTTL is how long a discovery document is trusted before it is
	// asked for again.
	discoveryTTL = 10 * time.Minute
	// maxDocument bounds what is read from the provider. Node read without a
	// bound; nothing a provider legitimately sends comes near this.
	maxDocument = 1 << 20
)

// Endpoints is OidcEndpoints: the provider's endpoints, already pointed at
// the address each caller uses.
type Endpoints struct {
	Authorization string
	Token         string
	UserInfo      string
	// EndSession and JWKS are "" when the provider advertises none.
	EndSession string
	JWKS       string
	// Issuers are the `iss` values accepted: the advertised one, and the
	// same seen through the public and the internal address. Tokens born
	// from the server-to-server exchange carry the internal one, because
	// that is the address they were asked for through.
	Issuers []string
}

// Client talks to one provider. The zero configuration (nil) is a server
// without a provider: Configured is false and nothing is ever fetched.
type Client struct {
	cfg     *config.OIDC
	timeout time.Duration
	http    *http.Client
	now     func() time.Time

	mu        sync.Mutex
	discovery *discovered
	jwks      *keySet
	seen      map[string]time.Time // logout jti → when it may be forgotten
}

type discovered struct {
	key   string
	at    time.Time
	value *Endpoints
}

// NewClient returns a client for cfg (nil: none configured). timeout bounds
// each request to the provider (Timeout in production; tests shorten it).
func NewClient(cfg *config.OIDC, timeout time.Duration) *Client {
	return &Client{
		cfg:     cfg,
		timeout: timeout,
		http:    &http.Client{},
		now:     time.Now,
		seen:    map[string]time.Time{},
	}
}

// SetClock replaces the clock. For tests.
func (c *Client) SetClock(now func() time.Time) { c.now = now }

// Configured is oidcConfigured().
func (c *Client) Configured() bool { return c != nil && c.cfg != nil }

// Config is the provider settings the client was built with (nil: none).
func (c *Client) Config() *config.OIDC {
	if c == nil {
		return nil
	}
	return c.cfg
}

// ForgetDiscovery is forgetDiscovery(): the next call asks the provider
// again. For tests.
func (c *Client) ForgetDiscovery() {
	c.mu.Lock()
	c.discovery = nil
	c.mu.Unlock()
}

var errNotConfigured = errors.New("oidc: no provider configured")

// Discover is discover(cfg): the provider's endpoints, cached for ten
// minutes. When asking again fails (the provider blinks, answers non-2xx or
// sends something that is not JSON) the last good answer keeps being used, so
// a hiccup does not take sign-in down; with nothing remembered the error
// goes up. A document that parses but lacks an endpoint is an error, cache or
// not.
func (c *Client) Discover(ctx context.Context) (*Endpoints, error) {
	if !c.Configured() {
		return nil, errNotConfigured
	}
	cfg := c.cfg
	key := cfg.Issuer + "|" + cfg.InternalOrigin

	c.mu.Lock()
	cached := c.discovery
	c.mu.Unlock()
	if cached != nil && cached.key == key && c.now().Sub(cached.at) < discoveryTTL {
		return cached.value, nil
	}

	// Asked over the internal address: same answer, and it stays local.
	internal, err := at(cfg.Issuer, cfg.InternalOrigin)
	if err != nil {
		return nil, err
	}
	doc, err := c.fetchJSON(ctx, strings.TrimRight(internal, "/")+"/.well-known/openid-configuration", c.timeout, "discovery")
	if err != nil {
		if cached != nil && cached.key == key {
			return cached.value, nil
		}
		return nil, err
	}
	if doc == nil {
		return nil, errors.New("discovery: the document is null")
	}
	fields, _ := doc.(map[string]any)

	need := func(name string) (string, error) {
		if v, ok := fields[name].(string); ok && v != "" {
			return v, nil
		}
		return "", fmt.Errorf("discovery: sin %s", name)
	}
	maybe := func(name string) string {
		v, _ := fields[name].(string)
		return v
	}
	// `typeof doc.issuer === "string"`: an empty string counts, and then
	// fails to parse below, as `new URL("")` did.
	advertised, isString := fields["issuer"].(string)
	if !isString {
		advertised = cfg.Issuer
	}

	e := &Endpoints{}
	steps := []struct {
		name   string
		origin string
		dst    *string
	}{
		{"authorization_endpoint", cfg.PublicOrigin, &e.Authorization},
		{"token_endpoint", cfg.InternalOrigin, &e.Token},
		{"userinfo_endpoint", cfg.InternalOrigin, &e.UserInfo},
	}
	for _, step := range steps {
		raw, err := need(step.name)
		if err != nil {
			return nil, err
		}
		if *step.dst, err = at(raw, step.origin); err != nil {
			return nil, err
		}
	}
	if raw := maybe("end_session_endpoint"); raw != "" {
		if e.EndSession, err = at(raw, cfg.PublicOrigin); err != nil {
			return nil, err
		}
	}
	if raw := maybe("jwks_uri"); raw != "" {
		if e.JWKS, err = at(raw, cfg.InternalOrigin); err != nil {
			return nil, err
		}
	}
	public, err := at(advertised, cfg.PublicOrigin)
	if err != nil {
		return nil, err
	}
	private, err := at(advertised, cfg.InternalOrigin)
	if err != nil {
		return nil, err
	}
	e.Issuers = unique(advertised, public, private)

	c.mu.Lock()
	c.discovery = &discovered{key: key, at: c.now(), value: e}
	c.mu.Unlock()
	return e, nil
}

// at re-points an endpoint at another origin, keeping its path, query and
// fragment: scheme, host AND port all come from the origin. (Node sets
// hostname and port separately because the `host` setter keeps the old port
// when the new value has none, which once sent browsers to the provider's
// internal port on its public name.)
func at(endpoint, origin string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid URL: %q", endpoint)
	}
	o := config.Origin(origin)
	if o == "" {
		return "", fmt.Errorf("invalid URL: %q", origin)
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	out := o + path
	if u.RawQuery != "" || u.ForceQuery {
		out += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		out += "#" + u.EscapedFragment()
	}
	return out, nil
}

func unique(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		dup := false
		for _, seen := range out {
			if seen == v {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, v)
		}
	}
	return out
}

// AuthorizeURL is authorizeUrl(cfg, {state, codeChallenge}): where the
// browser is sent to sign in, with the parameters in Node's order.
func (c *Client) AuthorizeURL(ctx context.Context, state, codeChallenge string) (string, error) {
	e, err := c.Discover(ctx)
	if err != nil {
		return "", err
	}
	return withParams(e.Authorization, [][2]string{
		{"client_id", c.cfg.ClientID},
		{"redirect_uri", c.cfg.RedirectURI},
		{"response_type", "code"},
		{"scope", "openid email profile"},
		{"state", state},
		{"code_challenge", codeChallenge},
		{"code_challenge_method", "S256"},
	}), nil
}

// withParams is `url.searchParams.set(...)` for each pair, then toString():
// a query the endpoint already had is kept, in its order, and re-serialised.
func withParams(endpoint string, pairs [][2]string) string {
	base, fragment, hasFragment := strings.Cut(endpoint, "#")
	base, query, _ := strings.Cut(base, "?")
	params := ParseQuery(query)
	for _, kv := range pairs {
		params.Set(kv[0], kv[1])
	}
	out := base + "?" + params.String()
	if hasFragment {
		out += "#" + fragment
	}
	return out
}

// EndSessionURL is endSessionUrl(cfg): the provider's end_session_endpoint
// on its public origin, or "" when it advertises none. Deliberately without
// post_logout_redirect_uri: going back to the app would need id_token_hint,
// i.e. keeping every session's id_token.
//
// It is the SessionEnder of internal/httpapi (POST /api/auth/logout).
func (c *Client) EndSessionURL(ctx context.Context) (string, error) {
	if !c.Configured() {
		return "", nil
	}
	e, err := c.Discover(ctx)
	if err != nil {
		return "", err
	}
	return e.EndSession, nil
}

// Identity is OidcIdentity: who the provider says signed in.
type Identity struct {
	SID string `json:"-"`
	Sub string
	// Email is lower-cased.
	Email string
	// Name is nil when the provider sent none.
	Name *string
}

// ExchangeCode is exchangeCode(cfg, {code, verifier}): the code for an access
// token at the token endpoint, then the person from /userinfo.
func (c *Client) ExchangeCode(ctx context.Context, code, verifier string) (Identity, error) {
	e, err := c.Discover(ctx)
	if err != nil {
		return Identity{}, err
	}

	form := &SearchParams{}
	form.Append("grant_type", "authorization_code")
	form.Append("code", code)
	form.Append("redirect_uri", c.cfg.RedirectURI)
	form.Append("client_id", c.cfg.ClientID)
	form.Append("client_secret", c.cfg.ClientSecret)
	form.Append("code_verifier", verifier)

	tokens, err := c.do(ctx, http.MethodPost, e.Token, form.String(), "", "token endpoint", true)
	if err != nil {
		return Identity{}, err
	}
	if tokens == nil {
		return Identity{}, errors.New("TypeError: Cannot read properties of null (reading 'access_token')")
	}
	fields, _ := tokens.(map[string]any)
	// `if (!tokens.access_token)`: any truthy value goes on, as a string.
	accessToken, isString := fields["access_token"].(string)
	if !isString {
		if !truthy(fields["access_token"]) {
			return Identity{}, errors.New("token endpoint: no access_token")
		}
		accessToken = ToString(fields["access_token"])
	} else if accessToken == "" {
		return Identity{}, errors.New("token endpoint: no access_token")
	}

	info, err := c.do(ctx, http.MethodGet, e.UserInfo, "", "Bearer "+accessToken, "userinfo", false)
	if err != nil {
		return Identity{}, err
	}
	if info == nil {
		return Identity{}, errors.New("TypeError: Cannot read properties of null (reading 'sub')")
	}
	claims, _ := info.(map[string]any)
	sub, okSub := claims["sub"].(string)
	email, okEmail := claims["email"].(string)
	rawName, hasName := claims["name"]
	name, okName := rawName.(string)
	if !okSub || sub == "" || !okEmail || email == "" || (hasName && !okName) {
		return Identity{}, errors.New("userinfo: missing sub or email")
	}
	id := Identity{
		Sub:   jsstr.Slice(sub, 256),
		Email: jsstr.Slice(jsstr.Lower(email), 320),
	}
	if hasName {
		n := jsstr.Slice(name, 256)
		id.Name = &n
	}
	id.SID = sessioncheck.SessionID(accessToken, id.Sub, c.cfg.ClientID)
	return id, nil
}

// truthy is JavaScript's Boolean(v) for a JSON value.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && x == x
	case string:
		return x != ""
	}
	return true // objects and arrays
}

// ToString is String(v) for a JSON value, as a template literal or
// URLSearchParams would write it.
func ToString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return jsstr.FormatNumber(x)
	case string:
		return x
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			if e != nil {
				parts[i] = ToString(e)
			}
		}
		return strings.Join(parts, ",")
	}
	return "[object Object]"
}

// fetchJSON is `fetch(url, {signal: AbortSignal.timeout(timeout)})` followed
// by `res.json()`, failing on a status outside 2xx.
func (c *Client) fetchJSON(ctx context.Context, target string, timeout time.Duration, what string) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, fmt.Errorf("%s: %d", what, res.StatusCode)
	}
	return readJSON(res.Body)
}

// do is one request of exchangeCode, with its own timeout like each fetch
// there. withText puts the provider's answer in the error, as the token
// endpoint's failure did.
func (c *Client) do(ctx context.Context, method, target, form, authorization, what string, withText bool) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var body io.Reader
	if form != "" {
		body = strings.NewReader(form)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	if form != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		if withText {
			text, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
			return nil, fmt.Errorf("%s: %d %s", what, res.StatusCode, ValidUTF8(text))
		}
		return nil, fmt.Errorf("%s: %d", what, res.StatusCode)
	}
	return readJSON(res.Body)
}

// readJSON is Body#json(): the text decoded as UTF-8 (a leading BOM
// dropped), then JSON.parse, which refuses anything after the value.
func readJSON(r io.Reader) (any, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxDocument+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxDocument {
		return nil, errors.New("the provider's answer is too large")
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	var v any
	if err := json.Unmarshal([]byte(ValidUTF8(raw)), &v); err != nil {
		return nil, err
	}
	return v, nil
}
