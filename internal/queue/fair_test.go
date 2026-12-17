package queue

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestAccountRotation(t *testing.T) {
	q := New(cfg(1, 6, time.Millisecond, 5*time.Second), nil, quiet)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	done := make(chan error, 7)
	var order []string
	enqueue := func(id string) {
		go func() {
			done <- q.RunFor(ctx, id[:1], id, nil, func() error {
				order = append(order, id)
				if id == "a1" {
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
				return nil
			})
		}()
		phase := "waiting"
		if id == "a1" {
			phase = "processing"
		}
		waitFor(t, func() bool { return q.Phase(id[:1], id) == phase })
	}
	for _, id := range []string{"a1", "a2", "a3", "a4"} {
		enqueue(id)
	}
	if err := q.RunFor(ctx, "a", "a5", nil, nil); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("account cap: %v", err)
	}
	for _, id := range []string{"b1", "b2", "c1"} {
		enqueue(id)
	}
	close(release)
	for range 7 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(order, []string{"a1", "b1", "c1", "a2", "b2", "a3", "a4"}) {
		t.Fatalf("order %v", order)
	}
	idle(t, q)
	for _, id := range order {
		if q.Phase(id[:1], id) != "" {
			t.Errorf("retained %q", id)
		}
	}
}

func TestAccountCancellationAndLiveHandles(t *testing.T) {
	q := New(cfg(1, 4, time.Millisecond, 3*time.Second), nil, quiet)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 2)
	for _, owner := range []string{"a", "b"} {
		go func() { done <- q.RunFor(ctx, owner, "same", low("low"), nil) }()
		waitFor(t, func() bool { return q.Phase(owner, "same") == "waiting" })
	}
	if q.Phase("c", "same") != "" {
		t.Fatal("cross-account state")
	}
	if err := q.RunFor(ctx, "a", "same", nil, nil); !errors.Is(err, ErrDuplicate) {
		t.Fatal(err)
	}
	cancel()
	for range 2 {
		if err := <-done; !errors.Is(err, ErrCancelled) {
			t.Fatal(err)
		}
	}
	idle(t, q)
	if err := q.RunFor(context.Background(), "b", "same", nil, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}
