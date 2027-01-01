// Package session is src/lib/auth.ts: who is allowed to spend the machine's
// CPU.
//
// There is no user store. A session is a signed cookie carrying the identity
// the provider vouched for:
//
//	pixelforge_session = b64url(JSON{sub, email, name?, iat, exp}) "." b64url(HMAC-SHA256(secret, payload))
//
// with iat and exp in epoch milliseconds. The bytes are exactly the ones Node
// produced, so a cookie issued by either server is accepted by the other: a
// rollback to Node, or the cut to Go, signs nobody out.
package session

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/jsstr"
)

// CookieName is SESSION_COOKIE.
const CookieName = "pixelforge_session"

// Identity is OidcIdentity: who the provider says signed in. Name is nil when
// the provider sent none.
type Identity struct {
	SID   string `json:"-"`
	Sub   string
	Email string
	Name  *string
}

// Account is what a valid session says.
type Account struct {
	Sub   string
	Email string
	Name  *string
}

// Revocations answers whether a subject was revoked after a session was
// issued (internal/revocations.Store).
type Revocations interface {
	RevokedAfter(sub string, issuedAtMs float64) bool
}

// Sessions issues and reads the cookie.
type Sessions struct {
	secret  string // "" means nobody can sign in
	ttlMs   float64
	secure  bool
	revoked Revocations
	now     func() time.Time
}

// New builds the signer. secret is already validated (≥ 32 bytes) or "".
func New(secret string, ttlMs float64, secure bool, revoked Revocations) *Sessions {
	return &Sessions{secret: secret, ttlMs: ttlMs, secure: secure, revoked: revoked, now: time.Now}
}

// SetClock replaces the clock. For tests.
func (s *Sessions) SetClock(now func() time.Time) { s.now = now }

// HasSecret is whether a signing secret is configured.
func (s *Sessions) HasSecret() bool { return s.secret != "" }

func (s *Sessions) nowMs() float64 { return float64(s.now().UnixMilli()) }

func (s *Sessions) sign(payload string) string {
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// EditorTag binds an open editor to the account that loaded it, across
// reauthentication. Each page gets an independent tag. The purpose prefix
// cannot occur in a base64url cookie payload. A tag never grants access.
func (s *Sessions) EditorTag(sub string) string {
	if !s.HasSecret() || sub == "" {
		return ""
	}
	salt := rand.Text()
	return salt + ":" + s.sign("editor:"+salt+":"+sub)
}

func (s *Sessions) MatchesEditor(sub, tag string) bool {
	salt, proof, ok := strings.Cut(tag, ":")
	if !s.HasSecret() || sub == "" || !ok || salt == "" || len(tag) > 128 {
		return false
	}
	return hmac.Equal([]byte(proof), []byte(s.sign("editor:"+salt+":"+sub)))
}

// Issue is issueToken(identity): "" without a secret. The JSON is what
// JSON.stringify({...identity, iat, exp}) writes: keys in that order, name
// left out when absent.
func (s *Sessions) Issue(id Identity) string {
	if s.secret == "" {
		return ""
	}
	now := s.nowMs()
	sid := jsstr.Undefined
	if id.SID != "" {
		sid = id.SID
	}
	name := jsstr.Undefined
	if id.Name != nil {
		name = *id.Name
	}
	payload := base64.RawURLEncoding.EncodeToString([]byte(jsstr.Object(
		jsstr.Pair{Key: "sub", Value: id.Sub},
		jsstr.Pair{Key: "email", Value: id.Email},
		jsstr.Pair{Key: "name", Value: name},
		jsstr.Pair{Key: "sid", Value: sid},
		jsstr.Pair{Key: "iat", Value: now},
		jsstr.Pair{Key: "exp", Value: now + s.ttlMs},
	)))
	return payload + "." + s.sign(payload)
}

// Read is readToken(token): the account, or nil for anything that is not a
// valid, unexpired, unrevoked session of this secret.
func (s *Sessions) Read(token string) *Account {
	if s.secret == "" || token == "" {
		return nil
	}
	dot := strings.LastIndexByte(token, '.')
	if dot <= 0 {
		return nil
	}
	payload, provided := token[:dot], token[dot+1:]
	// Constant time: a normal comparison leaks the signature byte by byte.
	expected := s.sign(payload)
	if len(provided) != len(expected) || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		return nil
	}

	var parsed any
	if json.Unmarshal([]byte(jsstr.UTF8(DecodeBase64URL(payload))), &parsed) != nil {
		return nil
	}
	claims, ok := parsed.(map[string]any)
	if !ok {
		return nil // null threw, anything else has no .exp: both null
	}
	exp, ok := claims["exp"].(float64)
	if !ok || exp <= s.nowMs() {
		return nil
	}
	sub, okSub := claims["sub"].(string)
	email, okEmail := claims["email"].(string)
	if !okSub || sub == "" || jsstr.Len(sub) > 256 || !okEmail || email == "" || jsstr.Len(email) > 320 {
		return nil
	}
	var name *string
	if raw, present := claims["name"]; present {
		n, isString := raw.(string)
		if !isString || jsstr.Len(n) > 256 {
			return nil
		}
		name = &n
	}
	// Cookies issued before `iat` existed are dated by their expiry: one
	// session lifetime earlier. In the worst case that revokes too much.
	issued := exp - s.ttlMs
	if iat, ok := claims["iat"].(float64); ok {
		issued = iat
	}
	if s.revoked != nil && s.revoked.RevokedAfter(sub, issued) {
		return nil
	}
	return &Account{Sub: sub, Email: email, Name: name}
}

// MaxAge is cookieOptions.maxAge: whole seconds of the lifetime.
func (s *Sessions) MaxAge() int { return int(s.ttlMs / 1000) }

// Secure is whether cookies carry the Secure attribute (NODE_ENV=production).
func (s *Sessions) Secure() bool { return s.secure }

// DecodeBase64URL is Buffer.from(s, "base64url"), which is lenient: both
// alphabets are accepted, padding ends the data, and characters outside the
// alphabet (whitespace included) are skipped.
func DecodeBase64URL(s string) []byte {
	out := make([]byte, 0, len(s)*3/4)
	var acc uint32
	bits := 0
	for i := 0; i < len(s); i++ {
		var v byte
		switch c := s[i]; {
		case c >= 'A' && c <= 'Z':
			v = c - 'A'
		case c >= 'a' && c <= 'z':
			v = c - 'a' + 26
		case c >= '0' && c <= '9':
			v = c - '0' + 52
		case c == '+' || c == '-':
			v = 62
		case c == '/' || c == '_':
			v = 63
		case c == '=':
			return out
		default:
			continue
		}
		acc = acc<<6 | uint32(v)
		bits += 6
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(acc>>uint(bits)))
		}
	}
	return out
}
