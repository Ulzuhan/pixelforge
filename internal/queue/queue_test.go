package queue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/config"
)

// The six scenarios of scripts/test-turnos.mjs, which ran against
// src/lib/turnos.ts, ported one to one.

func cfg(jobs, queue int, poll, wait time.Duration) config.Queue {
	return config.Queue{MaxJobs: jobs, MaxQueue: queue, Poll: poll, MaxWait: wait}
}

func ok() Memory { return Memory{OK: true} }

func low(reason string) MemoryCheck {
	return func() Memory { return Memory{OK: false, Reason: &reason} }
}

func idle(t *testing.T, q *Queue) {
	t.Helper()
	if got := q.Status(); got != (Status{Active: 0, Waiting: 0, Max: q.cfg.MaxJobs, DeferredForMemo: false}) {
		t.Errorf("status %+v, want idle", got)
	}
}

func quiet(string, ...any) {}

// 1. Four concurrent jobs with MaxJobs=1 run one at a time, in exact FIFO order.
func TestFIFOOneAtATime(t *testing.T) {
	q := New(cfg(1, 12, 100*time.Millisecond, 5*time.Second), nil, quiet)
	var active, maxSeen atomic.Int32
	var mu sync.Mutex
	var order []int
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := q.Run(context.Background(), nil, func() error {
				n := active.Add(1)
				for {
					m := maxSeen.Load()
					if n <= m || maxSeen.CompareAndSwap(m, n) {
						break
					}
				}
				mu.Lock()
				order = append(order, i)
				mu.Unlock()
				time.Sleep(30 * time.Millisecond)
				active.Add(-1)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
		// Node pushed the four in order within one tick; give each its place.
		time.Sleep(5 * time.Millisecond)
	}
	wg.Wait()
	if maxSeen.Load() != 1 {
		t.Errorf("max concurrent %d, want 1", maxSeen.Load())
	}
	for i, v := range order {
		if v != i {
			t.Fatalf("FIFO order mismatch: %v", order)
		}
	}
	idle(t, q)
}

// 2. Low memory at first: the job is deferred, then runs once it recovers.
func TestDeferredUntilMemoryRecovers(t *testing.T) {
	q := New(cfg(1, 12, 100*time.Millisecond, 3*time.Second), nil, quiet)
	var memOK atomic.Bool
	time.AfterFunc(280*time.Millisecond, func() { memOK.Store(true) })
	check := func() Memory {
		if memOK.Load() {
			return ok()
		}
		return low("test low mem")()
	}
	t0 := time.Now()
	var ran atomic.Bool
	done := make(chan error, 1)
	go func() { done <- q.Run(context.Background(), check, func() error { ran.Store(true); return nil }) }()
	time.Sleep(50 * time.Millisecond)
	if ran.Load() {
		t.Fatal("job must not start while memory is low")
	}
	if st := q.Status(); !st.DeferredForMemo || st.Waiting != 1 {
		t.Fatalf("status %+v, want deferred with one waiting", st)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if time.Since(t0) < 250*time.Millisecond {
		t.Error("should have waited for memory recovery")
	}
	idle(t, q)
}

// 3. Memory low past MaxWait, with nothing running: LowMemory.
func TestPersistentLowMemory(t *testing.T) {
	q := New(cfg(1, 12, 100*time.Millisecond, 500*time.Millisecond), nil, quiet)
	err := q.Run(context.Background(), low("test exhausted"), func() error { return errors.New("never") })
	var lm *LowMemory
	if !errors.As(err, &lm) || lm.Reason != "test exhausted" {
		t.Fatalf("got %v, want LowMemory(test exhausted)", err)
	}
	time.Sleep(150 * time.Millisecond)
	idle(t, q)
}

// 4. Queue overflow: MaxJobs=1, MaxQueue=1, the third concurrent is refused.
func TestQueueFull(t *testing.T) {
	q := New(cfg(1, 1, 100*time.Millisecond, 3*time.Second), nil, quiet)
	release := make(chan struct{})
	first := make(chan error, 1)
	go func() { first <- q.Run(context.Background(), ok, func() error { <-release; return nil }) }()
	waitFor(t, func() bool { return q.Status().Active == 1 })
	second := make(chan string, 1)
	go func() {
		_ = q.Run(context.Background(), ok, func() error { second <- "second"; return nil })
	}()
	waitFor(t, func() bool { return q.Status().Waiting == 1 })
	if err := q.Run(context.Background(), ok, func() error { return nil }); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("third: %v, want ErrQueueFull", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if got := <-second; got != "second" {
		t.Fatal(got)
	}
	waitFor(t, func() bool { return q.Status().Active == 0 })
	idle(t, q)
}

// 5. Cancelling a deferred job removes it cleanly and does not block the next.
func TestCancelWhileWaiting(t *testing.T) {
	q := New(cfg(1, 5, 100*time.Millisecond, 5*time.Second), nil, quiet)
	ctx, cancel := context.WithCancel(context.Background())
	deferred := make(chan error, 1)
	go func() {
		deferred <- q.Run(ctx, low("blocked"), func() error { return errors.New("never") })
	}()
	waitFor(t, func() bool { return q.Status().Waiting == 1 })
	cancel()
	if err := <-deferred; !errors.Is(err, ErrCancelled) {
		t.Fatalf("got %v, want ErrCancelled", err)
	}
	idle(t, q)
	ran := false
	if err := q.Run(context.Background(), ok, func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("after: %v %v", err, ran)
	}
}

// 6. One queue for the whole process (Node anchored it on globalThis so both
// routes shared it): whoever calls Run on it, removebg or vectorize, takes a
// turn of the same slots.
func TestOneQueueForBothRoutes(t *testing.T) {
	q := New(cfg(1, 12, 100*time.Millisecond, 5*time.Second), nil, quiet)
	hold := make(chan struct{})
	go q.Run(context.Background(), ok, func() error { <-hold; return nil }) // "removebg"
	waitFor(t, func() bool { return q.Status().Active == 1 })
	started := make(chan struct{})
	go q.Run(context.Background(), ok, func() error { close(started); return nil }) // "vectorize"
	waitFor(t, func() bool { return q.Status().Waiting == 1 })
	select {
	case <-started:
		t.Fatal("the second route's job must wait for the first's slot")
	case <-time.After(50 * time.Millisecond):
	}
	close(hold)
	<-started
	waitFor(t, func() bool { return q.Status().Active == 0 })
	idle(t, q)
}

// A cancelled context before anything: TrabajoCancelado at once.
func TestAlreadyCancelled(t *testing.T) {
	q := New(cfg(1, 1, time.Second, time.Second), nil, quiet)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := q.Run(ctx, ok, func() error { return nil }); !errors.Is(err, ErrCancelled) {
		t.Fatal(err)
	}
}

// A wait that times out while a job holds the slot is a full machine, not low
// memory, even if memory was also short.
func TestTimeoutWhileBusyIsQueueFull(t *testing.T) {
	q := New(cfg(1, 5, 50*time.Millisecond, 300*time.Millisecond), nil, quiet)
	hold := make(chan struct{})
	defer close(hold)
	go q.Run(context.Background(), ok, func() error { <-hold; return nil })
	waitFor(t, func() bool { return q.Status().Active == 1 })
	if err := q.Run(context.Background(), low("short"), func() error { return nil }); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("got %v, want ErrQueueFull", err)
	}
}

func TestReadMemory(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(content), 0o600)
		return p
	}
	defer func(a, b, c string) { procMeminfo, cgroupMax, cgroupCurrent = a, b, c }(procMeminfo, cgroupMax, cgroupCurrent)
	procMeminfo = write("meminfo", "MemTotal:       8000000 kB\nMemAvailable:    1048576 kB\n")
	cgroupMax = write("max", "2147483648\n")
	cgroupCurrent = write("current", "1342177280\n") // 768 MiB free
	if m := ReadMemory(1024, 768); !m.OK {
		t.Errorf("exactly at both thresholds is enough: %v", *m.Reason)
	}
	cgroupCurrent = write("current", "1342177281\n")
	m := ReadMemory(1025, 768)
	if m.OK || *m.Reason != "host MemAvailable 1024 MiB < 1025 MiB; cgroup libre 767 MiB < 768 MiB" {
		t.Errorf("got %+v", m)
	}
	cgroupMax = write("max", "max\n")
	if m := ReadMemory(0, 768); !m.OK {
		t.Error("no cgroup limit: not checked; 0 turns the host check off")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition did not become true")
		}
		time.Sleep(2 * time.Millisecond)
	}
}
