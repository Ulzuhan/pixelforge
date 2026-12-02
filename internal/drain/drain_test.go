package drain

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/queue"
)

type fakeQueue struct{ st queue.Status }

func (f *fakeQueue) Status() queue.Status { return f.st }

// shortDir is a fresh directory path under /tmp (a socket path must fit in
// ~100 bytes, and t.TempDir() is long on macOS). The directory itself is
// left for Listen to create.
func shortDir(t *testing.T) string {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "pfd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	return filepath.Join(base, "private")
}

const lease = "0123456789abcdef0123456789abcdef"
const other = "fedcba9876543210fedcba9876543210"

// raw sends bytes and returns everything the server writes before closing.
func raw(t *testing.T, sock string, payload []byte) string {
	t.Helper()
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write(payload)
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	out, _ := io.ReadAll(conn)
	return string(out)
}

func TestSocketContract(t *testing.T) {
	q := &fakeQueue{}
	s := NewState(q)
	dir := shortDir(t)
	l, err := Listen(dir, s)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	sock := filepath.Join(dir, SocketName)

	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %o, want 0700", info.Mode().Perm())
	}
	if info, _ := os.Stat(sock); info.Mode().Perm() != 0o600 {
		t.Errorf("socket mode %o, want 0600", info.Mode().Perm())
	}
	if !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(s.Instance()) {
		t.Errorf("instance %q", s.Instance())
	}

	want := func(fields string) string {
		return `{"ok":true,"instancia":"` + s.Instance() + `",` + fields + "}\n"
	}
	// status without a lease taken: refused.
	if got := raw(t, sock, []byte("status "+lease+"\n")); got != "{\"ok\":false}\n" {
		t.Errorf("status before begin: %q", got)
	}
	release, ok := s.Admit()
	if !ok {
		t.Fatal("open: admitted")
	}
	q.st = queue.Status{Active: 1, Waiting: 0, Max: 1}
	if got := raw(t, sock, []byte("begin "+lease+"\n")); got != want(`"cerrado":true,"admitidas":1,"activos":1,"esperando":0,"listo":false`) {
		t.Errorf("begin: %q", got)
	}
	if _, ok := s.Admit(); ok {
		t.Error("closed: new requests are not admitted")
	}
	if got := raw(t, sock, []byte("begin "+lease+"\n")); !strings.Contains(got, `"ok":true`) {
		t.Errorf("begin again with the same lease is idempotent: %q", got)
	}
	if got := raw(t, sock, []byte("begin "+other+"\n")); got != "{\"ok\":false}\n" {
		t.Errorf("another lease: %q", got)
	}
	if got := raw(t, sock, []byte("resume "+other+"\n")); got != "{\"ok\":false}\n" {
		t.Errorf("resume with another lease: %q", got)
	}
	release()
	release() // once only
	q.st = queue.Status{Max: 1}
	if got := raw(t, sock, []byte("status "+lease+"\n")); got != want(`"cerrado":true,"admitidas":0,"activos":0,"esperando":0,"listo":true`) {
		t.Errorf("status when drained: %q", got)
	}
	if got := raw(t, sock, []byte("resume "+lease+"\n")); got != want(`"cerrado":false,"admitidas":0,"activos":0,"esperando":0,"listo":false`) {
		t.Errorf("resume: %q", got)
	}
	if _, ok := s.Admit(); !ok {
		t.Error("reopened: admitted again")
	}
	if got := raw(t, sock, []byte("status "+lease+"\n")); got != "{\"ok\":false}\n" {
		t.Errorf("status after resume: %q", got)
	}

	// Malformed lines get {"ok":false}; oversize lines, bytes after the
	// newline, or a line split into pieces are handled as Node did.
	for _, line := range []string{"status " + lease + "\r", "STATUS " + lease, "status " + strings.ToUpper(lease), "status", "drop " + lease, ""} {
		if got := raw(t, sock, []byte(line+"\n")); got != "{\"ok\":false}\n" {
			t.Errorf("%q: %q", line, got)
		}
	}
	if got := raw(t, sock, []byte(strings.Repeat("x", 49))); got != "" {
		t.Errorf("more than 48 bytes: closed without an answer, got %q", got)
	}
	if got := raw(t, sock, []byte("status "+lease+"\nmore")); got != "" {
		t.Errorf("bytes after the newline: no answer, got %q", got)
	}
	// High bits are dropped, as chunk.toString("ascii") did.
	masked := []byte("begin " + lease + "\n")
	masked[0] |= 0x80
	if got := raw(t, sock, masked); !strings.Contains(got, `"ok":true`) {
		t.Errorf("high bit: %q", got)
	}
	raw(t, sock, []byte("resume "+lease+"\n"))
	// In two writes.
	conn, _ := net.Dial("unix", sock)
	conn.Write([]byte("status "))
	time.Sleep(50 * time.Millisecond)
	conn.Write([]byte(lease + "\n"))
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	out, _ := io.ReadAll(conn)
	conn.Close()
	if string(out) != "{\"ok\":false}\n" {
		t.Errorf("split request: %q", out)
	}
}

func TestSilentClientIsDropped(t *testing.T) {
	dir := shortDir(t)
	l, err := Listen(dir, NewState(&fakeQueue{}))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	conn, _ := net.Dial("unix", filepath.Join(dir, SocketName))
	defer conn.Close()
	start := time.Now()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	out, _ := io.ReadAll(conn)
	if len(out) != 0 || time.Since(start) < 1400*time.Millisecond || time.Since(start) > 3*time.Second {
		t.Errorf("closed after %v with %q, want ~1.5 s and nothing", time.Since(start), out)
	}
}

func TestListenRefusesStaleOrInvalidDirectories(t *testing.T) {
	dir := shortDir(t)
	os.Mkdir(dir, 0o700)
	if _, err := Listen(dir, NewState(&fakeQueue{})); err == nil {
		t.Error("an existing directory must not be adopted")
	}
	if _, err := Listen("relative/dir", NewState(&fakeQueue{})); !errors.Is(err, ErrInvalidDir) {
		t.Errorf("relative: %v", err)
	}
	long := "/tmp/" + strings.Repeat("d", 100)
	if _, err := Listen(long, NewState(&fakeQueue{})); !errors.Is(err, ErrInvalidDir) {
		t.Errorf("too long: %v", err)
	}
}

func TestClientContract(t *testing.T) {
	s := NewState(&fakeQueue{})
	dir := shortDir(t)
	l, err := Listen(dir, s)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	run := func(dir string, args ...string) (int, string) {
		var out, errOut bytes.Buffer
		code := Main(args, dir, &out, &errOut)
		return code, out.String()
	}
	for _, args := range [][]string{{}, {"begin"}, {"begin", lease, "x"}, {"start", lease}, {"begin", strings.ToUpper(lease)}, {"begin", lease + "\n"}} {
		if code, out := run(dir, args...); code != 2 || out != "" {
			t.Errorf("%q: exit %d, out %q", args, code, out)
		}
	}
	if code, _ := run("", "begin", lease); code != 2 {
		t.Error("without PIXELFORGE_DRAIN_DIR: exit 2")
	}
	if code, out := run(dir, "status", lease); code != 2 || out != "" {
		t.Errorf("ok:false is exit 2 and nothing printed: %d %q", code, out)
	}
	code, out := run(dir, "begin", lease)
	if code != 0 || out != `{"ok":true,"instancia":"`+s.Instance()+`","cerrado":true,"admitidas":0,"activos":0,"esperando":0,"listo":true}`+"\n" {
		t.Errorf("begin: %d %q", code, out)
	}
	if code, _ := run(filepath.Join(dir, "missing"), "status", lease); code != 2 {
		t.Error("no socket: exit 2")
	}
}

// fakeServer answers every connection with answer (or never, when answer
// is "").
func fakeServer(t *testing.T, answer string) string {
	t.Helper()
	dir := shortDir(t)
	os.Mkdir(dir, 0o700)
	l, err := net.Listen("unix", filepath.Join(dir, SocketName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 64)
				c.Read(buf)
				if answer == "" {
					time.Sleep(4 * time.Second)
					return
				}
				c.Write([]byte(answer))
			}()
		}
	}()
	return dir
}

func TestClientAgainstOtherServers(t *testing.T) {
	var out bytes.Buffer
	// Re-serialised as JSON.stringify would: compact, numbers as JavaScript.
	dir := fakeServer(t, "{ \"ok\" : true, \"n\": 1.0, \"e\": 1e2, \"s\": \"\\u00e9\" }\n")
	if code := Main([]string{"status", lease}, dir, &out, io.Discard); code != 0 || out.String() != `{"ok":true,"n":1,"e":100,"s":"é"}`+"\n" {
		t.Errorf("got %d %q", code, out.String())
	}
	for name, answer := range map[string]string{
		"ok is not true": `{"ok":"true"}`,
		"not json":       "nope",
		"not an object":  "[true]",
		"over 256 chars": `{"ok":true,"x":"` + strings.Repeat("a", 250) + `"}`,
	} {
		if code := Main([]string{"status", lease}, fakeServer(t, answer), io.Discard, io.Discard); code != 2 {
			t.Errorf("%s: exit %d, want 2", name, code)
		}
	}
	start := time.Now()
	if code := Main([]string{"status", lease}, fakeServer(t, ""), io.Discard, io.Discard); code != 2 || time.Since(start) > 3500*time.Millisecond {
		t.Errorf("a silent server: exit %d after %v, want 2 within ~2 s", code, time.Since(start))
	}
}
