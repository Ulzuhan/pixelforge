package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/config"
)

// securityHeaders are the `headers()` of next.config.ts, on every response.
var securityHeaders = [][2]string{
	{"X-Frame-Options", "DENY"},
	{"X-Content-Type-Options", "nosniff"},
	{"Referrer-Policy", "no-referrer"},
	{"Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()"},
	{"Cross-Origin-Opener-Policy", "same-origin"},
	{"Strict-Transport-Security", "max-age=31536000"},
}

// noStore is next.config's Cache-Control for /api/*, and src/proxy.ts's for
// pages.
const noStore = "no-store, no-cache, must-revalidate"

// requestTimeout is Node's server.requestTimeout: the whole request (headers
// and body) must arrive within it. Set per request instead of
// http.Server.ReadTimeout, which would also cancel a long job's context once
// it expired.
const requestTimeout = 5 * time.Minute

type nonceKey struct{}

// Nonce is the CSP nonce of this request ("" outside the middleware).
func Nonce(r *http.Request) string {
	n, _ := r.Context().Value(nonceKey{}).(string)
	return n
}

// newNonce is what src/proxy.ts made: base64 of a random UUID string.
func newNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	uuid := fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	return base64.StdEncoding.EncodeToString([]byte(uuid)), nil
}

// csp is the policy of src/proxy.ts. connect-src adds the provider's account
// session origin when OIDC is configured. ('unsafe-eval' was only for
// development; the standalone server never sent it.)
func (s *Server) csp(nonce string) string {
	connect := "connect-src 'self'"
	if s.cfg.OIDCConfigured() && s.cfg.AccountSessionURL != "" {
		if origin := config.Origin(s.cfg.AccountSessionURL); origin != "" {
			connect += " " + origin
		}
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'nonce-" + nonce + "' 'strict-dynamic'",
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' blob: data:",
		connect,
		"font-src 'self'",
		"object-src 'none'",
		"base-uri 'none'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; ")
}

// proxyExcluded is the negative lookahead of src/proxy.ts's matcher,
// `/((?!api|_next/static|_next/image|favicon.ico).*)`: these prefixes (with
// "." matching anything, as in the regexp) get no CSP and no proxy headers.
func proxyExcluded(path string) bool {
	rest := strings.TrimPrefix(path, "/")
	if strings.HasPrefix(rest, "api") || strings.HasPrefix(rest, "_next/static") || strings.HasPrefix(rest, "_next/image") {
		return true
	}
	return len(rest) >= len("favicon.ico") && rest[:7] == "favicon" && rest[8:11] == "ico"
}

// wantsProxy is the matcher of src/proxy.ts: every path but the excluded
// ones, and not on prefetches.
func wantsProxy(r *http.Request) bool {
	if proxyExcluded(r.URL.Path) {
		return false
	}
	if _, ok := r.Header["Next-Router-Prefetch"]; ok {
		return false
	}
	if r.Header.Get("Purpose") == "prefetch" {
		return false
	}
	return true
}

// isAPI is next.config's `/api/:path*`.
func isAPI(path string) bool { return path == "/api" || strings.HasPrefix(path, "/api/") }

// redirectTrailingSlash is Next's default `trailingSlash: false`: any path
// but "/" that ends in a slash is answered with a 308 to the same path
// without it, the query kept, and the target as the body.
func redirectTrailingSlash(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if p == "/" || !strings.HasSuffix(p, "/") {
		return false
	}
	target := strings.TrimRight(r.URL.EscapedPath(), "/")
	if target == "" {
		target = "/"
	}
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	h := w.Header()
	h.Set("Location", target)
	h.Set("Refresh", "0;url="+target)
	h["Content-Type"] = nil // as Next: no content type on the redirect
	w.WriteHeader(http.StatusPermanentRedirect)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(target))
	}
	return true
}

// serve is the middleware chain around the router: nonce, headers, the
// trailing-slash redirect, then the routes.
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	nonce, err := newNonce()
	if err != nil {
		s.logger.Printf("[pixelforge] nonce: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), nonceKey{}, nonce))
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(requestTimeout))

	h := w.Header()
	for _, kv := range securityHeaders {
		h.Set(kv[0], kv[1])
	}
	if redirectTrailingSlash(w, r) {
		return
	}
	if wantsProxy(r) {
		h.Set("Content-Security-Policy", s.csp(nonce))
		h.Set("Cache-Control", noStore)
		h.Set("Pragma", "no-cache")
		h.Set("Expires", "0")
	}
	if isAPI(r.URL.Path) {
		h.Set("Cache-Control", noStore)
	}
	s.mux.ServeHTTP(w, r)
}
