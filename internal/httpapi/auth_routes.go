package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Ulzuhan/pixelforge/internal/jsstr"
	"github.com/Ulzuhan/pixelforge/internal/oidc"
	"github.com/Ulzuhan/pixelforge/internal/session"
	"github.com/Ulzuhan/pixelforge/internal/sessioncheck"
)

// oidcCookie keeps the PKCE verifier, the anti-CSRF state and where to
// return to while the browser is at the provider (ten minutes).
const (
	oidcCookie    = "pixelforge_oidc"
	oidcCookieTTL = 10 * 60
)

// query is request.nextUrl.searchParams.
func query(r *http.Request) *oidc.SearchParams { return oidc.ParseQuery(r.URL.RawQuery) }

// login is GET /api/auth/login: starts signing in against the provider.
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	nextRaw, _ := query(r).Get("next")
	next := oidc.SafeNext(nextRaw)

	account, err := s.account(r)
	if err != nil {
		sessionUnavailable(w)
		return
	}
	if account != nil {
		redirect(w, http.StatusFound, next)
		return
	}
	if !s.oidc.Configured() {
		fail(w, http.StatusServiceUnavailable, "Sign-in is not configured on this instance")
		return
	}

	verifier := oidc.NewVerifier()
	state := oidc.NewVerifier()
	target, err := s.oidc.AuthorizeURL(r.Context(), state, oidc.ChallengeFor(verifier))
	if err != nil {
		// Uncaught in Node: Next's bare 500.
		s.logger.Printf("[pixelforge] GET /api/auth/login: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	setCookie(w, s.now(), oidcCookie, jsstr.Object(
		jsstr.Pair{Key: "verifier", Value: verifier},
		jsstr.Pair{Key: "state", Value: state},
		jsstr.Pair{Key: "next", Value: next},
	), oidcCookieTTL, s.sessions.Secure())
	// NextResponse.redirect: 307.
	redirect(w, http.StatusTemporaryRedirect, target)
}

// callback is GET /api/auth/callback: the trip back from the provider.
// Anything that does not add up lands on the front page without a session,
// and without a detailed error.
func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	if !s.oidc.Configured() {
		redirect(w, http.StatusFound, "/")
		return
	}
	params := query(r)
	code, hasCode := params.Get("code")
	state, hasState := params.Get("state")

	stored := map[string]any{}
	if raw, ok := requestCookies(r)[oidcCookie]; ok && raw != "" {
		var parsed any
		if json.Unmarshal([]byte(raw), &parsed) == nil {
			if parsed == nil {
				// `stored.state` of null threw outside any try: Next's 500.
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			stored, _ = parsed.(map[string]any)
		}
	}

	failed := func() {
		deleteCookie(w, oidcCookie)
		redirect(w, http.StatusFound, "/?error=signin")
	}

	// The state has to match the one we issued: it is what stops somebody
	// from making us sign in with THEIR code.
	storedState, stateIsString := stored["state"].(string)
	if !hasCode || code == "" || !hasState || state == "" || !truthy(stored["state"]) ||
		!truthy(stored["verifier"]) || !stateIsString || state != storedState {
		failed()
		return
	}

	identity, err := s.oidc.ExchangeCode(r.Context(), code, oidc.ToString(stored["verifier"]))
	if err == nil && !s.sessions.HasSecret() {
		err = errors.New("PIXELFORGE_SESSION_SECRET is not set")
	}
	if err != nil {
		s.logger.Printf("[oidc callback] %v", err)
		failed()
		return
	}

	// safeNext(stored.next): a falsy value is "/", a non-string threw (500).
	next := "/"
	switch v := stored["next"].(type) {
	case string:
		next = oidc.SafeNext(v)
	default:
		if truthy(v) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}

	active, err := s.checks.NewSession(r.Context(), identity.Sub, identity.SID)
	if err != nil {
		deleteCookie(w, oidcCookie)
		sessionUnavailable(w)
		return
	}
	if !active {
		failed()
		return
	}
	if s.checks == nil {
		identity.SID = ""
	}
	token := s.sessions.Issue(session.Identity{SID: identity.SID, Sub: identity.Sub, Email: identity.Email, Name: identity.Name})
	setCookie(w, s.now(), session.CookieName, token, s.sessions.MaxAge(), s.sessions.Secure())
	deleteCookie(w, oidcCookie)
	redirect(w, http.StatusFound, next)
}

// truthy is Boolean(v) for a JSON value (undefined is nil too).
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
	return true
}

// logout is POST /api/auth/logout: ends the session here and hands back the
// provider's end-session URL, so that signing in again asks for credentials.
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		rejectCrossOrigin(w)
		return
	}
	deleteCookie(w, session.CookieName)
	if token := requestCookies(r)[session.CookieName]; s.checks != nil && token != "" {
		revoked, err := s.revocations.CookieRevoked(token)
		if err != nil || (!revoked && s.sessions.Read(token) != nil && s.revocations.Revoke(sessioncheck.CookieMark(token)) != nil) {
			sessionUnavailable(w)
			return
		}
	}

	next := "/?signed_out=1"
	if s.oidc.Configured() {
		// A provider that does not advertise it, or cannot be asked, still
		// leaves the user signed out here.
		if url, err := s.oidc.EndSessionURL(r.Context()); err == nil && url != "" {
			next = url
		}
	}
	writeJSON(w, http.StatusOK, jsstr.Object(jsstr.Pair{Key: "ok", Value: true}, jsstr.Pair{Key: "next", Value: next}))
}

// backchannelBodyLimit is LIMITE_CUERPO: a logout token is a few hundred
// bytes, and this endpoint is public by definition.
const backchannelBodyLimit = 16 * 1024

// backchannelLogout is POST /api/auth/backchannel-logout: the provider says a
// session of its own ended. The session here is a signed cookie, so the
// person is marked in the revocation list and their cookies stop working.
// 200 when handled, 400 for a token not to believe, 503 when we could not
// check it or record it (the provider retries).
func (s *Server) backchannelLogout(w http.ResponseWriter, r *http.Request) {
	if !s.oidc.Configured() {
		fail(w, http.StatusNotFound, "not_configured")
		return
	}
	if !strings.Contains(strings.Join(r.Header.Values("Content-Type"), ", "), "application/x-www-form-urlencoded") {
		fail(w, http.StatusBadRequest, "unsupported_media_type")
		return
	}
	// The header AND what arrives: Content-Length is the caller's to lie in.
	if r.ContentLength > backchannelBodyLimit {
		fail(w, http.StatusRequestEntityTooLarge, "payload_too_large")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, backchannelBodyLimit+1))
	if err != nil {
		// The body stream failed: the read threw in Node, Next's bare 500.
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if len(body) > backchannelBodyLimit {
		fail(w, http.StatusRequestEntityTooLarge, "payload_too_large")
		return
	}

	token, _ := oidc.NewSearchParams(jsstr.UTF8(body)).Get("logout_token")
	if token == "" {
		fail(w, http.StatusBadRequest, "missing logout_token")
		return
	}
	notice, err := s.oidc.VerifyLogout(r.Context(), token)
	if err != nil {
		s.logger.Printf("[pixelforge] backchannel-logout: %v", err)
		fail(w, http.StatusServiceUnavailable, "verification unavailable")
		return
	}
	if notice == nil {
		fail(w, http.StatusBadRequest, "invalid logout_token")
		return
	}
	if notice.Sub != "" {
		if err := s.revocations.Revoke(notice.Sub); err != nil {
			s.logger.Printf("[pixelforge] backchannel-logout: revocation not recorded: %v", err)
			fail(w, http.StatusServiceUnavailable, "could not record revocation")
			return
		}
	}
	writeJSON(w, http.StatusOK, `{"ok":true}`)
}
