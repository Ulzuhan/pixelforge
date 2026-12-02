// Package drain is src/lib/drain-state.ts, src/lib/drain-socket.ts and
// scripts/drain-control.mjs: the private control the KaiCorp CD uses to stop
// a running container from taking new work before it is replaced.
//
// The CD runs `/usr/local/bin/pixelforge-drain begin|status|resume <lease>`
// inside the running container; in this image that is `pixelforge drain`,
// which speaks to the server over a Unix socket in a fresh private directory
// (PIXELFORGE_DRAIN_DIR, on tmpfs):
//
//	request   one ASCII line `^(begin|status|resume) [a-f0-9]{32}\n`, ≤ 48 bytes,
//	          nothing after it; the server gives up after 1.5 s of silence
//	response  {"ok":true,"instancia","cerrado","admitidas","activos","esperando","listo"}\n
//	          or {"ok":false}\n
//
// `begin` takes the lease (idempotent for the same lease), and from then on
// new process requests get 503; `status` reports with the lease; `resume`
// frees it. `admitidas` counts requests let in, from before their upload is
// read until after their cleanup, so `listo` (closed and nothing admitted,
// running or queued) means nothing is in flight. The contract is identical to
// the Node server's, so the CD drains either one the same way.
package drain

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"sync"

	"github.com/Ulzuhan/pixelforge/internal/jsstr"
	"github.com/Ulzuhan/pixelforge/internal/queue"
)

// QueueStatus is what the state needs from the job queue.
type QueueStatus interface {
	Status() queue.Status
}

// State is the process's drain state (Node kept it on globalThis).
type State struct {
	instance string
	queue    QueueStatus

	mu       sync.Mutex
	admitted int
	lease    string // "" while open
}

// NewState creates the state, with a random 16-byte instance id.
func NewState(q QueueStatus) *State {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return &State{instance: hex.EncodeToString(b[:]), queue: q}
}

// Instance is the id `instancia` reports.
func (s *State) Instance() string { return s.instance }

// Admit is admitir(): call before reading the upload. It returns false while
// a drain holds the lease, otherwise a release to call once, after the
// request's cleanup. A request already admitted can finish during a drain.
func (s *State) Admit() (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lease != "" {
		return nil, false
	}
	s.admitted++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.admitted--
			s.mu.Unlock()
		})
	}, true
}

var command = regexp.MustCompile(`^(begin|status|resume) ([a-f0-9]{32})$`)

// Control is controlar(line): the JSON answer (without the newline).
func (s *State) Control(line string) string {
	m := command.FindStringSubmatch(line)
	if m == nil {
		return `{"ok":false}`
	}
	action, lease := m[1], m[2]
	s.mu.Lock()
	if action == "begin" && s.lease == "" {
		s.lease = lease
	}
	if lease != s.lease {
		s.mu.Unlock()
		return `{"ok":false}`
	}
	if action == "resume" {
		s.lease = ""
	}
	admitted := s.admitted
	closed := s.lease != ""
	s.mu.Unlock()

	st := s.queue.Status()
	return jsstr.Object(
		jsstr.Pair{Key: "ok", Value: true},
		jsstr.Pair{Key: "instancia", Value: s.instance},
		jsstr.Pair{Key: "cerrado", Value: closed},
		jsstr.Pair{Key: "admitidas", Value: admitted},
		jsstr.Pair{Key: "activos", Value: st.Active},
		jsstr.Pair{Key: "esperando", Value: st.Waiting},
		jsstr.Pair{Key: "listo", Value: closed && admitted == 0 && st.Active == 0 && st.Waiting == 0},
	)
}
