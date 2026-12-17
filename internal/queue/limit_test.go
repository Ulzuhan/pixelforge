package queue

import (
	"os"
	"path/filepath"
	"testing"
)

func TestISNetLimit(t *testing.T) {
	old := cgroupMax
	t.Cleanup(func() { cgroupMax = old })
	cgroupMax = filepath.Join(t.TempDir(), "memory.max")
	if LimitedForISNet() {
		t.Fatal("unreadable limit")
	}
	for raw, want := range map[string]bool{"max": false, "": false, "0": false, "2684354560\n": true, "2147483648": true, "4294967296": false} {
		if err := os.WriteFile(cgroupMax, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if LimitedForISNet() != want {
			t.Errorf("memory.max=%q, want limited=%t", raw, want)
		}
	}
}
