// Package config reads the environment once, at start-up, with the same
// variables, defaults and quirks as the Node server.
//
// Node read most of these on every call; a running process never sees its
// environment change, so reading them once gives the same answer. Where
// Node's parsing has a quirk that changes behaviour (an empty
// PIXELFORGE_SESSION_TTL_HOURS is one hour, not twelve), the quirk is kept: a
// deployment upgraded to this binary must behave as it did.
package config

import (
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/jsstr"
)

// MiB is 1024×1024 bytes.
const MiB = 1024 * 1024

// MaxUploadBytes is MAX_UPLOAD_BYTES of src/lib/request-security.ts: the file
// limit of the multipart parser. MaxMultipartOverhead is what a body may add
// on top before Content-Length alone refuses it.
const (
	MaxUploadBytes       = 50 * MiB
	MaxMultipartOverhead = 1 * MiB
)

// OIDC is oidcConfig() of src/lib/oidc.ts. Nil in Config when the provider is
// not (completely) configured.
type OIDC struct {
	// Issuer is the public issuer URL, without trailing slashes.
	Issuer string
	// PublicOrigin is where the browser is sent, derived from the issuer.
	PublicOrigin string
	// InternalOrigin is where this server talks to the provider.
	InternalOrigin string
	ClientID       string
	ClientSecret   string
	RedirectURI    string
}

// Queue limits shared worker slots and per-account turns.
type Queue struct {
	MaxJobs  int           // PIXELFORGE_MAX_JOBS, 1..16, default 1
	MaxQueue int           // PIXELFORGE_MAX_QUEUE, 1..100, default 12
	Poll     time.Duration // PIXELFORGE_MEM_POLL_MS, 100..15000, default 1500
	MaxWait  time.Duration // PIXELFORGE_MAX_WAIT_MS, 500..600000, default 90000
	// MinMemMiB is PIXELFORGE_MIN_MEM_AVAILABLE_MB (0..65536, default 1024):
	// the host's MemAvailable needed to start a job. 0 disables the check.
	MinMemMiB int
	// MinCgroupMiB is PIXELFORGE_MIN_CGROUP_FREE_MB (0..65536, default 768):
	// memory.max − memory.current of the cgroup. 0 disables the check.
	MinCgroupMiB int
}

// Config is every setting the server reads from its environment.
type Config struct {
	// Addr is HOSTNAME:PORT, as the Next standalone server read them
	// (defaults 0.0.0.0 and 3000; the image sets PORT=3458).
	Addr string
	// Port alone, for the health subcommand.
	Port string

	// Production is NODE_ENV=production, which is what marks the cookies
	// Secure. (The Next standalone server forced it; the image sets it.)
	Production bool

	// SessionSecret is PIXELFORGE_SESSION_SECRET, trimmed; "" when unset or
	// shorter than 32 bytes, and then nobody can sign in.
	SessionSecret string
	// SessionTTLMs is PIXELFORGE_SESSION_TTL_HOURS clamped to 1..24 hours,
	// in milliseconds (a float, as in Node: 1.5 hours is allowed).
	SessionTTLMs float64

	OIDC *OIDC
	// EnrollURL, AccountURL and AccountSessionURL are the validated links to
	// the provider ("" when unset or invalid).
	EnrollURL         string
	AccountURL        string
	AccountSessionURL string

	// PublicHost is PIXELFORGE_PUBLIC_HOST: the host the origin check compares
	// against instead of the Host header, and the origin of robots/sitemap.
	PublicHost string
	// FooterLinks is KAICORP_FOOTER_LINKS set to anything.
	FooterLinks bool

	// TmpDir is PIXELFORGE_TMP_DIR or .pixelforge-tmp in the working
	// directory: one 0700 directory per job lives here while it runs.
	TmpDir string
	// Python is PIXELFORGE_PYTHON, or ~/.pixelforge-venv/bin/python3.
	Python string
	// Processor is python/process.py in the working directory.
	Processor string

	MaxOutputBytes     int64 // PIXELFORGE_MAX_OUTPUT_BYTES, default 256 MiB, max 512 MiB
	MaxPixels          int64 // PIXELFORGE_MAX_PIXELS, default 40 M, max 100 M
	MaxRequestsPerHour int   // PIXELFORGE_MAX_REQUESTS_PER_HOUR, default 30, max 1000

	Queue Queue

	// StateDir holds revocaciones.json: PIXELFORGE_STATE_DIR, or
	// ${U2NET_HOME:-/models}/estado.
	StateDir string
	// ModelsDir is U2NET_HOME (untrimmed, as the entrypoint read it) or
	// /models: where the four ONNX models are kept.
	ModelsDir string
	// DrainDir is PIXELFORGE_DRAIN_DIR: the private directory of the drain
	// socket. "" disables it.
	DrainDir string

	// ShutdownBudget is PIXELFORGE_SHUTDOWN_MS (default 8000, 200..30000):
	// everything a SIGTERM may take, inside the container's 10 s.
	ShutdownBudget time.Duration
}

// Lookup is os.LookupEnv, replaceable in tests.
type Lookup func(string) (string, bool)

// Load reads the process environment.
func Load() (Config, error) { return LoadFrom(os.LookupEnv) }

// LoadFrom reads the environment through lookup.
func LoadFrom(lookup Lookup) (Config, error) {
	env := func(name string) string { v, _ := lookup(name); return v }
	trim := func(name string) string { return jsstr.Trim(env(name)) }
	c := Config{}

	host := env("HOSTNAME")
	if host == "" {
		host = "0.0.0.0"
	}
	// parseInt(process.env.PORT, 10) || 3000
	c.Port = "3000"
	if p, ok := parseIntPrefix(env("PORT")); ok && p != 0 {
		c.Port = strconv.FormatInt(p, 10)
	}
	c.Addr = net.JoinHostPort(host, c.Port)
	c.Production = env("NODE_ENV") == "production"

	if s := trim("PIXELFORGE_SESSION_SECRET"); len(s) >= 32 {
		c.SessionSecret = s
	}
	c.SessionTTLMs = sessionTTLHours(lookup) * 60 * 60 * 1000

	c.OIDC = oidcConfig(env)
	c.EnrollURL = ExternalURL(env("PIXELFORGE_ENROLL_URL"))
	c.AccountURL = ExternalURL(env("PIXELFORGE_ACCOUNT_URL"))
	c.AccountSessionURL = ExternalURL(env("PIXELFORGE_ACCOUNT_SESSION_URL"))
	c.PublicHost = trim("PIXELFORGE_PUBLIC_HOST")
	c.FooterLinks = trim("KAICORP_FOOTER_LINKS") != ""

	cwd, err := os.Getwd()
	if err != nil {
		return c, err
	}
	c.TmpDir = firstNonEmpty(trim("PIXELFORGE_TMP_DIR"), filepath.Join(cwd, ".pixelforge-tmp"))
	home := env("HOME")
	if home == "" {
		home = "/nonexistent"
	}
	c.Python = firstNonEmpty(trim("PIXELFORGE_PYTHON"), filepath.Join(home, ".pixelforge-venv", "bin", "python3"))
	c.Processor = filepath.Join(cwd, "python", "process.py")

	c.MaxOutputBytes = int64(PositiveInt(env, "PIXELFORGE_MAX_OUTPUT_BYTES", 256*MiB, 512*MiB))
	c.MaxPixels = int64(PositiveInt(env, "PIXELFORGE_MAX_PIXELS", 40_000_000, 100_000_000))
	c.MaxRequestsPerHour = PositiveInt(env, "PIXELFORGE_MAX_REQUESTS_PER_HOUR", 30, 1000)

	c.Queue = Queue{
		MaxJobs:      envInt(lookup, "PIXELFORGE_MAX_JOBS", 1, 1, 16),
		MaxQueue:     envInt(lookup, "PIXELFORGE_MAX_QUEUE", 12, 1, 100),
		Poll:         time.Duration(envInt(lookup, "PIXELFORGE_MEM_POLL_MS", 1500, 100, 15000)) * time.Millisecond,
		MaxWait:      time.Duration(envInt(lookup, "PIXELFORGE_MAX_WAIT_MS", 90000, 500, 600000)) * time.Millisecond,
		MinMemMiB:    envInt(lookup, "PIXELFORGE_MIN_MEM_AVAILABLE_MB", 1024, 0, 65536),
		MinCgroupMiB: envInt(lookup, "PIXELFORGE_MIN_CGROUP_FREE_MB", 768, 0, 65536),
	}

	c.StateDir = firstNonEmpty(trim("PIXELFORGE_STATE_DIR"),
		filepath.Join(firstNonEmpty(trim("U2NET_HOME"), "/models"), "estado"))
	c.ModelsDir = firstNonEmpty(env("U2NET_HOME"), "/models")

	c.DrainDir = env("PIXELFORGE_DRAIN_DIR")
	if c.DrainDir != "" {
		sock := filepath.Join(c.DrainDir, "control.sock")
		if !filepath.IsAbs(c.DrainDir) || len(sock) > 100 {
			return c, fmt.Errorf("Invalid private drain directory")
		}
	}

	c.ShutdownBudget = 8 * time.Second
	if raw := trim("PIXELFORGE_SHUTDOWN_MS"); raw != "" {
		if n := jsstr.Number(raw); jsstr.IsFinite(n) {
			c.ShutdownBudget = min(30*time.Second, max(200*time.Millisecond, time.Duration(n)*time.Millisecond))
		}
	}
	return c, nil
}

// OIDCConfigured is oidcConfigured().
func (c Config) OIDCConfigured() bool { return c.OIDC != nil }

// PositiveInt is positiveInt() of src/lib/request-security.ts:
// `Number(process.env[name])`, kept when it is a safe integer in 1..max.
// Unset is NaN and an empty value is 0: both fall back.
func PositiveInt(env func(string) string, name string, fallback, maxValue int) int {
	raw := env(name)
	if raw == "" {
		return fallback
	}
	n := jsstr.Number(raw)
	if jsstr.IsSafeInteger(n) && n > 0 && n <= float64(maxValue) {
		return int(n)
	}
	return fallback
}

// envInt is leerEnteroEnv() of src/lib/turnos.ts: unset or blank is the
// default; otherwise Number(raw) when it is a safe integer within min..max.
func envInt(lookup Lookup, name string, fallback, lo, hi int) int {
	raw, ok := lookup(name)
	if !ok || jsstr.Trim(raw) == "" {
		return fallback
	}
	n := jsstr.Number(raw)
	if jsstr.IsSafeInteger(n) && n >= float64(lo) && n <= float64(hi) {
		return int(n)
	}
	return fallback
}

// sessionTTLHours is `Number(process.env.PIXELFORGE_SESSION_TTL_HOURS ?? 12)`
// clamped to 1..24; NaN is 12. `??` only replaces a missing variable, so an
// empty one is Number("") = 0, clamped to one hour.
func sessionTTLHours(lookup Lookup) float64 {
	raw, ok := lookup("PIXELFORGE_SESSION_TTL_HOURS")
	if !ok {
		return 12
	}
	n := jsstr.Number(raw)
	if !jsstr.IsFinite(n) {
		return 12
	}
	return math.Min(24, math.Max(1, n))
}

// oidcConfig is oidcConfig() of src/lib/oidc.ts.
func oidcConfig(env func(string) string) *OIDC {
	clientID := jsstr.Trim(env("PIXELFORGE_OIDC_CLIENT_ID"))
	clientSecret := jsstr.Trim(env("PIXELFORGE_OIDC_CLIENT_SECRET"))
	issuer := validURL(jsstr.Trim(env("PIXELFORGE_OIDC_ISSUER")), false)
	internalRaw := jsstr.Trim(env("PIXELFORGE_OIDC_INTERNAL_BASE"))
	if internalRaw == "" && issuer != "" {
		internalRaw = Origin(issuer)
	}
	internal := validURL(internalRaw, true)
	redirect := validURL(jsstr.Trim(env("PIXELFORGE_OIDC_REDIRECT_URI")), false)
	if clientID == "" || clientSecret == "" || issuer == "" || internal == "" || redirect == "" {
		return nil
	}
	return &OIDC{
		Issuer:         issuer,
		PublicOrigin:   Origin(issuer),
		InternalOrigin: internal,
		ClientID:       clientID,
		ClientSecret:   clientSecret,
		RedirectURI:    redirect,
	}
}

// validURL is validUrl() of src/lib/oidc.ts: https (or http on loopback, or
// anywhere when allowHTTP: the internal leg), no credentials, query or
// fragment, serialised and without trailing slashes. "" when invalid.
func validURL(raw string, allowHTTP bool) string {
	if raw == "" {
		return ""
	}
	u, err := parseAbsolute(jsstr.Trim(raw))
	if err != nil {
		return ""
	}
	loopback := isLoopbackHostname(u)
	if u.Scheme != "https" && !((allowHTTP || loopback) && u.Scheme == "http") {
		return ""
	}
	// `url.search` and `url.hash` are "" for a bare "?" or "#", as here.
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return strings.TrimRight(serialize(u), "/")
}

// ExternalURL is enlaceExterno() of src/lib/oidc.ts, the rule for the links
// that leave the app towards the provider (enrolment, account page): https,
// or http on loopback, without credentials. "" when unset or invalid.
func ExternalURL(raw string) string {
	v := jsstr.Trim(raw)
	if v == "" {
		return ""
	}
	u, err := parseAbsolute(v)
	if err != nil {
		return ""
	}
	if u.Scheme != "https" && !(isLoopbackHostname(u) && u.Scheme == "http") {
		return ""
	}
	if u.User != nil {
		return ""
	}
	return serialize(u)
}

// Origin is `new URL(raw).origin`, or "" where JavaScript gives "null" or
// throws.
func Origin(raw string) string {
	u, err := parseAbsolute(raw)
	if err != nil {
		return ""
	}
	return originOf(u)
}

var defaultPorts = map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443", "ftp": "21"}

func originOf(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	def, special := defaultPorts[scheme]
	if !special || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if p := u.Port(); p != "" && p != def {
		p = strings.TrimLeft(p, "0")
		if p == "" {
			p = "0"
		}
		if p != def {
			host += ":" + p
		}
	}
	return scheme + "://" + host
}

// serialize approximates the WHATWG URL serialiser for the URLs this file
// handles: lower-case scheme and host, default port dropped, "/" for an
// empty path.
func serialize(u *url.URL) string {
	out := originOf(u)
	if out == "" {
		return u.String()
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	out += path
	if u.RawQuery != "" || u.ForceQuery {
		out += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		out += "#" + u.EscapedFragment()
	}
	return out
}

func parseAbsolute(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "" || (u.Host == "" && defaultPorts[strings.ToLower(u.Scheme)] != "") {
		return nil, fmt.Errorf("not an absolute URL: %q", raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	return u, nil
}

// isLoopbackHostname mirrors `url.hostname === "127.0.0.1" || "localhost" ||
// "::1"`. WHATWG keeps the brackets of an IPv6 hostname, so "[::1]" never
// matched in Node, and does not match here.
func isLoopbackHostname(u *url.URL) bool {
	h := strings.ToLower(u.Hostname())
	return h == "127.0.0.1" || h == "localhost"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// parseIntPrefix is parseInt(s, 10): leading whitespace, an optional sign,
// then as many digits as there are.
func parseIntPrefix(s string) (int64, bool) {
	s = jsstr.Trim(s)
	i := 0
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0, false
	}
	n, err := strconv.ParseInt(s[start:i], 10, 64)
	if err != nil {
		return 0, false
	}
	if neg {
		n = -n
	}
	return n, true
}
