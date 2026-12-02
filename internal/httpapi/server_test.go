package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/config"
	"github.com/Ulzuhan/pixelforge/internal/drain"
	"github.com/Ulzuhan/pixelforge/internal/oidc"
	"github.com/Ulzuhan/pixelforge/internal/page"
	"github.com/Ulzuhan/pixelforge/internal/queue"
	"github.com/Ulzuhan/pixelforge/internal/ratelimit"
	"github.com/Ulzuhan/pixelforge/internal/revocations"
	"github.com/Ulzuhan/pixelforge/internal/runner"
	"github.com/Ulzuhan/pixelforge/internal/session"
)

const secret = "secreto-de-pruebas-pixelforge-32-bytes-minimo"

// recorder is a page.Renderer that remembers what it was asked to draw.
type recorder struct {
	mu   sync.Mutex
	last page.Frame
}

func (r *recorder) Render(w io.Writer, f page.Frame) error {
	r.mu.Lock()
	r.last = f
	r.mu.Unlock()
	fmt.Fprintf(w, "<!DOCTYPE html><title>%s</title>", f.Page)
	for k, v := range f.Data {
		fmt.Fprintf(w, " %s=%s", k, v)
	}
	return nil
}

func (r *recorder) Assets() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/og.jpg" {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			w.Write([]byte("jpeg"))
			return
		}
		http.Error(w, "404 page not found", http.StatusNotFound)
	})
}

func (r *recorder) frame() page.Frame {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

type harness struct {
	t        *testing.T
	srv      *httptest.Server
	server   *Server
	pages    *recorder
	tmp      string
	state    string
	drain    *drain.State
	sessions *session.Sessions
	logs     *bytes.Buffer
}

// fakePython is the process.py stand-in (PIXELFORGE_PYTHON): it records its
// argv and environment, then acts according to a word in the input's bytes.
const fakePython = `#!/bin/sh
printf '%s\n' "$@" > "$(dirname "$0")/argv"
env > "$(dirname "$0")/env"
case "$(cat "$3")" in
  *marker-not-image*) echo PIXELFORGE_NO_ES_UNA_IMAGEN >&2; exit 3 ;;
  *marker-too-big*) echo "PIXELFORGE_IMAGEN_DEMASIADO_GRANDE 9000x9000" >&2; exit 2 ;;
  *no-output*) exit 0 ;;
  *crash*) echo "Traceback: /secret/path" >&2; exit 1 ;;
  *slow*) echo $$ > "$(dirname "$0")/pid"; sleep 30 ;;
  *gate*) while [ ! -f "$(dirname "$0")/open" ]; do sleep 0.02; done ;;
esac
if [ "$2" = vectorize ]; then printf '<svg xmlns="http://www.w3.org/2000/svg"></svg>\n' > "$4"; else cp "$3" "$4"; fi
`

func newHarness(t *testing.T, env map[string]string) *harness {
	t.Helper()
	root := t.TempDir()
	py := filepath.Join(root, "bin", "python3")
	os.MkdirAll(filepath.Dir(py), 0o700)
	if err := os.WriteFile(py, []byte(fakePython), 0o700); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, tmp: filepath.Join(root, "uploads"), state: filepath.Join(root, "state"), pages: &recorder{}, logs: &bytes.Buffer{}}
	vars := map[string]string{
		"PIXELFORGE_SESSION_SECRET":        secret,
		"PIXELFORGE_PYTHON":                py,
		"PIXELFORGE_TMP_DIR":               h.tmp,
		"PIXELFORGE_STATE_DIR":             h.state,
		"PIXELFORGE_MIN_MEM_AVAILABLE_MB":  "0",
		"PIXELFORGE_MIN_CGROUP_FREE_MB":    "0",
		"PIXELFORGE_MAX_REQUESTS_PER_HOUR": "1000",
		"PATH":                             os.Getenv("PATH"),
	}
	for k, v := range env {
		vars[k] = v
	}
	lookup := func(k string) (string, bool) { v, ok := vars[k]; return v, ok }
	cfg, err := config.LoadFrom(lookup)
	if err != nil {
		t.Fatal(err)
	}
	revoked := revocations.New(cfg.StateDir)
	jobs := queue.New(cfg.Queue, func() queue.Memory {
		return queue.ReadMemory(cfg.Queue.MinMemMiB, cfg.Queue.MinCgroupMiB)
	}, func(string, ...any) {})
	h.drain = drain.NewState(jobs)
	h.sessions = session.New(cfg.SessionSecret, cfg.SessionTTLMs, cfg.Production, revoked)
	h.server = New(Options{
		Config:      cfg,
		Renderer:    h.pages,
		Sessions:    h.sessions,
		Revocations: revoked,
		OIDC:        oidc.NewClient(cfg.OIDC, 2*time.Second),
		Queue:       jobs,
		Drain:       h.drain,
		Runner:      &runner.Runner{Python: cfg.Python, Env: runner.Env(lookup)},
		Limiter:     ratelimit.New(),
		Logger:      log.New(h.logs, "", 0),
	})
	h.srv = httptest.NewServer(h.server)
	t.Cleanup(h.srv.Close)
	return h
}

func (h *harness) cookie(sub string) string {
	return session.CookieName + "=" + h.sessions.Issue(session.Identity{Sub: sub, Email: sub + "@example.invalid"})
}

func (h *harness) do(method, path string, body io.Reader, headers map[string]string) *http.Response {
	h.t.Helper()
	req, _ := http.NewRequest(method, h.srv.URL+path, body)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

func text(res *http.Response) string {
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return string(b)
}

var png = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")

// mark is a PNG that tells fakePython what to do.
func mark(word string) []byte { return append(append([]byte{}, png...), word...) }

// multipartBody builds the multipart body the UI sends.
func multipartBody(name string, data []byte, fields map[string]string) (io.Reader, string) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	if data != nil {
		hdr := make(map[string][]string)
		hdr["Content-Disposition"] = []string{fmt.Sprintf(`form-data; name="file"; filename="%s"`, name)}
		hdr["Content-Type"] = []string{"image/png"}
		w, _ := mw.CreatePart(hdr)
		w.Write(data)
	}
	mw.Close()
	return &b, mw.FormDataContentType()
}

func (h *harness) process(route, cookie, name string, data []byte, fields map[string]string, extra map[string]string) *http.Response {
	body, ct := multipartBody(name, data, fields)
	headers := map[string]string{"Content-Type": ct}
	if cookie != "" {
		headers["Cookie"] = cookie
	}
	for k, v := range extra {
		headers[k] = v
	}
	return h.do(http.MethodPost, route, body, headers)
}

func expect(t *testing.T, res *http.Response, status int, body string) {
	t.Helper()
	got := text(res)
	if res.StatusCode != status || (body != "" && got != body) {
		t.Errorf("got %d %s, want %d %s", res.StatusCode, got, status, body)
	}
}

func (h *harness) tmpEmpty() {
	h.t.Helper()
	entries, _ := os.ReadDir(h.tmp)
	if len(entries) != 0 {
		h.t.Errorf("job directories left behind: %v", entries)
	}
	if info, err := os.Stat(h.tmp); err == nil && info.Mode().Perm() != 0o700 {
		h.t.Errorf("tmp mode %o, want 0700", info.Mode().Perm())
	}
}

// ─── Process routes ─────────────────────────────────────────────────

func TestRemoveBackground(t *testing.T) {
	h := newHarness(t, map[string]string{"PIXELFORGE_OIDC_CLIENT_SECRET": "must-not-leak"})
	res := h.process("/api/removebg", h.cookie("a"), "foto.PNG", png, map[string]string{"model": "u2netp", "alphaMatting": "true"}, nil)
	body := text(res)
	if res.StatusCode != 200 || body != string(png) {
		t.Fatalf("got %d %q", res.StatusCode, body)
	}
	for k, want := range map[string]string{
		"Content-Type":            "image/png",
		"Content-Disposition":     `inline; filename="foto-nobg.png"; filename*=UTF-8''foto-nobg.png`,
		"Cache-Control":           noStore,
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "",
	} {
		if got := res.Header.Get(k); got != want {
			t.Errorf("%s: %q, want %q", k, got, want)
		}
	}
	argv, _ := os.ReadFile(filepath.Join(filepath.Dir(h.server.cfg.Python), "argv"))
	lines := strings.Split(strings.TrimSpace(string(argv)), "\n")
	re := regexp.MustCompile(`^` + regexp.QuoteMeta(h.tmp) + `/[0-9a-f]{12}/`)
	if len(lines) != 7 || !strings.HasSuffix(lines[0], "/python/process.py") || lines[1] != "removebg" ||
		!re.MatchString(lines[2]) || !strings.HasSuffix(lines[2], "/input.PNG") || !strings.HasSuffix(lines[3], "/output.png") ||
		lines[4] != "--model" || lines[5] != "u2netp" || lines[6] != "--alpha-matting" {
		t.Errorf("argv %q", lines)
	}
	env, _ := os.ReadFile(filepath.Join(filepath.Dir(h.server.cfg.Python), "env"))
	if strings.Contains(string(env), secret) || strings.Contains(string(env), "must-not-leak") {
		t.Error("secrets reached Python's environment")
	}
	h.tmpEmpty()
}

func TestVectorize(t *testing.T) {
	h := newHarness(t, nil)
	res := h.process("/api/vectorize", h.cookie("a"), "logo.png", png, map[string]string{"filterSpeckle": " 0x3 ", "pathPrecision": " "}, nil)
	body := text(res)
	if res.StatusCode != 200 || !strings.HasPrefix(body, "<svg") {
		t.Fatalf("got %d %q", res.StatusCode, body)
	}
	if res.Header.Get("Content-Security-Policy") != "default-src 'none'; sandbox" ||
		res.Header.Get("Content-Disposition") != `attachment; filename="logo.svg"; filename*=UTF-8''logo.svg` ||
		res.Header.Get("Content-Type") != "image/svg+xml" {
		t.Errorf("headers %v", res.Header)
	}
	argv, _ := os.ReadFile(filepath.Join(filepath.Dir(h.server.cfg.Python), "argv"))
	want := "vectorize --colormode color --hierarchical stacked --curve-mode spline --filter-speckle 3 --color-precision 6 --layer-difference 16 --corner-threshold 60 --length-threshold 4 --splice-threshold 45 --path-precision 8"
	lines := strings.Split(strings.TrimSpace(string(argv)), "\n")
	if got := lines[1] + " " + strings.Join(lines[4:], " "); got != want {
		t.Errorf("argv\n got %s\nwant %s", got, want)
	}
	for field, value := range map[string]string{"filterSpeckle": "-5", "colorPrecision": "999999999", "cornerThreshold": "3.5",
		"layerDifference": "1e9", "colormode": "arcoiris", "hierarchical": "x", "curveMode": "zigzag"} {
		res := h.process("/api/vectorize", h.cookie("a"), "x.png", png, map[string]string{field: value}, nil)
		expect(t, res, 400, `{"error":"Invalid value for `+field+`."}`)
	}
	h.tmpEmpty()
}

func TestProcessRefusals(t *testing.T) {
	h := newHarness(t, nil)
	c := h.cookie("a")
	expect(t, h.process("/api/removebg", "", "x.png", png, nil, nil), 401, `{"error":"Sign in to use this"}`)
	expect(t, h.process("/api/removebg", c, "x.png", png, nil, map[string]string{"Sec-Fetch-Site": "same-site"}), 403, `{"error":"Cross-origin request rejected"}`)
	expect(t, h.process("/api/removebg", c, "x.png", png, nil, map[string]string{"Origin": "http://malo.example", "X-Forwarded-Host": "malo.example"}), 403, "")
	host := strings.TrimPrefix(h.srv.URL, "http://")
	expect(t, h.process("/api/removebg", c, "x.png", png, nil, map[string]string{"Origin": "http://" + host}), 200, "")
	expect(t, h.process("/api/removebg", c, "x.png", png, map[string]string{"model": "../../etc/passwd"}, nil), 400,
		`{"error":"Unknown model. Supported: isnet-general-use, u2net, u2netp, silueta"}`)
	expect(t, h.process("/api/removebg", c, "x.png", png, map[string]string{"model": ""}, nil), 200, "")
	expect(t, h.process("/api/removebg", c, "x.png", []byte("no soy una imagen"), nil, nil), 400, `{"error":"That file is not an image."}`)
	expect(t, h.process("/api/removebg", c, "x.png", nil, nil, nil), 400, `{"error":"No file provided"}`)
	expect(t, h.do("POST", "/api/removebg", strings.NewReader("x"), map[string]string{"Cookie": c, "Content-Type": "text/plain"}), 400, `{"error":"Expected multipart/form-data"}`)

	// Content-Length above 51 MiB: refused before reading.
	req, _ := http.NewRequest("POST", h.srv.URL+"/api/removebg", strings.NewReader("x"))
	req.ContentLength = 51*1024*1024 + 1
	req.Header.Set("Cookie", c)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	if res, err := http.DefaultTransport.RoundTrip(req); err == nil {
		expect(t, res, 413, `{"error":"File too large. Max 50MB."}`)
	}

	// Python's markers and failures.
	expect(t, h.process("/api/removebg", c, "x.png", mark("marker-not-image"), nil, nil), 400, `{"error":"That file is not an image."}`)
	expect(t, h.process("/api/vectorize", c, "x.png", mark("marker-too-big"), nil, nil), 413, `{"error":"Image has too many pixels. Max 40 megapixels."}`)
	expect(t, h.process("/api/removebg", c, "x.png", mark("no-output"), nil, nil), 500, `{"error":"Background removal failed. Check server logs."}`)
	expect(t, h.process("/api/vectorize", c, "x.png", mark("no-output"), nil, nil), 500, `{"error":"Vectorization failed. Check server logs."}`)
	expect(t, h.process("/api/removebg", c, "x.png", mark("crash"), nil, nil), 500, `{"error":"Processing failed"}`)
	h.tmpEmpty()
}

func TestOutputLimit(t *testing.T) {
	h := newHarness(t, map[string]string{"PIXELFORGE_MAX_OUTPUT_BYTES": "10"})
	expect(t, h.process("/api/removebg", h.cookie("a"), "x.png", png, nil, nil), 413, `{"error":"Processed output is too large"}`)
}

func TestRateLimitPerAccountThenIP(t *testing.T) {
	h := newHarness(t, map[string]string{"PIXELFORGE_MAX_REQUESTS_PER_HOUR": "2"})
	a, b := h.cookie("a"), h.cookie("b")
	expect(t, h.process("/api/removebg", a, "x.png", png, nil, nil), 200, "")
	expect(t, h.process("/api/removebg", a, "x.png", png, nil, nil), 200, "")
	res := h.process("/api/removebg", a, "x.png", png, nil, nil)
	if ra := res.Header.Get("Retry-After"); ra != "3600" {
		t.Errorf("Retry-After %q", ra)
	}
	expect(t, res, 429, `{"error":"Too many requests"}`)
	// Another account from the same IP: the IP has spent its two already.
	expect(t, h.process("/api/removebg", b, "x.png", png, nil, nil), 429, "")
	// The last X-Forwarded-For entry is the IP.
	expect(t, h.process("/api/removebg", b, "x.png", png, nil, map[string]string{"X-Forwarded-For": "9.9.9.9, 10.0.0.7"}), 200, "")
}

func TestQueueFullAndLowMemory(t *testing.T) {
	h := newHarness(t, map[string]string{"PIXELFORGE_MAX_JOBS": "1", "PIXELFORGE_MAX_QUEUE": "1"})
	c := h.cookie("a")
	dir := filepath.Dir(h.server.cfg.Python)
	done := make(chan int, 2)
	for range 2 {
		go func() { done <- h.process("/api/vectorize", c, "x.png", mark("gate"), nil, nil).StatusCode }()
	}
	deadline := time.Now().Add(5 * time.Second)
	for st := h.server.queue.Status(); st.Active != 1 || st.Waiting != 1; st = h.server.queue.Status() {
		if time.Now().After(deadline) {
			t.Fatalf("status %+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}
	res := h.process("/api/vectorize", c, "x.png", png, nil, nil)
	if res.Header.Get("Retry-After") != "30" {
		t.Error("Retry-After 30")
	}
	expect(t, res, 503, `{"error":"The machine is busy right now. Try again in a moment."}`)
	os.WriteFile(filepath.Join(dir, "open"), nil, 0o600)
	if a, b := <-done, <-done; a != 200 || b != 200 {
		t.Errorf("queued jobs: %d %d", a, b)
	}
	h.tmpEmpty()

	low := newHarness(t, map[string]string{"PIXELFORGE_MIN_MEM_AVAILABLE_MB": "65536", "PIXELFORGE_MAX_WAIT_MS": "500", "PIXELFORGE_MEM_POLL_MS": "100"})
	// 64 GiB of headroom asked for: no test machine has it, and nothing runs.
	res = low.process("/api/removebg", low.cookie("a"), "x.png", png, nil, nil)
	expect(t, res, 503, `{"error":"The server is waiting for memory headroom right now. Try again in a moment."}`)
	low.tmpEmpty()
}

func TestDrainClosesTheDoor(t *testing.T) {
	h := newHarness(t, nil)
	lease := strings.Repeat("ab", 16)
	if !strings.Contains(h.drain.Control("begin "+lease), `"listo":true`) {
		t.Fatal("begin")
	}
	res := h.process("/api/removebg", h.cookie("a"), "x.png", png, nil, nil)
	if res.Header.Get("Retry-After") != "30" {
		t.Error("Retry-After 30")
	}
	expect(t, res, 503, `{"error":"Temporarily unavailable"}`)
	// Refusals before admission still come first.
	expect(t, h.process("/api/removebg", "", "x.png", png, nil, nil), 401, "")
	h.drain.Control("resume " + lease)
	expect(t, h.process("/api/removebg", h.cookie("a"), "x.png", png, nil, nil), 200, "")
}

func TestClientGoneKillsTheJob(t *testing.T) {
	h := newHarness(t, nil)
	body, ct := multipartBody("x.png", mark("slow"), nil)
	req, _ := http.NewRequest("POST", h.srv.URL+"/api/removebg", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Cookie", h.cookie("a"))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := http.DefaultClient.Do(req.WithContext(ctx)); err == nil {
		t.Fatal("the client should have given up")
	}
	deadline := time.Now().Add(5 * time.Second)
	for h.server.InFlight() != 0 || h.server.queue.Status().Active != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("still running: %d in flight, %+v", h.server.InFlight(), h.server.queue.Status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.tmpEmpty()
	if !strings.Contains(h.drain.Control("begin "+strings.Repeat("cd", 16)), `"admitidas":0`) {
		t.Error("the admission must be released")
	}
}

// ─── Authentication ─────────────────────────────────────────────────

// idp is a provider that answers discovery, token and userinfo.
func idp(t *testing.T, userinfo string) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := srv.URL + "/application/o/pixelforge"
		switch {
		case strings.HasSuffix(r.URL.Path, "/.well-known/openid-configuration"):
			fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"userinfo_endpoint":%q,"end_session_endpoint":%q,"jwks_uri":%q}`,
				base, base+"/protocol/openid-connect/auth", base+"/protocol/openid-connect/token",
				base+"/protocol/openid-connect/userinfo", base+"/protocol/openid-connect/logout", base+"/certs")
		case strings.HasSuffix(r.URL.Path, "/token"):
			r.ParseForm()
			if r.Form.Get("code_verifier") == "" || r.Form.Get("code") != "good" {
				http.Error(w, "bad", 400)
				return
			}
			fmt.Fprint(w, `{"access_token":"at"}`)
		case strings.HasSuffix(r.URL.Path, "/userinfo"):
			fmt.Fprint(w, userinfo)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func oidcEnv(provider *httptest.Server, extra map[string]string) map[string]string {
	env := map[string]string{
		"PIXELFORGE_OIDC_CLIENT_ID":     "pruebas",
		"PIXELFORGE_OIDC_CLIENT_SECRET": "pruebas",
		"PIXELFORGE_OIDC_ISSUER":        provider.URL + "/application/o/pixelforge/",
		"PIXELFORGE_OIDC_REDIRECT_URI":  "http://127.0.0.1/api/auth/callback",
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func setCookies(res *http.Response) map[string]string {
	out := map[string]string{}
	for _, line := range res.Header.Values("Set-Cookie") {
		name, _, _ := strings.Cut(line, "=")
		out[name] = line
	}
	return out
}

func TestSignInRoundTrip(t *testing.T) {
	provider := idp(t, `{"sub":"sub-1","email":"ANA@Example.COM","name":"Ana"}`)
	h := newHarness(t, oidcEnv(provider, map[string]string{"NODE_ENV": "production"}))

	res := h.do("GET", "/api/auth/login?next=%2Ftrabajo", nil, nil)
	loc := res.Header.Get("Location")
	if res.StatusCode != 307 || !strings.HasPrefix(loc, provider.URL+"/application/o/pixelforge/protocol/openid-connect/auth?client_id=pruebas&redirect_uri=http%3A%2F%2F127.0.0.1%2Fapi%2Fauth%2Fcallback&response_type=code&scope=openid+email+profile&state=") {
		t.Fatalf("%d %s", res.StatusCode, loc)
	}
	oidcLine := setCookies(res)["pixelforge_oidc"]
	if !regexp.MustCompile(`^pixelforge_oidc=%7B%22verifier%22%3A%22[\w-]{43}%22%2C%22state%22%3A%22[\w-]{43}%22%2C%22next%22%3A%22%2Ftrabajo%22%7D; Path=/; Expires=[^;]+ GMT; Max-Age=600; Secure; HttpOnly; SameSite=lax$`).MatchString(oidcLine) {
		t.Errorf("oidc cookie %q", oidcLine)
	}
	state := regexp.MustCompile(`state=([\w-]+)`).FindStringSubmatch(loc)[1]
	oidcValue := strings.SplitN(strings.SplitN(oidcLine, ";", 2)[0], "=", 2)[1]

	res = h.do("GET", "/api/auth/callback?code=good&state="+state, nil, map[string]string{"Cookie": "pixelforge_oidc=" + oidcValue})
	cookies := setCookies(res)
	if res.StatusCode != 302 || res.Header.Get("Location") != "/trabajo" {
		t.Fatalf("%d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if cookies["pixelforge_oidc"] != "pixelforge_oidc=; Path=/; Expires=Thu, 01 Jan 1970 00:00:00 GMT" {
		t.Errorf("oidc cookie not cleared: %q", cookies["pixelforge_oidc"])
	}
	line := cookies["pixelforge_session"]
	if !regexp.MustCompile(`^pixelforge_session=[\w-]+\.[\w-]{43}; Path=/; Expires=[^;]+ GMT; Max-Age=43200; Secure; HttpOnly; SameSite=lax$`).MatchString(line) {
		t.Fatalf("session cookie %q", line)
	}
	token := strings.TrimPrefix(strings.SplitN(line, ";", 2)[0], "pixelforge_session=")
	account := h.sessions.Read(token)
	if account == nil || account.Sub != "sub-1" || account.Email != "ana@example.com" || *account.Name != "Ana" {
		t.Fatalf("%+v", account)
	}
	// Signed in: login goes straight to next.
	res = h.do("GET", "/api/auth/login?next=//malo.example", nil, map[string]string{"Cookie": "pixelforge_session=" + token})
	if res.StatusCode != 302 || res.Header.Get("Location") != "/" {
		t.Errorf("%d %s", res.StatusCode, res.Header.Get("Location"))
	}
	// Logout: same origin only; hands back the provider's end of session.
	res = h.do("POST", "/api/auth/logout", nil, map[string]string{"Cookie": "pixelforge_session=" + token, "Origin": "https://hermano.example", "Sec-Fetch-Site": "same-site"})
	if res.StatusCode != 403 || res.Header.Get("Set-Cookie") != "" {
		t.Error("cross-origin logout must be refused without touching the cookie")
	}
	res = h.do("POST", "/api/auth/logout", nil, map[string]string{"Cookie": "pixelforge_session=" + token})
	if setCookies(res)["pixelforge_session"] != "pixelforge_session=; Path=/; Expires=Thu, 01 Jan 1970 00:00:00 GMT" {
		t.Errorf("logout cookie %v", res.Header.Values("Set-Cookie"))
	}
	expect(t, res, 200, `{"ok":true,"next":"`+provider.URL+`/application/o/pixelforge/protocol/openid-connect/logout"}`)
}

func TestCallbackFailures(t *testing.T) {
	provider := idp(t, `{"sub":"s","email":"e@x","name":null}`)
	h := newHarness(t, oidcEnv(provider, nil))
	stored := func(v string) map[string]string {
		return map[string]string{"Cookie": "pixelforge_oidc=" + v}
	}
	good := `%7B%22verifier%22%3A%22v%22%2C%22state%22%3A%22s1%22%2C%22next%22%3A%22%2F%22%7D`
	for name, c := range map[string]struct {
		query   string
		headers map[string]string
	}{
		"nothing":                 {"", nil},
		"only a code":             {"?code=good", nil},
		"no cookie":               {"?code=good&state=s1", nil},
		"state mismatch":          {"?code=good&state=otro", stored(good)},
		"cookie not JSON":         {"?code=good&state=s1", stored("%7Bnope")},
		"bad code":                {"?code=bad&state=s1", stored(good)},
		"name null from userinfo": {"?code=good&state=s1", stored(good)},
	} {
		res := h.do("GET", "/api/auth/callback"+c.query, nil, c.headers)
		if res.StatusCode != 302 || res.Header.Get("Location") != "/?error=signin" || setCookies(res)["pixelforge_session"] != "" {
			t.Errorf("%s: %d %s %v", name, res.StatusCode, res.Header.Get("Location"), res.Header.Values("Set-Cookie"))
		}
	}
	// JSON null in the cookie threw in Node: a bare 500.
	if res := h.do("GET", "/api/auth/callback?code=good&state=s1", nil, stored("null")); res.StatusCode != 500 {
		t.Errorf("null: %d", res.StatusCode)
	}
}

func TestSignInUnconfigured(t *testing.T) {
	h := newHarness(t, nil)
	expect(t, h.do("GET", "/api/auth/login", nil, nil), 503, `{"error":"Sign-in is not configured on this instance"}`)
	res := h.do("GET", "/api/auth/callback?code=x&state=y", nil, nil)
	if res.StatusCode != 302 || res.Header.Get("Location") != "/" || len(res.Header.Values("Set-Cookie")) != 0 {
		t.Errorf("%d %s", res.StatusCode, res.Header.Get("Location"))
	}
	expect(t, h.do("POST", "/api/auth/backchannel-logout", strings.NewReader("logout_token=x"), map[string]string{"Content-Type": "application/x-www-form-urlencoded"}), 404, `{"error":"not_configured"}`)
	expect(t, h.do("POST", "/api/auth/logout", nil, nil), 200, `{"ok":true,"next":"/?signed_out=1"}`)
}

func TestBackchannelEnvelope(t *testing.T) {
	provider := idp(t, `{}`)
	h := newHarness(t, oidcEnv(provider, nil))
	form := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	expect(t, h.do("POST", "/api/auth/backchannel-logout", strings.NewReader("logout_token=x"), nil), 400, `{"error":"unsupported_media_type"}`)
	expect(t, h.do("POST", "/api/auth/backchannel-logout", strings.NewReader("logout_token="+strings.Repeat("A", 16*1024)), form), 413, `{"error":"payload_too_large"}`)
	expect(t, h.do("POST", "/api/auth/backchannel-logout", strings.NewReader("other=1"), form), 400, `{"error":"missing logout_token"}`)
	expect(t, h.do("POST", "/api/auth/backchannel-logout", strings.NewReader("logout_token=a.b"), form), 400, `{"error":"invalid logout_token"}`)
	// The provider has no JWKS here: verification unavailable (503).
	hdr := `eyJhbGciOiJSUzI1NiJ9` // {"alg":"RS256"}
	expect(t, h.do("POST", "/api/auth/backchannel-logout", strings.NewReader("logout_token="+hdr+".e30.c2ln"), form), 503, `{"error":"verification unavailable"}`)
}

func TestRequestCookies(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Add("Cookie", "a=1; b=%7B%22x%22%7D;c=%E0%A4%A; a=2;  flag")
	r.Header.Add("Cookie", "d=4")
	got := requestCookies(r)
	want := map[string]string{"a": "2", "b": `{"x"}`, "flag": "true", "d": "4"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// ─── Pages, headers and the rest ────────────────────────────────────

func TestFrontDoor(t *testing.T) {
	provider := idp(t, `{}`)
	h := newHarness(t, oidcEnv(provider, map[string]string{
		"PIXELFORGE_ENROLL_URL":          "https://idp.example.invalid/if/flow/enroll-pixelforge/",
		"PIXELFORGE_ACCOUNT_URL":         "https://idp.example.invalid/if/user/",
		"PIXELFORGE_ACCOUNT_SESSION_URL": "https://idp.example.invalid:8443/api/session",
		"PIXELFORGE_PUBLIC_HOST":         "pixelforge.example",
		"KAICORP_FOOTER_LINKS":           "1",
	}))
	res := h.do("GET", "/?error=signin", nil, nil)
	csp := res.Header.Get("Content-Security-Policy")
	nonce := regexp.MustCompile(`'nonce-([A-Za-z0-9+/=]+)'`).FindStringSubmatch(csp)
	if res.StatusCode != 200 || nonce == nil || res.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("%d %q", res.StatusCode, csp)
	}
	wantCSP := "default-src 'self'; script-src 'nonce-" + nonce[1] + "' 'strict-dynamic'; style-src 'self' 'unsafe-inline'; img-src 'self' blob: data:; connect-src 'self' https://idp.example.invalid:8443; font-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	if csp != wantCSP {
		t.Errorf("csp\n got %s\nwant %s", csp, wantCSP)
	}
	for k, v := range map[string]string{"Cache-Control": noStore, "Pragma": "no-cache", "Expires": "0", "Strict-Transport-Security": "max-age=31536000", "Cross-Origin-Opener-Policy": "same-origin", "Referrer-Policy": "no-referrer"} {
		if res.Header.Get(k) != v {
			t.Errorf("%s: %q", k, res.Header.Get(k))
		}
	}
	text(res)
	f := h.pages.frame()
	want := map[string]string{"enroll-url": "https://idp.example.invalid/if/flow/enroll-pixelforge/", "account-session-url": "https://idp.example.invalid:8443/api/session",
		"account-url": "https://idp.example.invalid/if/user/", "footer-links": "1", "public-host": "pixelforge.example", "error": "signin"}
	if f.Page != "landing" || f.Status != 200 || f.Nonce != nonce[1] || f.Lang != "en" || f.NoIndex || fmt.Sprint(f.Data) != fmt.Sprint(want) {
		t.Errorf("frame %+v", f)
	}

	c := h.cookie("a")
	text(h.do("GET", "/?signed_out=1", nil, map[string]string{"Cookie": c}))
	f = h.pages.frame()
	if f.Page != "tool" || f.Data["signed-in"] != "1" || f.Data["email"] != "a@example.invalid" || f.Data["enroll-url"] != "" || f.Data["signed-out"] != "1" {
		t.Errorf("tool frame %+v", f)
	}

	for _, c := range []struct {
		cookie, query, location string
		status                  int
	}{
		{"", "?sso=1", "/api/auth/login", 307},
		{c, "?sso=1", "/", 307},
		{"", "?sso=1&sso=1", "", 200}, // a list in Next's searchParams: not "1"
		{"", "?sso=0", "", 200},
	} {
		res := h.do("GET", "/"+c.query, nil, map[string]string{"Cookie": c.cookie})
		if res.StatusCode != c.status || res.Header.Get("Location") != c.location {
			t.Errorf("%s: %d %q", c.query, res.StatusCode, res.Header.Get("Location"))
		}
	}
	if res := h.do("PUT", "/", nil, nil); res.StatusCode != 200 {
		t.Errorf("Next answered the page for any method: %d", res.StatusCode)
	}
	if res := h.do("OPTIONS", "/", nil, nil); res.StatusCode != 400 {
		t.Errorf("OPTIONS /: %d", res.StatusCode)
	}

	res = h.do("GET", "/robots.txt", nil, nil)
	expect(t, res, 200, "User-Agent: *\nAllow: /\nDisallow: /api/\n\nHost: https://pixelforge.example\nSitemap: https://pixelforge.example/sitemap.xml\n")
	res = h.do("GET", "/sitemap.xml", nil, nil)
	if res.Header.Get("Content-Type") != "application/xml" {
		t.Error(res.Header.Get("Content-Type"))
	}
	expect(t, res, 200, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n<url>\n<loc>https://pixelforge.example/</loc>\n<changefreq>monthly</changefreq>\n<priority>1</priority>\n</url>\n</urlset>\n")
}

func TestNotFoundAndStatic(t *testing.T) {
	h := newHarness(t, nil)
	res := h.do("GET", "/nada", nil, nil)
	if res.StatusCode != 404 || res.Header.Get("Cache-Control") != notFoundCache || res.Header.Get("Content-Security-Policy") == "" {
		t.Errorf("%d %v", res.StatusCode, res.Header)
	}
	text(res)
	if f := h.pages.frame(); f.Page != "not-found" || f.Status != 404 || !f.NoIndex {
		t.Errorf("frame %+v", f)
	}
	res = h.do("GET", "/og.jpg", nil, nil)
	if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "public, max-age=3600" || text(res) != "jpeg" {
		t.Errorf("static: %d %v", res.StatusCode, res.Header)
	}
	// /api is the HTML 404 without CSP (the proxy skipped /api*), /api/x JSON.
	res = h.do("GET", "/api", nil, nil)
	if res.StatusCode != 404 || res.Header.Get("Content-Security-Policy") != "" || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
		t.Errorf("/api: %d %v", res.StatusCode, res.Header)
	}
	text(res)
	res = h.do("DELETE", "/api/drain/status", nil, nil)
	if res.Header.Get("Cache-Control") != noStore {
		t.Error(res.Header.Get("Cache-Control"))
	}
	expect(t, res, 404, `{"error":"not_found"}`)
	expect(t, h.do("GET", "/api/health", nil, nil), 200, `{"ok":true}`)
	res = h.do("DELETE", "/api/health", nil, nil)
	expect(t, res, 405, "")
	res = h.do("OPTIONS", "/api/removebg", nil, nil)
	if res.StatusCode != 204 || res.Header.Get("Allow") != "OPTIONS, POST" {
		t.Errorf("%d %q", res.StatusCode, res.Header.Get("Allow"))
	}
	res = h.do("POST", "/api/removebg/?x=1", nil, nil)
	if res.StatusCode != 308 || res.Header.Get("Location") != "/api/removebg?x=1" {
		t.Errorf("%d %q", res.StatusCode, res.Header.Get("Location"))
	}
}

func TestLogoutBodyIsJSON(t *testing.T) {
	h := newHarness(t, nil)
	res := h.do("POST", "/api/auth/logout", nil, nil)
	var v map[string]any
	if err := json.Unmarshal([]byte(text(res)), &v); err != nil || res.Header.Get("Content-Type") != "application/json" {
		t.Errorf("%v %q", err, res.Header.Get("Content-Type"))
	}
}
