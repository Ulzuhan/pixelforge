package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Ulzuhan/pixelforge/internal/page"
)

// A build shaped like the one vite.config.mts writes, with a shared chunk so the
// preload walk has something to do.
const manifest = `{
  "src/app/fonts/sans.woff2": {"file": "assets/sans-B2.woff2", "src": "src/app/fonts/sans.woff2"},
  "_shared-C3.js": {"file": "assets/shared-C3.js", "name": "shared", "css": ["assets/shared-C3.css"]},
  "src/main.tsx": {
    "file": "assets/main-A1.js", "name": "main", "src": "src/main.tsx", "isEntry": true,
    "css": ["assets/main-A1.css"],
    "assets": ["assets/display-D4.woff2", "assets/sans-B2.woff2", "assets/og-E5.png"],
    "imports": ["_shared-C3.js"]
  }
}`

func fakeBuild() fstest.MapFS {
	return fstest.MapFS{
		".gitkeep":                {Data: []byte{}},
		".vite/manifest.json":     {Data: []byte(manifest)},
		"assets/main-A1.js":       {Data: []byte("console.log(1)")},
		"assets/main-A1.css":      {Data: []byte("body{}")},
		"assets/shared-C3.js":     {Data: []byte("export{}")},
		"assets/shared-C3.css":    {Data: []byte("p{}")},
		"assets/display-D4.woff2": {Data: []byte("wOF2")},
		"assets/sans-B2.woff2":    {Data: []byte("wOF2")},
		"og.jpg":                  {Data: []byte("\xff\xd8\xff")},
		"kaicorp-mark.png":        {Data: []byte("\x89PNG")},
	}
}

func newTest(t *testing.T, files fstest.MapFS) *renderer {
	t.Helper()
	r, err := newRenderer(files)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func render(t *testing.T, r page.Renderer, f page.Frame) string {
	t.Helper()
	var b strings.Builder
	if err := r.Render(&b, f); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func mustContain(t *testing.T, doc string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(doc, p) {
			t.Errorf("document lacks %q", p)
		}
	}
}

func mustNotContain(t *testing.T, doc string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(doc, p) {
			t.Errorf("document should not contain %q", p)
		}
	}
}

func TestRenderLanding(t *testing.T) {
	r := newTest(t, fakeBuild())
	doc := render(t, r, page.Frame{
		Status: 200,
		Lang:   "en",
		Nonce:  "bm9uY2UtMTIz",
		Page:   "landing",
		Data: map[string]string{
			"enroll-url":          "https://idp.example.invalid/if/flow/enroll-pixelforge/",
			"account-session-url": "https://account.example.invalid/api/session",
			"footer-links":        "1",
			"public-host":         "pixel.example.com",
			"signed-out":          "1",
			"error":               "",
		},
	})

	mustContain(t, doc,
		"<!DOCTYPE html>",
		`<html lang="en" class="h-full antialiased" data-kc-host="pixelforge">`,
		`<meta name="color-scheme" content="light dark">`,
		`<script type="module" src="/assets/main-A1.js" nonce="bm9uY2UtMTIz"></script>`,
		`<link rel="stylesheet" href="/assets/main-A1.css" nonce="bm9uY2UtMTIz">`,
		`<link rel="stylesheet" href="/assets/shared-C3.css" nonce="bm9uY2UtMTIz">`,
		`<link rel="modulepreload" href="/assets/shared-C3.js" nonce="bm9uY2UtMTIz">`,
		`<link rel="preload" href="/assets/display-D4.woff2" as="font" type="font/woff2" crossorigin="">`,
		`<link rel="preload" href="/assets/sans-B2.woff2" as="font" type="font/woff2" crossorigin="">`,
		"<title>Pixelforge — background removal and vectorisation, self-hosted</title>",
		`<link rel="canonical" href="https://pixel.example.com/">`,
		`<meta property="og:url" content="https://pixel.example.com/">`,
		`<meta property="og:image" content="https://pixel.example.com/og.jpg">`,
		`<meta name="twitter:image" content="https://pixel.example.com/og.jpg">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<body class="flex min-h-full flex-col bg-bg text-ink">`,
		// Data in key order; the empty "error" is left out.
		`<div id="app" data-page="landing" data-account-session-url="https://account.example.invalid/api/session" data-enroll-url="https://idp.example.invalid/if/flow/enroll-pixelforge/" data-footer-links="1" data-public-host="pixel.example.com" data-signed-out="1"></div>`,
	)
	mustNotContain(t, doc, "noindex", "data-error", "og-E5.png")

	// The suite reads the enroll link in the HTML of the front page.
	mustContain(t, doc, "https://idp.example.invalid/if/flow/enroll-pixelforge/")

	// Every script and stylesheet carries the nonce: with a nonce in the CSP, one
	// without it is simply not run.
	tags := regexp.MustCompile(`<script[^>]*>|<link rel="(?:stylesheet|modulepreload)"[^>]*>`).FindAllString(doc, -1)
	if len(tags) != 5 {
		t.Fatalf("expected 5 scripts and stylesheets, found %d: %q", len(tags), tags)
	}
	for _, tag := range tags {
		if !strings.Contains(tag, `nonce="bm9uY2UtMTIz"`) {
			t.Errorf("without nonce: %s", tag)
		}
	}
}

func TestRenderToolAndNotFound(t *testing.T) {
	r := newTest(t, fakeBuild())
	doc := render(t, r, page.Frame{
		Status: 200,
		Page:   "tool",
		Nonce:  "abc",
		Data: map[string]string{
			"signed-in":   "1",
			"email":       "ana@example.com",
			"name":        "Ana",
			"account-url": "https://account.example.com/",
		},
	})
	mustContain(t, doc,
		`<html lang="en"`, // Lang defaults to English
		`data-page="tool" data-account-url="https://account.example.com/" data-email="ana@example.com" data-name="Ana" data-signed-in="1"`,
	)
	// Without PIXELFORGE_PUBLIC_HOST there is no absolute origin to write.
	mustNotContain(t, doc, "canonical", "og:url", "og:image", "twitter:image")

	missing := render(t, r, page.Frame{Status: 404, Page: "not-found", NoIndex: true})
	mustContain(t, missing, `<meta name="robots" content="noindex">`, `data-page="not-found"`)
	// No nonce, no empty nonce attribute.
	mustNotContain(t, missing, "nonce=")
}

func TestRenderEscapesData(t *testing.T) {
	r := newTest(t, fakeBuild())
	doc := render(t, r, page.Frame{
		Page:  `x"><script>alert(1)</script>`,
		Nonce: `n"><script>`,
		Data: map[string]string{
			"name":            `"><script>alert(2)</script>`,
			"email":           "a&b@example.com",
			"page":            "tool", // data-page is Frame.Page's alone
			"Bad-Key":         "1",
			"on click":        "1",
			"x\"y":            "1",
			"trailing-":       "1",
			"account-url":     "javascript:alert(3)",
			"public-host":     "evil.example/path?x=1",
			"multi-word-key2": "ok",
		},
	})
	mustNotContain(t, doc, "<script>alert", `"><script>`, "Bad-Key", "on click", "trailing-", `data-page="tool"`, "evil.example/path\"")
	mustContain(t, doc,
		`data-name="&#34;&gt;&lt;script&gt;alert(2)&lt;/script&gt;"`,
		`data-email="a&amp;b@example.com"`,
		`data-multi-word-key2="ok"`,
		// A data attribute is never a link by itself; React checks the scheme
		// before using it as one (src/app/config.ts).
		`data-account-url="javascript:alert(3)"`,
	)
	mustNotContain(t, doc, "canonical")
}

func TestOrigin(t *testing.T) {
	for host, want := range map[string]string{
		"":                       "",
		"pixel.example.com":      "https://pixel.example.com",
		" Pixel.Example.com ":    "https://pixel.example.com",
		"localhost:3458":         "https://localhost:3458",
		"evil.example/x":         "",
		"user@evil.example":      "",
		"evil.example?x":         "",
		"evil.example#x":         "",
		`evil.example\x`:         "",
		"a b":                    "",
		"https://pixel.example":  "",
		"pixel.example.com:port": "",
	} {
		if got := origin(host); got != want {
			t.Errorf("origin(%q) = %q, want %q", host, got, want)
		}
	}
}

func TestRenderWithoutBuild(t *testing.T) {
	r := newTest(t, fstest.MapFS{".gitkeep": {Data: []byte{}}})
	doc := render(t, r, page.Frame{Page: "landing", Nonce: "n"})
	mustContain(t, doc, `<div id="app" data-page="landing"></div>`)
	mustNotContain(t, doc, `type="module"`, "stylesheet", "modulepreload", `as="font"`)
}

func TestBrokenManifest(t *testing.T) {
	for name, raw := range map[string]string{
		"not json": "{",
		"no entry": `{"a.js": {"file": "assets/a.js"}}`,
		"two":      `{"a": {"file": "a.js", "isEntry": true}, "b": {"file": "b.js", "isEntry": true}}`,
	} {
		_, err := newRenderer(fstest.MapFS{".vite/manifest.json": {Data: []byte(raw)}})
		if err == nil {
			t.Errorf("%s: a broken manifest must not start", name)
		}
	}
}

func serve(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestAssets(t *testing.T) {
	h := newTest(t, fakeBuild()).Assets()

	for _, c := range []struct {
		path, cache, ctype, body string
	}{
		{"/assets/main-A1.js", "public, max-age=31536000, immutable", "text/javascript; charset=utf-8", "console.log(1)"},
		{"/assets/main-A1.css", "public, max-age=31536000, immutable", "text/css; charset=utf-8", "body{}"},
		{"/assets/sans-B2.woff2", "public, max-age=31536000, immutable", "font/woff2", "wOF2"},
		{"/og.jpg", "public, max-age=3600", "image/jpeg", "\xff\xd8\xff"},
		{"/kaicorp-mark.png", "public, max-age=3600", "image/png", "\x89PNG"},
	} {
		rec := serve(h, http.MethodGet, c.path)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d", c.path, rec.Code)
			continue
		}
		if got := rec.Header().Get("Cache-Control"); got != c.cache {
			t.Errorf("%s: Cache-Control %q, want %q", c.path, got, c.cache)
		}
		if got := rec.Header().Get("Content-Type"); got != c.ctype {
			t.Errorf("%s: Content-Type %q, want %q", c.path, got, c.ctype)
		}
		if rec.Body.String() != c.body {
			t.Errorf("%s: body %q", c.path, rec.Body.String())
		}
	}

	head := serve(h, http.MethodHead, "/assets/main-A1.js")
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Errorf("HEAD: %d with %d bytes", head.Code, head.Body.Len())
	}

	post := serve(h, http.MethodPost, "/assets/main-A1.js")
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST: %d, Allow %q", post.Code, post.Header().Get("Allow"))
	}

	// Never the manifest, a dotfile, a directory, or a path that is not clean.
	for _, p := range []string{
		"/.vite/manifest.json",
		"/.gitkeep",
		"/assets",
		"/assets/",
		"/",
		"/assets/../.vite/manifest.json",
		"/assets//main-A1.js",
		"/assets/./main-A1.js",
		"/assets/missing.js",
		"/index.html",
		"assets/main-A1.js",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = p
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, rec.Code)
		}
		if rec.Header().Get("Cache-Control") != "" {
			t.Errorf("%s: a 404 must not be cached as an asset", p)
		}
	}
}

// The renderer the binary uses, over whatever build is embedded: the real one
// after `vite build`, or only the placeholder. Both have to work.
func TestEmbedded(t *testing.T) {
	r := New()
	doc := render(t, r, page.Frame{Page: "landing", Nonce: "n", Data: map[string]string{"public-host": "pixel.example.com"}})
	mustContain(t, doc, `<div id="app" data-page="landing" data-public-host="pixel.example.com"></div>`)

	h := r.Assets()
	for _, p := range []string{"/.vite/manifest.json", "/.gitkeep"} {
		if rec := serve(h, http.MethodGet, p); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, rec.Code)
		}
	}
	// With a build embedded, what the document names is served.
	if m := regexp.MustCompile(`src="(/assets/[^"]+\.js)"`).FindStringSubmatch(doc); m != nil {
		if rec := serve(h, http.MethodGet, m[1]); rec.Code != http.StatusOK {
			t.Errorf("%s: %d", m[1], rec.Code)
		}
		const previousZip = "/assets/browser-BdNxG6Zp.js"
		zip := serve(h, http.MethodGet, previousZip)
		if zip.Code != http.StatusOK || zip.Header().Get("Cache-Control") != "no-store" ||
			!strings.HasPrefix(zip.Header().Get("Content-Type"), "text/javascript") ||
			!strings.Contains(zip.Body.String(), "zipSync") || strings.Contains(doc, previousZip) {
			t.Error("open batch tabs must still be able to import zipSync without adding it to new pages")
		}
		if rec := serve(h, http.MethodGet, "/og.jpg"); rec.Code != http.StatusOK {
			t.Errorf("/og.jpg: %d", rec.Code)
		}
	}
}
