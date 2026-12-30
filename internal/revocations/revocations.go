// Package revocations is src/lib/revocaciones.ts: who stopped having access,
// and since when.
//
// The session is a signed cookie with nothing on the server, so when the
// provider says somebody's access is gone there is no session to delete.
// Instead each revoked subject gets a mark meaning "everything issued for
// this person up to now is void": an opaque identifier and a time, pruned
// once no cookie it could stop is still alive.
//
// THE FILE IS SHARED WITH THE NODE SERVER, in both directions: a release can
// roll back to Node on the same volume and must keep every revocation. The
// format is exactly Node's:
//
//	${PIXELFORGE_STATE_DIR:-${U2NET_HOME:-/models}/estado}/revocaciones.json
//	{"<sub>": <epoch ms>, ...}        mode 0600 when created
//
// written atomically through `<file>.<pid>.tmp` + rename, with the keys in
// the order JSON.stringify(Object.fromEntries(map)) gives them. Values that
// are not numbers are ignored when reading. Any change to this format must
// make the release manual: scripts/rollback-baseline.py watches this package.
package revocations

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/jsstr"
	"github.com/Ulzuhan/pixelforge/internal/sessioncheck"
)

// Lifetime is VIDA_MS: how long a mark is kept. Past the longest session
// (24 h) it cannot stop anything.
const Lifetime = 25 * time.Hour

// FileName is the list's name inside the state directory.
const FileName = "revocaciones.json"

// Store is the list, loaded once and kept in memory, as in Node.
func (s *Store) AccountMode() {
	s.strict = &sessioncheck.Ledger{Path: s.path, Now: s.now, Lifetime: Lifetime}
}
func (s *Store) CookieRevoked(token string) (bool, error) {
	if s.strict == nil {
		return false, nil
	}
	return s.strict.Revoked(sessioncheck.CookieMark(token), 0)
}

type Store struct {
	strict *sessioncheck.Ledger
	path   string
	now    func() time.Time

	mu     sync.Mutex
	loaded bool
	keys   []string // insertion order, as a JavaScript Map keeps it
	marks  map[string]float64
}

// New is the list kept in dir/revocaciones.json.
func New(dir string) *Store {
	return &Store{path: filepath.Join(dir, FileName), now: time.Now}
}

// SetClock replaces the clock. For tests.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

// Path is where the list lives.
func (s *Store) Path() string { return s.path }

func (s *Store) nowMs() float64 { return float64(s.now().UnixMilli()) }

// load is cargar(): the file once, or an empty list when it is missing or
// unreadable. Not being able to READ the list must not take the app down;
// what cannot fail silently is writing it, and Revoke reports that.
func (s *Store) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	s.keys, s.marks = nil, map[string]float64{}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	keys, values, ok := parseEntries(raw)
	if !ok {
		return
	}
	for i, k := range keys {
		if v, isNumber := values[i].(float64); isNumber {
			s.set(k, v)
		}
	}
	s.prune()
}

// Forget is olvidarRevocaciones(): the next call reads the disk again. For
// tests.
func (s *Store) Forget() {
	s.mu.Lock()
	s.loaded = false
	s.mu.Unlock()
}

func (s *Store) set(k string, v float64) {
	if _, ok := s.marks[k]; !ok {
		s.keys = append(s.keys, k)
	}
	s.marks[k] = v
}

// prune is podar(): drops marks older than Lifetime.
func (s *Store) prune() {
	limit := s.nowMs() - float64(Lifetime/time.Millisecond)
	kept := s.keys[:0]
	for _, k := range s.keys {
		if s.marks[k] < limit {
			delete(s.marks, k)
			continue
		}
		kept = append(kept, k)
	}
	s.keys = kept
}

// Revoke is revocar(id): from now on, everything issued for id up to this
// instant is void. The mark applies in memory at once; the error says the
// file could not be written, and then the caller must answer so the provider
// retries (a revocation lost silently is worse than none).
func (s *Store) Revoke(id string) error {
	if s.strict != nil {
		return s.strict.Revoke(id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	s.prune()
	s.set(id, s.nowMs())

	if err := os.MkdirAll(filepath.Dir(s.path), 0o777); err != nil {
		return err
	}
	// Atomic: a half-written file would read as "no revocations".
	tmp := fmt.Sprintf("%s.%d.tmp", s.path, os.Getpid())
	if err := os.WriteFile(tmp, []byte(s.encode()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// RevokedAfter is revocadaDespuesDe(id, issuedAt): was this person revoked
// when that session was issued? (`issuedAt <= mark`.)
func (s *Store) RevokedAfter(id string, issuedAt float64) bool {
	if s.strict != nil {
		v, err := s.strict.Revoked(id, int64(issuedAt))
		return v || err != nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	mark, ok := s.marks[id]
	return ok && issuedAt <= mark
}

// encode is JSON.stringify(Object.fromEntries(map)): integer-like keys first
// in ascending order (that is how a JavaScript object orders them), then the
// rest in insertion order.
func (s *Store) encode() string {
	pairs := make([]jsstr.Pair, 0, len(s.keys))
	for _, k := range orderKeys(s.keys) {
		pairs = append(pairs, jsstr.Pair{Key: k, Value: s.marks[k]})
	}
	return jsstr.Object(pairs...)
}

// orderKeys is the property order of a JavaScript object built from keys.
func orderKeys(keys []string) []string {
	var indices, rest []string
	for _, k := range keys {
		if isArrayIndex(k) {
			indices = append(indices, k)
		} else {
			rest = append(rest, k)
		}
	}
	sort.SliceStable(indices, func(i, j int) bool {
		a, _ := strconv.ParseUint(indices[i], 10, 64)
		b, _ := strconv.ParseUint(indices[j], 10, 64)
		return a < b
	})
	return append(indices, rest...)
}

// isArrayIndex is a canonical integer string in 0..2^32−2.
func isArrayIndex(k string) bool {
	if k == "" || len(k) > 10 || (len(k) > 1 && k[0] == '0') {
		return false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n <= 1<<32-2
}

// parseEntries is Object.entries(JSON.parse(text)) for what the file can
// hold: an object (keys in JavaScript property order, a repeated key keeping
// its first position and its last value) or an array (its indices).
// Anything else, or text that is not JSON, is ok=false.
func parseEntries(raw []byte) (keys []string, values []any, ok bool) {
	var whole any
	if json.Unmarshal(raw, &whole) != nil {
		return nil, nil, false
	}
	switch v := whole.(type) {
	case []any:
		for i, x := range v {
			keys = append(keys, strconv.Itoa(i))
			values = append(values, x)
		}
		return keys, values, true
	case map[string]any:
		// The decoded map has the last value of each key; the order comes
		// from a second pass over the tokens.
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if _, err := dec.Token(); err != nil { // {
			return nil, nil, false
		}
		seen := map[string]bool{}
		var order []string
		for dec.More() {
			t, err := dec.Token()
			if err != nil {
				return nil, nil, false
			}
			key, _ := t.(string)
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, nil, false
			}
			if !seen[key] {
				seen[key] = true
				order = append(order, key)
			}
		}
		if _, err := dec.Token(); err != nil && !errors.Is(err, io.EOF) {
			return nil, nil, false
		}
		for _, k := range orderKeys(order) {
			keys = append(keys, k)
			values = append(values, v[k])
		}
		return keys, values, true
	}
	return nil, nil, false
}

// String is the list as Node would write it now. For tests and logs.
func (s *Store) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	return strings.Clone(s.encode())
}
