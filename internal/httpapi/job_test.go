package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
