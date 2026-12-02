package revocations

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const fixedMs = 1764660000000

func fixed() time.Time { return time.UnixMilli(fixedMs) }

// testdata/node-revocaciones.json is what src/lib/revocaciones.ts wrote with
// Date.now() fixed at fixedMs after revocar("b"), revocar("10"),
// revocar("a"), revocar("2"), revocar("b"): integer-like keys first, in
// numeric order, as JSON.stringify(Object.fromEntries(map)) puts them.
func TestWritesWhatNodeWrites(t *testing.T) {
	want, err := os.ReadFile("testdata/node-revocaciones.json")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "estado") // created on first write
	s := New(dir)
	s.SetClock(fixed)
	for _, id := range []string{"b", "10", "a", "2", "b"} {
		if err := s.Revoke(id); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("file:\n got %s\nwant %s", got, want)
	}
	info, _ := os.Stat(filepath.Join(dir, FileName))
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %o, want 0600", info.Mode().Perm())
	}
	if _, err := os.Stat(fmt.Sprintf("%s.%d.tmp", filepath.Join(dir, FileName), os.Getpid())); !os.IsNotExist(err) {
		t.Error("the temporary file must be renamed away")
	}
}

func TestReadsNodeFileAndIgnoresNonNumbers(t *testing.T) {
	dir := t.TempDir()
	content := `{"viejo":1, "vivo":1764660000000, "texto":"1764660000000", "nulo":null, "obj":{}, "vivo2": 1764659999999.5}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(dir)
	s.SetClock(fixed)
	if !s.RevokedAfter("vivo", fixedMs) || s.RevokedAfter("vivo", fixedMs+1) {
		t.Error("revoked exactly when issued <= mark")
	}
	if !s.RevokedAfter("vivo2", fixedMs-1) || s.RevokedAfter("vivo2", fixedMs) {
		t.Error("fractional marks compare as numbers")
	}
	if s.RevokedAfter("texto", 0) || s.RevokedAfter("nulo", 0) || s.RevokedAfter("obj", 0) {
		t.Error("values that are not numbers are ignored")
	}
	if s.RevokedAfter("viejo", 0) {
		t.Error("marks older than 25 h are pruned on load")
	}
	// Pruned and re-serialised on the next write, keys in their order.
	if err := s.Revoke("nuevo"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, FileName))
	want := `{"vivo":1764660000000,"vivo2":1764659999999.5,"nuevo":1764660000000}`
	if string(got) != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestPruneBoundaryIs25Hours(t *testing.T) {
	dir := t.TempDir()
	limit := fixedMs - 25*3600*1000
	content := fmt.Sprintf(`{"justo":%d,"pasado":%d}`, limit, limit-1)
	os.WriteFile(filepath.Join(dir, FileName), []byte(content), 0o600)
	s := New(dir)
	s.SetClock(fixed)
	if !s.RevokedAfter("justo", 0) {
		t.Error("a mark exactly 25 h old is kept (< limit prunes)")
	}
	if s.RevokedAfter("pasado", 0) {
		t.Error("older than 25 h is pruned")
	}
}

func TestUnreadableOrMissingIsEmpty(t *testing.T) {
	for _, content := range []string{"", "no json", "null", "5", `"x"`, "\xef\xbb\xbf{}"} {
		dir := t.TempDir()
		if content != "" {
			os.WriteFile(filepath.Join(dir, FileName), []byte(content), 0o600)
		}
		s := New(dir)
		if s.RevokedAfter("x", 0) {
			t.Errorf("%q: nobody is revoked", content)
		}
		if err := s.Revoke("y"); err != nil {
			t.Errorf("%q: writing a fresh list: %v", content, err)
		}
	}
}

func TestArrayFileUsesIndices(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, FileName), []byte(`[1764660000000,"x"]`), 0o600)
	s := New(dir)
	s.SetClock(fixed)
	if !s.RevokedAfter("0", 0) || s.RevokedAfter("1", 0) {
		t.Error("Object.entries of an array: indices as keys, numbers only")
	}
}

func TestDuplicateKeysKeepFirstPositionLastValue(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, FileName), []byte(`{"a":1764660000000,"b":1764660000000,"a":1764660000001}`), 0o600)
	s := New(dir)
	s.SetClock(fixed)
	if got := s.String(); got != `{"a":1764660000001,"b":1764660000000}` {
		t.Errorf("got %s", got)
	}
}

func TestWriteFailureIsReportedButAppliesInMemory(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	os.WriteFile(blocker, nil, 0o600)
	s := New(filepath.Join(blocker, "estado")) // a file where the directory should be
	s.SetClock(fixed)
	if err := s.Revoke("x"); err == nil {
		t.Fatal("an unwritable list must be an error (the route answers 503)")
	}
	if !s.RevokedAfter("x", fixedMs) {
		t.Error("the mark still applies in this process, as in Node")
	}
}
