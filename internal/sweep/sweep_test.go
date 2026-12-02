package sweep

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOnceRemovesOnlyOrphans(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "aaaaaaaaaaaa")
	fresh := filepath.Join(dir, "bbbbbbbbbbbb")
	for _, d := range []string{old, fresh} {
		os.Mkdir(d, 0o700)
		os.WriteFile(filepath.Join(d, "input.png"), []byte("x"), 0o600)
	}
	past := time.Now().Add(-31 * time.Minute)
	os.Chtimes(old, past, past)
	Once(dir, time.Now())
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("an orphan older than 30 minutes is removed with its files")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("a running job's directory stays")
	}
	Once(filepath.Join(dir, "missing"), time.Now()) // no directory: nothing to do
}
