package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func origin(t *testing.T, files map[string][]byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		// GitHub answers with a redirect to its object store.
		if !strings.HasPrefix(r.URL.Path, "/objects/") {
			http.Redirect(w, r, "/objects"+r.URL.Path, http.StatusFound)
			return
		}
		data, ok := files[strings.TrimPrefix(r.URL.Path, "/objects/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func quiet(string, ...any) {}

func TestDownloadsVerifiesAndKeeps(t *testing.T) {
	good := []byte("the audited network")
	list := []Model{{"a.onnx", sum(good)}}
	srv, hits := origin(t, map[string][]byte{"a.onnx": good})
	dir := t.TempDir()

	if err := Ensure(context.Background(), dir, srv.URL, list, srv.Client(), quiet); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "a.onnx"))
	if string(got) != string(good) {
		t.Fatal("model not in place")
	}
	if info, _ := os.Stat(filepath.Join(dir, "a.onnx")); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %o", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(dir, "a.onnx.descarga")); !os.IsNotExist(err) {
		t.Error("no temporary file may be left")
	}
	before := hits.Load()
	if err := Ensure(context.Background(), dir, srv.URL, list, srv.Client(), quiet); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != before {
		t.Error("a present, verified model is not downloaded again")
	}
}

// Declared difference: a present file is hashed too; one that does not match
// is replaced by a verified download.
func TestPresentButWrongIsDownloadedAgain(t *testing.T) {
	good := []byte("the audited network")
	srv, _ := origin(t, map[string][]byte{"a.onnx": good})
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.onnx"), []byte("truncated or substituted"), 0o600)
	if err := Ensure(context.Background(), dir, srv.URL, []Model{{"a.onnx", sum(good)}}, srv.Client(), quiet); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "a.onnx")); string(got) != string(good) {
		t.Error("the wrong model must be replaced")
	}
}

func TestRefusesToStartWithoutTheAuditedModel(t *testing.T) {
	srv, _ := origin(t, map[string][]byte{"a.onnx": []byte("another network")})
	dir := t.TempDir()
	err := Ensure(context.Background(), dir, srv.URL, []Model{{"a.onnx", sum([]byte("the audited network"))}}, srv.Client(), quiet)
	if err == nil || !strings.Contains(err.Error(), "no se arranca") {
		t.Fatalf("got %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("nothing may be left behind: %v", entries)
	}
	err = Ensure(context.Background(), dir, srv.URL, []Model{{"missing.onnx", sum(nil)}}, srv.Client(), quiet)
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("got %v", err)
	}
}

func TestPinnedList(t *testing.T) {
	want := map[string]bool{"isnet-general-use.onnx": true, "u2net.onnx": true, "silueta.onnx": true, "u2netp.onnx": true}
	if len(List) != 4 {
		t.Fatal(List)
	}
	for _, m := range List {
		if !want[m.File] || len(m.SHA256) != 64 {
			t.Errorf("%+v", m)
		}
	}
}
