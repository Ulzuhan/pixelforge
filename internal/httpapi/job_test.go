package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBatchFollowsOriginalAccountAcrossSignIn(t *testing.T) {
	const key = "X-PixelForge-Editor"
	for _, route := range []string{"/api/removebg", "/api/vectorize"} {
		t.Run(route, func(t *testing.T) {
			h := newHarness(t, map[string]string{"PIXELFORGE_MAX_REQUESTS_PER_HOUR": "1"})
			load := func(cookie string) string {
				expect(t, h.do("GET", "/", nil, map[string]string{"Cookie": cookie}), 200, "")
				return h.pages.frame().Data["editor"]
			}
			first := h.cookie("original")
			tag := load(first)
			if tag == "" || tag == load(first) || load("") != "" {
				t.Fatal("only signed-in editors should get distinct tags")
			}
			headers := map[string]string{key: tag}
			check := func(cookie string, status int) {
				res := h.do("GET", "/api/job", nil, map[string]string{"Cookie": cookie, key: tag})
				expect(t, res, status, "")
			}
			check("", 401)
			other := h.cookie("other")
			check(other, 412)
			expect(t, h.process(route, "", "a.png", png, nil, headers), 401, "")
			expect(t, h.process(route, other, "a.png", png, nil, headers), 412, "")
			expect(t, h.process(route, first, "a.png", png, nil, map[string]string{key: "invalid"}), 412, "")
			// A fresh cookie for the original account still works. The refused
			// requests and probes must not have spent the single IP allowance.
			again := h.cookie("original")
			check(again, 204)
			expect(t, h.process(route, again, "a.png", png, nil, headers), 200, "")
			h.tmpEmpty()
		})
	}
}

func TestLiveJobIsPrivateAndEphemeral(t *testing.T) {
	h := newHarness(t, nil)
	cookie := h.cookie("one")
	token := strings.Repeat("24", 16)
	const key = "X-PixelForge-Job"
	get := func(c, id string) *http.Response {
		return h.do("GET", "/api/job", nil, map[string]string{"Cookie": c, key: id})
	}
	expect(t, get("", token), 401, "")
	expect(t, h.do("GET", "/api/job", nil, map[string]string{"Cookie": cookie, key: token, "Sec-Fetch-Site": "same-site"}), 403, "")
	done := make(chan *http.Response, 1)
	gate := filepath.Join(filepath.Dir(h.server.cfg.Python), "open")
	t.Cleanup(func() { _ = os.WriteFile(gate, nil, 0600) })
	go func() {
		done <- h.process("/api/removebg", cookie, "photo.png", mark("gate"), nil, map[string]string{key: token})
	}()
	until := time.Now().Add(3 * time.Second)
	for h.server.queue.Status().Active == 0 {
		if time.Now().After(until) {
			t.Fatal("job did not start")
		}
		time.Sleep(time.Millisecond)
	}
	res := get(cookie, token)
	if !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
		t.Error("cacheable response")
	}
	expect(t, res, 200, `{"phase":"processing"}`)
	expect(t, get(h.cookie("two"), token), 204, "")
	expect(t, get(cookie, "bad"), 204, "")
	expect(t, h.process("/api/vectorize", cookie, "photo.png", png, nil, map[string]string{key: token}), 409, "")
	if err := os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	output := <-done
	if !strings.Contains(output.Header.Get("Server-Timing"), "process;dur=") {
		t.Error("missing timings")
	}
	expect(t, output, 200, "")
	expect(t, get(cookie, token), 204, "")
	h.tmpEmpty()
}
