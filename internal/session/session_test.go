package session

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// testdata/node-cookies.json was produced by Node with issueToken()'s exact
// code (JSON.stringify({...identity, iat, exp}), base64url, HMAC-SHA256) and
// Date.now() fixed at nowMs:
//
//	const payload = Buffer.from(JSON.stringify({ ...identity, iat: now, exp: now + ttl })).toString("base64url");
//	`${payload}.${createHmac("sha256", key).update(payload).digest("base64url")}`
type vectors struct {
	Secret   string  `json:"secret"`
	NowMs    int64   `json:"nowMs"`
	TTLHours float64 `json:"ttlHours"`
	WithName struct {
		Token, Sub, Email, Name string
	} `json:"withName"`
	WithoutName struct {
		Token, Sub, Email string
	} `json:"withoutName"`
}

func load(t *testing.T) vectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/node-cookies.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

type noRevocations struct{}

func (noRevocations) RevokedAfter(string, float64) bool { return false }

type revokedBefore float64

func (r revokedBefore) RevokedAfter(_ string, issued float64) bool { return issued <= float64(r) }

func at(ms int64) func() time.Time { return func() time.Time { return time.UnixMilli(ms) } }

func TestIssueIsByteIdenticalToNode(t *testing.T) {
	v := load(t)
	s := New(v.Secret, v.TTLHours*3600*1000, false, noRevocations{})
	s.SetClock(at(v.NowMs))
	name := v.WithName.Name
	if got := s.Issue(Identity{Sub: v.WithName.Sub, Email: v.WithName.Email, Name: &name}); got != v.WithName.Token {
		t.Errorf("with name:\n got %s\nwant %s", got, v.WithName.Token)
	}
	if got := s.Issue(Identity{Sub: v.WithoutName.Sub, Email: v.WithoutName.Email}); got != v.WithoutName.Token {
		t.Errorf("without name:\n got %s\nwant %s", got, v.WithoutName.Token)
	}
}

func TestReadsNodeCookies(t *testing.T) {
	v := load(t)
	s := New(v.Secret, v.TTLHours*3600*1000, false, noRevocations{})
	s.SetClock(at(v.NowMs + 1000))
	a := s.Read(v.WithName.Token)
	if a == nil || a.Sub != v.WithName.Sub || a.Email != v.WithName.Email || a.Name == nil || *a.Name != v.WithName.Name {
		t.Fatalf("with name: %+v", a)
	}
	b := s.Read(v.WithoutName.Token)
	if b == nil || b.Sub != v.WithoutName.Sub || b.Name != nil {
		t.Fatalf("without name: %+v", b)
	}
	// Expired at exp, not after.
	s.SetClock(at(v.NowMs + 12*3600*1000))
	if s.Read(v.WithName.Token) != nil {
		t.Error("a cookie at its exp must be refused (exp <= now)")
	}
}

// sign mints a cookie value for any payload, as scripts/comun.mjs firmar().
func sign(secret string, claims any) string {
	raw, _ := json.Marshal(claims)
	payload := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// The rejections of scripts/test-auth.mjs, plus the limits of readToken.
func TestRejections(t *testing.T) {
	const secret = "secreto-de-pruebas-pixelforge-32-bytes-minimo"
	now := int64(1764660000000)
	s := New(secret, 12*3600*1000, false, noRevocations{})
	s.SetClock(at(now))
	good := sign(secret, map[string]any{"sub": "x", "email": "x@x.invalid", "exp": now + 3600_000})
	if s.Read(good) == nil {
		t.Fatal("the good cookie must be accepted")
	}
	long := func(n int) string {
		b := make([]rune, n)
		for i := range b {
			b[i] = 'a'
		}
		return string(b)
	}
	fox := "🦊" // two UTF-16 units
	payload, signature := good[:len(good)-44], good[len(good)-43:]
	cases := map[string]string{
		"signature changed": payload + "." + signature[:39] + "AAAA",
		"empty signature":   payload + ".",
		"no dot":            payload,
		"other secret":      sign("otro-secreto-otro-secreto-otro-secreto", map[string]any{"sub": "x", "email": "x@x.invalid", "exp": now + 3600_000}),
		"expired":           sign(secret, map[string]any{"sub": "x", "email": "x@x.invalid", "exp": now - 1000}),
		"no exp":            sign(secret, map[string]any{"sub": "x", "email": "x@x.invalid"}),
		"exp as text":       sign(secret, map[string]any{"sub": "x", "email": "x@x.invalid", "exp": "9999999999999"}),
		"no sub":            sign(secret, map[string]any{"email": "x@x.invalid", "exp": now + 3600_000}),
		"no email":          sign(secret, map[string]any{"sub": "x", "exp": now + 3600_000}),
		"not base64":        "nada.de-nada",
		"empty":             "",
		"null payload":      sign(secret, nil),
		"array payload":     sign(secret, []any{1}),
		"name null":         sign(secret, map[string]any{"sub": "x", "email": "x@x.invalid", "name": nil, "exp": now + 3600_000}),
		"name number":       sign(secret, map[string]any{"sub": "x", "email": "x@x.invalid", "name": 5, "exp": now + 3600_000}),
		"sub 257 units":     sign(secret, map[string]any{"sub": long(255) + fox, "email": "x@x.invalid", "exp": now + 3600_000}),
		"email 321":         sign(secret, map[string]any{"sub": "x", "email": long(321), "exp": now + 3600_000}),
		"name 257 units":    sign(secret, map[string]any{"sub": "x", "email": "x@x.invalid", "name": long(255) + fox, "exp": now + 3600_000}),
		"empty sub":         sign(secret, map[string]any{"sub": "", "email": "x@x.invalid", "exp": now + 3600_000}),
		"leading dot only":  ".abc",
	}
	for name, token := range cases {
		if a := s.Read(token); a != nil {
			t.Errorf("%s: accepted %+v", name, a)
		}
	}
	// At the limits, accepted.
	ok := sign(secret, map[string]any{"sub": long(254) + fox, "email": long(320), "name": long(256), "exp": now + 3600_000})
	if s.Read(ok) == nil {
		t.Error("256 units of sub and name, 320 of email, must be accepted")
	}
}

func TestRevocationUsesIatOrExpMinusTTL(t *testing.T) {
	const secret = "secreto-de-pruebas-pixelforge-32-bytes-minimo"
	now := int64(1764660000000)
	ttl := 12 * 3600 * 1000.0
	mark := float64(now - 5000)
	s := New(secret, ttl, false, revokedBefore(mark))
	s.SetClock(at(now))
	before := sign(secret, map[string]any{"sub": "x", "email": "e", "iat": mark, "exp": now + 3600_000})
	after := sign(secret, map[string]any{"sub": "x", "email": "e", "iat": mark + 1, "exp": now + 3600_000})
	if s.Read(before) != nil {
		t.Error("iat == mark is revoked (iat <= mark)")
	}
	if s.Read(after) == nil {
		t.Error("issued after the mark stays valid")
	}
	// Without iat: issued at exp − TTL.
	old := sign(secret, map[string]any{"sub": "x", "email": "e", "exp": mark + ttl})
	if s.Read(old) != nil {
		t.Error("exp − ttl == mark must count as revoked")
	}
	newer := sign(secret, map[string]any{"sub": "x", "email": "e", "exp": mark + ttl + 1})
	if s.Read(newer) == nil {
		t.Error("exp − ttl after the mark must be valid")
	}
}

func TestNoSecretNobodyIn(t *testing.T) {
	s := New("", 3600_000, false, nil)
	if s.Issue(Identity{Sub: "a", Email: "b"}) != "" || s.Read("a.b") != nil {
		t.Error("without a secret nothing is issued or read")
	}
}

func TestDecodeBase64URLIsLenient(t *testing.T) {
	for in, want := range map[string]string{"YWJj": "abc", "YW Jj": "abc", "YWI=YWI": "ab", "YW+/": "ao\xbf", "YW-_": "ao\xbf"} {
		if got := string(DecodeBase64URL(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
