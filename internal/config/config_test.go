package config

import (
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, env map[string]string) Config {
	t.Helper()
	c, err := LoadFrom(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDefaults(t *testing.T) {
	c := load(t, map[string]string{})
	if c.Addr != "0.0.0.0:3000" || c.Production || c.SessionSecret != "" || c.OIDC != nil {
		t.Errorf("%+v", c)
	}
	if c.SessionTTLMs != 12*3600*1000 || c.MaxOutputBytes != 256*MiB || c.MaxPixels != 40_000_000 || c.MaxRequestsPerHour != 30 {
		t.Errorf("limits %+v", c)
	}
	q := c.Queue
	if q.MaxJobs != 1 || q.MaxQueue != 12 || q.Poll != 1500*time.Millisecond || q.MaxWait != 90*time.Second || q.MinMemMiB != 1024 || q.MinCgroupMiB != 768 {
		t.Errorf("queue %+v", q)
	}
	if c.StateDir != "/models/estado" || c.ModelsDir != "/models" || c.DrainDir != "" || c.ShutdownBudget != 8*time.Second {
		t.Errorf("dirs %+v", c)
	}
	if !strings.HasSuffix(c.TmpDir, "/.pixelforge-tmp") || !strings.HasSuffix(c.Python, "/.pixelforge-venv/bin/python3") || !strings.HasSuffix(c.Processor, "/python/process.py") {
		t.Errorf("paths %q %q %q", c.TmpDir, c.Python, c.Processor)
	}
}

func TestNodeQuirks(t *testing.T) {
	cases := []struct {
		env  map[string]string
		ttl  float64
		port string
	}{
		{map[string]string{"PIXELFORGE_SESSION_TTL_HOURS": ""}, 1, "3000"},      // Number("") = 0 → 1 h
		{map[string]string{"PIXELFORGE_SESSION_TTL_HOURS": "abc"}, 12, "3000"},  // NaN → 12
		{map[string]string{"PIXELFORGE_SESSION_TTL_HOURS": "99"}, 24, "3000"},   // clamped
		{map[string]string{"PIXELFORGE_SESSION_TTL_HOURS": "1.5"}, 1.5, "3000"}, // fractions allowed
		{map[string]string{"PORT": "3458abc"}, 12, "3458"},                      // parseInt
		{map[string]string{"PORT": "0"}, 12, "3000"},                            // || 3000
	}
	for _, c := range cases {
		got := load(t, c.env)
		if got.SessionTTLMs != c.ttl*3600*1000 || got.Port != c.port {
			t.Errorf("%v: ttl %v port %s", c.env, got.SessionTTLMs, got.Port)
		}
	}
	// positiveInt: unset NaN, "" 0, not safe, out of range → fallback.
	for raw, want := range map[string]int{"": 30, "0": 30, "-1": 30, "1.5": 30, "1001": 30, "1000": 1000, " 0x10 ": 16} {
		if got := load(t, map[string]string{"PIXELFORGE_MAX_REQUESTS_PER_HOUR": raw}).MaxRequestsPerHour; got != want {
			t.Errorf("requests %q: %d, want %d", raw, got, want)
		}
	}
	// leerEnteroEnv: blank is the default, out of range too.
	for raw, want := range map[string]int{" ": 12, "0": 12, "100": 100, "101": 12, "5": 5} {
		if got := load(t, map[string]string{"PIXELFORGE_MAX_QUEUE": raw}).Queue.MaxQueue; got != want {
			t.Errorf("queue %q: %d, want %d", raw, got, want)
		}
	}
	if got := load(t, map[string]string{"PIXELFORGE_MIN_MEM_AVAILABLE_MB": "0"}).Queue.MinMemMiB; got != 0 {
		t.Errorf("0 turns the memory check off: %d", got)
	}
	// The session secret needs 32 bytes after trimming.
	if load(t, map[string]string{"PIXELFORGE_SESSION_SECRET": " " + strings.Repeat("x", 31) + " "}).SessionSecret != "" {
		t.Error("31 bytes is not enough")
	}
	if load(t, map[string]string{"PIXELFORGE_SESSION_SECRET": strings.Repeat("ñ", 16)}).SessionSecret == "" {
		t.Error("32 bytes of UTF-8 is enough")
	}
	// State dir: trimmed U2NET_HOME; models dir: untrimmed, as the entrypoint.
	c := load(t, map[string]string{"U2NET_HOME": " /m "})
	if c.StateDir != "/m/estado" || c.ModelsDir != " /m " {
		t.Errorf("%q %q", c.StateDir, c.ModelsDir)
	}
}

func TestDrainDirMustBeAbsoluteAndShort(t *testing.T) {
	for dir, ok := range map[string]bool{"/tmp/pixelforge-drain": true, "relative": false, "/" + strings.Repeat("d", 90): false} {
		_, err := LoadFrom(func(k string) (string, bool) {
			if k == "PIXELFORGE_DRAIN_DIR" {
				return dir, true
			}
			return "", false
		})
		if (err == nil) != ok {
			t.Errorf("%q: %v", dir, err)
		}
	}
}

func TestOIDCConfig(t *testing.T) {
	base := map[string]string{
		"PIXELFORGE_OIDC_CLIENT_ID": "id", "PIXELFORGE_OIDC_CLIENT_SECRET": "s",
		"PIXELFORGE_OIDC_ISSUER":       "https://auth.example.com/application/o/pixelforge/",
		"PIXELFORGE_OIDC_REDIRECT_URI": "https://pf.example.com/api/auth/callback",
	}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range base {
			m[a] = b
		}
		m[k] = v
		return m
	}
	o := load(t, base).OIDC
	if o == nil || o.Issuer != "https://auth.example.com/application/o/pixelforge" || o.PublicOrigin != "https://auth.example.com" || o.InternalOrigin != "https://auth.example.com" {
		t.Fatalf("%+v", o)
	}
	if o := load(t, with("PIXELFORGE_OIDC_INTERNAL_BASE", "http://authentik-server:9000")).OIDC; o == nil || o.InternalOrigin != "http://authentik-server:9000" {
		t.Errorf("internal over plain http with any host: %+v", o)
	}
	for k, v := range map[string]string{
		"PIXELFORGE_OIDC_ISSUER":       "http://auth.example.com/", // public leg: https or loopback
		"PIXELFORGE_OIDC_REDIRECT_URI": "https://pf.example.com/cb?x=1",
		"PIXELFORGE_OIDC_CLIENT_ID":    " ",
	} {
		if load(t, with(k, v)).OIDC != nil {
			t.Errorf("%s=%q must leave OIDC unconfigured", k, v)
		}
	}
	if load(t, with("PIXELFORGE_OIDC_ISSUER", "http://127.0.0.1:9999/application/o/pixelforge/")).OIDC == nil {
		t.Error("http on loopback is allowed for development")
	}
	if load(t, with("PIXELFORGE_OIDC_ISSUER", "http://[::1]:9999/x")).OIDC != nil {
		t.Error(`"[::1]" never matched "::1" in Node`)
	}
}

func TestExternalURLAndOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://auth.example.com/if/flow/enroll/": "https://auth.example.com/if/flow/enroll/",
		"https://AUTH.example.com:443/x?y=1":       "https://auth.example.com/x?y=1",
		"http://auth.example.com/":                 "",
		"http://localhost:9000/u":                  "http://localhost:9000/u",
		"https://user:pw@auth.example.com/":        "",
		"not a url":                                "",
	} {
		if got := ExternalURL(in); got != want {
			t.Errorf("ExternalURL(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"https://a.example:8443/x": "https://a.example:8443", "http://a:80/": "http://a", "null": "", "file:///x": ""} {
		if got := Origin(in); got != want {
			t.Errorf("Origin(%q) = %q, want %q", in, got, want)
		}
	}
}
