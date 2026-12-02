package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/jsstr"
)

// writeJSON is NextResponse.json(v, {status}) for a body already serialised
// as JSON.stringify would: `content-type: application/json`, no charset, no
// trailing newline.
func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// fail is NextResponse.json({error: message}, {status}).
func fail(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, jsstr.Object(jsstr.Pair{Key: "error", Value: message}))
}

// failRetry is fail with a Retry-After header.
func failRetry(w http.ResponseWriter, status int, message string, retryAfter int64) {
	w.Header().Set("Retry-After", strconv.FormatInt(retryAfter, 10))
	fail(w, status, message)
}

// redirect is `new NextResponse(null, {status, headers: {Location}})`.
func redirect(w http.ResponseWriter, status int, location string) {
	w.Header().Set("Location", location)
	w.WriteHeader(status)
}

// setCookie writes a Set-Cookie the way Next's ResponseCookies serialises
// one set with {httpOnly, secure, sameSite: "lax", path: "/", maxAge}:
//
//	name=<encodeURIComponent(value)>; Path=/; Expires=<now+maxAge>; Max-Age=<n>; [Secure; ]HttpOnly; SameSite=lax
func setCookie(w http.ResponseWriter, now time.Time, name, value string, maxAge int, secure bool) {
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte('=')
	b.WriteString(jsstr.EncodeURIComponent(value))
	b.WriteString("; Path=/")
	if maxAge != 0 {
		expires := time.UnixMilli(now.UnixMilli() + int64(maxAge)*1000).UTC()
		b.WriteString("; Expires=" + expires.Format(http.TimeFormat))
	}
	b.WriteString("; Max-Age=" + strconv.Itoa(maxAge))
	if secure {
		b.WriteString("; Secure")
	}
	b.WriteString("; HttpOnly; SameSite=lax")
	w.Header().Add("Set-Cookie", b.String())
}

// deleteCookie is cookies.delete(name): an empty value that expired in 1970.
func deleteCookie(w http.ResponseWriter, name string) {
	w.Header().Add("Set-Cookie", name+"=; Path=/; Expires=Thu, 01 Jan 1970 00:00:00 GMT")
}

// requestCookies is Next's RequestCookies: the Cookie header (several are
// joined with "; ", header bytes read as latin1) split on /; */, each value
// through decodeURIComponent (a pair that does not decode is skipped), a
// pair without "=" worth "true", and the LAST of a repeated name winning.
func requestCookies(r *http.Request) map[string]string {
	header := jsstr.Latin1(strings.Join(r.Header.Values("Cookie"), "; "))
	out := map[string]string{}
	for i, pair := range strings.Split(header, ";") {
		if i > 0 {
			pair = strings.TrimLeft(pair, " ")
		}
		if pair == "" {
			continue
		}
		at := strings.IndexByte(pair, '=')
		if at < 0 {
			out[pair] = "true"
			continue
		}
		value, err := jsstr.DecodeURIComponent(pair[at+1:])
		if err != nil {
			continue
		}
		out[pair[:at]] = value
	}
	return out
}
