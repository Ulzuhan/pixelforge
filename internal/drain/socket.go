package drain

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SocketName is the socket inside the private directory.
const SocketName = "control.sock"

// idle is socket.setTimeout(1500): a client silent this long is dropped.
const idle = 1500 * time.Millisecond

// maxLine is the longest request accepted, newline included.
const maxLine = 48

// ErrInvalidDir is what Node threw for a relative directory or a socket path
// over 100 bytes (sockaddr_un has little room).
var ErrInvalidDir = errors.New("Invalid private drain directory")

// Listen is iniciarControl(dir): it creates dir (0700; it must NOT exist —
// stale files are never adopted, nor someone else's listener removed),
// listens on dir/control.sock (0600) and answers in the background until the
// listener is closed.
func Listen(dir string, s *State) (net.Listener, error) {
	path := filepath.Join(dir, SocketName)
	if !filepath.IsAbs(dir) || len(path) > 100 {
		return nil, ErrInvalidDir
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// The socket file belongs to this process; closing the listener must not
	// unlink it behind the operator's back any more than Node did.
	if ul, ok := l.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	go serve(l, s)
	return l, nil
}

func serve(l net.Listener, s *State) {
	for {
		conn, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		go answer(conn, s)
	}
}

// answer is the connection handler of drain-socket.ts: read until a newline,
// which must be the last byte read; more than 48 bytes, bytes after the
// newline, an error or 1.5 s of silence end the connection without an
// answer.
func answer(conn net.Conn, s *State) {
	defer conn.Close()
	var line strings.Builder
	buf := make([]byte, 64)
	for {
		_ = conn.SetDeadline(time.Now().Add(idle))
		n, err := conn.Read(buf)
		for _, b := range buf[:n] {
			// chunk.toString("ascii") drops the high bit of every byte.
			line.WriteByte(b & 0x7f)
		}
		if line.Len() > maxLine {
			return
		}
		if text := line.String(); n > 0 {
			if end := strings.IndexByte(text, '\n'); end >= 0 {
				if end != len(text)-1 {
					return
				}
				_, _ = conn.Write([]byte(s.Control(text[:end]) + "\n"))
				return
			}
		}
		if err != nil {
			return
		}
	}
}
