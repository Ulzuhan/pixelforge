// Package queue is src/lib/turnos.ts: one FIFO shared by every user and both
// process routes (/api/removebg and /api/vectorize).
//
// Each job starts a Python that may take minutes and more than a gigabyte, on
// a machine that runs other services. So at most MaxJobs run at once (1 by
// default), at most MaxQueue wait, and before each one starts there must be
// real memory headroom both on the host (/proc/meminfo MemAvailable) and in
// the cgroup (memory.max − memory.current). Waiting is bounded by MaxWait.
//
// The semantics, counters and error kinds are Node's exactly, including which
// of the two 503s a timed-out wait gets: low memory only when nothing was
// running (the wait was the memory's fault), a full machine otherwise.
package queue

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/config"
)

// ErrQueueFull is ColaLlena: no room right now.
var ErrQueueFull = errors.New("too_busy")

// ErrCancelled is TrabajoCancelado: the caller went away while waiting.
var ErrCancelled = errors.New("cancelled")

// LowMemory is MemoriaInsuficiente: the wait ran out while memory was short
// and nothing else was running. Reason says what was short.
type LowMemory struct{ Reason string }

func (e *LowMemory) Error() string { return e.Reason }

// Memory is one look at the headroom: ok, or why not.
type Memory struct {
	OK     bool
	Reason *string // nil when the check gave no reason
}

// MemoryCheck is a ComprobadorMemoria.
type MemoryCheck func() Memory

// Status is estado().
type Status struct {
	Active          int  `json:"activos"`
	Waiting         int  `json:"esperando"`
	Max             int  `json:"max"`
	DeferredForMemo bool `json:"aplazadoPorMemoria"`
}

// Queue is the shared state (Node kept it on globalThis).
type Queue struct {
	cfg    config.Queue
	memory MemoryCheck // the default check, leerMemoriaDisponible
	logf   func(format string, args ...any)

	mu         sync.Mutex
	active     int
	waiting    []*waiter
	memTimer   *time.Timer
	reason     *string // ultimaRazonEspera
	lastMemLog time.Time
}

type waiter struct {
	check  MemoryCheck // nil: the queue's default
	done   bool        // terminado
	result chan error  // buffered: nil to start, or why not
	timer  *time.Timer // timerEspera
}

// New builds a queue. memory is the default check (nil: always ok).
func New(cfg config.Queue, memory MemoryCheck, logf func(string, ...any)) *Queue {
	if memory == nil {
		memory = func() Memory { return Memory{OK: true} }
	}
	if logf == nil {
		logf = log.Printf
	}
	return &Queue{cfg: cfg, memory: memory, logf: logf}
}

// Status is estado().
func (q *Queue) Status() Status {
	q.mu.Lock()
	defer q.mu.Unlock()
	return Status{Active: q.active, Waiting: len(q.waiting), Max: q.cfg.MaxJobs, DeferredForMemo: q.memTimer != nil}
}

// Run is conTurno(trabajo, {signal: ctx, checkMemoria: check}): job runs once
// it has a turn. check nil uses the queue's default. The errors are
// ErrQueueFull, *LowMemory, ErrCancelled, or whatever job returns.
func (q *Queue) Run(ctx context.Context, check MemoryCheck, job func() error) error {
	if ctx.Err() != nil {
		return ErrCancelled
	}
	q.mu.Lock()
	started := false
	if q.active < q.cfg.MaxJobs && len(q.waiting) == 0 {
		if q.checkFor(check)().OK {
			q.active++
			q.reason = nil
			started = true
		}
	}
	if !started {
		if len(q.waiting) >= q.cfg.MaxQueue {
			q.mu.Unlock()
			return ErrQueueFull
		}
		w := &waiter{check: check, result: make(chan error, 1)}
		w.timer = time.AfterFunc(q.cfg.MaxWait, func() { q.timedOut(w) })
		q.waiting = append(q.waiting, w)
		q.dispatchLocked()
		q.mu.Unlock()

		select {
		case err := <-w.result:
			if err != nil {
				return err
			}
		case <-ctx.Done():
			if err := q.abort(w); err != nil {
				return err
			}
		}
	} else {
		q.mu.Unlock()
	}

	defer func() {
		q.mu.Lock()
		q.active--
		q.dispatchLocked()
		q.mu.Unlock()
	}()
	return job()
}

func (q *Queue) checkFor(check MemoryCheck) MemoryCheck {
	if check != nil {
		return check
	}
	return q.memory
}

// abort is onAbort: out of the queue, unless the turn already came (then the
// job runs with its context cancelled, as in Node, and fails fast) or the
// wait already ended another way.
func (q *Queue) abort(w *waiter) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if w.done {
		return <-w.result
	}
	w.done = true
	w.timer.Stop()
	q.remove(w)
	q.dispatchLocked()
	return ErrCancelled
}

// timedOut is cancelarPorTiempo.
func (q *Queue) timedOut(w *waiter) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if w.done {
		return
	}
	w.done = true
	reason := q.reason
	lowMemory := reason != nil && *reason != "" && q.active == 0
	q.remove(w)
	if lowMemory {
		w.result <- &LowMemory{Reason: *reason}
	} else {
		w.result <- ErrQueueFull
	}
	q.dispatchLocked()
}

// remove is quitarDeCola: out of the list, and with nobody left waiting
// there is no memory timer nor reason to remember (limpiarTimerSiVacia).
func (q *Queue) remove(w *waiter) {
	for i, x := range q.waiting {
		if x == w {
			q.waiting = append(q.waiting[:i], q.waiting[i+1:]...)
			break
		}
	}
	if len(q.waiting) == 0 {
		q.stopMemTimer()
		q.reason = nil
	}
}

func (q *Queue) stopMemTimer() {
	if q.memTimer != nil {
		q.memTimer.Stop()
		q.memTimer = nil
	}
}

// dispatchLocked is despachar(): start waiting jobs in order while there are
// free slots and memory; the head waits for memory without letting anyone
// behind it pass, and memory is looked at again every Poll.
func (q *Queue) dispatchLocked() {
	for q.active < q.cfg.MaxJobs && len(q.waiting) > 0 {
		head := q.waiting[0]
		mem := q.checkFor(head.check)()
		if !mem.OK {
			reason := "memoria insuficiente"
			if mem.Reason != nil {
				reason = *mem.Reason
			}
			q.reason = &reason
			if now := time.Now(); now.Sub(q.lastMemLog) >= 10*time.Second {
				q.lastMemLog = now
				q.logf("[pixelforge] cola: trabajo aplazado por memoria (%s)", reason)
			}
			if q.memTimer == nil {
				var t *time.Timer
				t = time.AfterFunc(q.cfg.Poll, func() {
					q.mu.Lock()
					defer q.mu.Unlock()
					if q.memTimer != t {
						return // cleared (clearTimeout) after it fired
					}
					q.memTimer = nil
					q.dispatchLocked()
				})
				q.memTimer = t
			}
			break
		}
		q.stopMemTimer()
		q.reason = nil
		q.waiting = q.waiting[1:]
		q.active++
		head.done = true
		head.timer.Stop()
		head.result <- nil
	}
}
