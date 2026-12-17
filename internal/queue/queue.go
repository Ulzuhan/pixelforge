// Package queue schedules FIFO per account, rotating turns across both
// process routes (/api/removebg and /api/vectorize).
//
// Each job starts a Python that may take minutes and more than a gigabyte, on
// a machine that runs other services. So at most MaxJobs run at once (1 by
// default), at most MaxQueue wait, and before each one starts there must be
// real memory headroom both on the host (/proc/meminfo MemAvailable) and in
// the cgroup (memory.max − memory.current). Waiting is bounded by MaxWait.
//
// Keep the original counters and error kinds, including which
// of the two 503s a timed-out wait gets: low memory only when nothing was
// running (the wait was the memory's fault), a full machine otherwise.
package queue

import (
	"context"
	"errors"
	"log"
	"slices"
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
	active     []*waiter
	waiting    []*waiter
	memTimer   *time.Timer
	reason     *string // ultimaRazonEspera
	lastMemLog time.Time
}

type waiter struct {
	owner string
	id    string // optional opaque handle, scoped to owner, never persisted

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
	return Status{Active: len(q.active), Waiting: len(q.waiting), Max: q.cfg.MaxJobs, DeferredForMemo: q.memTimer != nil}
}

// Run is conTurno(trabajo, {signal: ctx, checkMemoria: check}): job runs once
// it has a turn. check nil uses the queue's default. The errors are
// ErrQueueFull, *LowMemory, ErrCancelled, or whatever job returns.
func (q *Queue) Run(ctx context.Context, check MemoryCheck, job func() error) error {
	return q.RunFor(ctx, "", "", check, job)
}

// ErrDuplicate prevents an ambiguous status if an account reuses a live ID.
var ErrDuplicate = errors.New("duplicate job id")

// Phase returns only the caller's own live state. Finished, unknown and
// foreign requests are deliberately indistinguishable.
func (q *Queue) Phase(owner, id string) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.phaseLocked(owner, id)
}

func (q *Queue) phaseLocked(owner, id string) string {
	if id == "" {
		return ""
	}
	for _, w := range q.active {
		if w.owner == owner && w.id == id {
			return "processing"
		}
	}
	for _, w := range q.waiting {
		if w.owner == owner && w.id == id {
			return "waiting"
		}
	}
	return ""
}

// RunFor derives owner from the signed identity, never from the job ID.
// Reserve space for other accounts even when a user submits from many tabs.
func (q *Queue) RunFor(ctx context.Context, owner, id string, check MemoryCheck, job func() error) error {
	if ctx.Err() != nil {
		return ErrCancelled
	}
	w := &waiter{owner: owner, id: id, check: check}
	q.mu.Lock()
	if q.phaseLocked(owner, id) != "" {
		q.mu.Unlock()
		return ErrDuplicate
	}
	if len(q.active) < q.cfg.MaxJobs && len(q.waiting) == 0 && q.checkFor(check)().OK {
		q.active = append(q.active, w)
		q.reason = nil
		q.mu.Unlock()
	} else {
		same := 0
		for _, other := range q.waiting {
			if other.owner == owner {
				same++
			}
		}
		if len(q.waiting) >= q.cfg.MaxQueue || same >= (q.cfg.MaxQueue+1)/2 {
			q.mu.Unlock()
			return ErrQueueFull
		}
		w.result = make(chan error, 1)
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
	}

	defer q.finish(w)
	if ctx.Err() != nil {
		return ErrCancelled
	}
	return job()
}

func (q *Queue) finish(w *waiter) {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.Index(q.active, w)
	q.active = slices.Delete(q.active, i, i+1)
	// A turn ends when the slot is released. Put this account's remaining
	// jobs after all other accounts already waiting, preserving both orders.
	// Do not retain account identities between jobs.
	if len(q.waiting) > 1 {
		var siblings []*waiter
		q.waiting = slices.DeleteFunc(q.waiting, func(v *waiter) bool {
			if v.owner != w.owner {
				return false
			}
			siblings = append(siblings, v)
			return true
		})
		q.waiting = append(q.waiting, siblings...)
	}
	q.dispatchLocked()
}

func (q *Queue) checkFor(check MemoryCheck) MemoryCheck {
	if check != nil {
		return check
	}
	return q.memory
}

// abort is onAbort: out of the queue, unless the turn already came (RunFor
// then releases the slot without starting a cancelled job) or the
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
	lowMemory := reason != nil && *reason != "" && len(q.active) == 0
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
			q.waiting = slices.Delete(q.waiting, i, i+1)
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
	for len(q.active) < q.cfg.MaxJobs && len(q.waiting) > 0 {
		// With several worker slots, prefer accounts with less running
		// work. Ties retain the rotation order and FIFO within each account.
		next, fewest := 0, len(q.active)+1
		for i, candidate := range q.waiting {
			count := 0
			for _, running := range q.active {
				if running.owner == candidate.owner {
					count++
				}
			}
			if count < fewest {
				next, fewest = i, count
			}
			if count == 0 {
				break
			}
		}
		head := q.waiting[next]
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
		q.waiting = slices.Delete(q.waiting, next, next+1)
		q.active = append(q.active, head)
		head.done = true
		head.timer.Stop()
		head.result <- nil
	}
}
