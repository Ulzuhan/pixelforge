package httpapi

import (
	"net/http"
	"strings"

	"github.com/Ulzuhan/pixelforge/internal/config"
	"github.com/Ulzuhan/pixelforge/internal/jsstr"
	"github.com/Ulzuhan/pixelforge/internal/session"
)

// account is currentAccount(): the session of this request, or nil.
func (s *Server) account(r *http.Request) (*session.Account, error) {
	token := requestCookies(r)[session.CookieName]
	if s.checks != nil && token != "" {
		if revoked, err := s.revocations.CookieRevoked(token); err != nil || revoked {
			return nil, err
		}
	}
	a := s.sessions.Read(token)
	if a == nil {
		return nil, nil
	}
	active, err := s.checks.CheckCookie(r.Context(), a.Sub, token)
	if err != nil || !active {
		return nil, err
	}
	return a, nil
}

func sessionUnavailable(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Retry-After", "2")
	fail(w, http.StatusServiceUnavailable, "Session verification unavailable")
}

// sameOrigin is sameOrigin() of src/lib/request-security.ts; false is the
// 403 {"error":"Cross-origin request rejected"}.
//
//  1. Fetch Metadata first: two subdomains of one domain are "same-site" to
//     the browser and the cookie travels, so only same-origin or none (a
//     typed navigation) pass.
//  2. No Origin: no browser behind it, so no foreign cookie to abuse.
//  3. Otherwise the Origin must equal scheme://host, where host is
//     PIXELFORGE_PUBLIC_HOST or the Host header — never X-Forwarded-Host,
//     which the caller writes and the tunnel does not replace.
func (s *Server) sameOrigin(r *http.Request) bool {
	site := strings.Join(r.Header.Values("Sec-Fetch-Site"), ", ")
	if site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := strings.Join(r.Header.Values("Origin"), ", ")
	if origin == "" {
		return true
	}
	host := s.cfg.PublicHost
	if host == "" {
		host = r.Host
	}
	if host == "" {
		return false
	}
	parsed := config.Origin(origin)
	if parsed == "" {
		return false
	}
	return parsed == requestScheme(r)+"://"+host
}

// rejectCrossOrigin answers the 403 of sameOrigin.
func rejectCrossOrigin(w http.ResponseWriter) {
	fail(w, http.StatusForbidden, "Cross-origin request rejected")
}

// requestScheme is the protocol Next gave the request URL: https when
// X-Forwarded-Proto contains "https", or, with no such header, when the
// connection itself is TLS.
func requestScheme(r *http.Request) string {
	if xfp, ok := r.Header["X-Forwarded-Proto"]; ok {
		if strings.Contains(strings.Join(xfp, ", "), "https") {
			return "https"
		}
		return "http"
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

// clientIP is clientIp(): the last X-Forwarded-For entry (the one our own
// proxy appended), trimmed, or "direct".
func clientIP(r *http.Request) string {
	xff := jsstr.Latin1(strings.Join(r.Header.Values("X-Forwarded-For"), ", "))
	if xff == "" {
		return "direct"
	}
	parts := strings.Split(xff, ",")
	if last := jsstr.Trim(parts[len(parts)-1]); last != "" {
		return last
	}
	return "direct"
}
