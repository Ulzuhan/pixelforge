// Package sweep is the orphan sweep of src/instrumentation-node.ts and the
// process routes: anything in the temporary directory older than 30 minutes
// (by its own mtime) is removed, at start-up and every 30 minutes. A job's
// directory is removed by its request; this catches what a crash left behind,
// which are users' images.
package sweep

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// MaxAge is both the age that makes an entry an orphan and the interval.
const MaxAge = 30 * time.Minute

// Once removes the entries of dir older than MaxAge. Errors are ignored, as
// in Node: a missing directory just means nothing to sweep.
func Once(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		target := filepath.Join(dir, e.Name())
		info, err := os.Stat(target)
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > MaxAge {
			_ = os.RemoveAll(target)
		}
	}
}

// Run sweeps now and then every MaxAge until ctx ends; done is closed then.
func Run(ctx context.Context, dir string) (done <-chan struct{}) {
	ch := make(chan struct{})
	go func() {
		defer close(ch)
		Once(dir, time.Now())
		t := time.NewTicker(MaxAge)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				Once(dir, time.Now())
			}
		}
	}()
	return ch
}
