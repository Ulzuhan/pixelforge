package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fake writes a shell script standing in for python3 (PIXELFORGE_PYTHON).
func fake(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "python3")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestArgvAndExit(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "argv")
	r := &Runner{Python: fake(t, `printf '%s\n' "$@" > "`+out+`"; echo PIXELFORGE_NO_ES_UNA_IMAGEN >&2; exit 3`)}
	res, err := r.Run(context.Background(), "python/process.py", "removebg", "in.png", "out.png", "--model", "u2net")
	var exit interface{ ExitCode() int }
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("err %v, want exit 3", err)
	}
	if !strings.Contains(res.Stderr, "PIXELFORGE_NO_ES_UNA_IMAGEN") {
		t.Errorf("stderr %q", res.Stderr)
	}
	argv, _ := os.ReadFile(out)
	if string(argv) != "python/process.py\nremovebg\nin.png\nout.png\n--model\nu2net\n" {
		t.Errorf("argv %q", argv)
	}
	ok := &Runner{Python: fake(t, "exit 0")}
	if _, err := ok.Run(context.Background()); err != nil {
		t.Errorf("exit 0: %v", err)
	}
}

func TestMinimalEnvironment(t *testing.T) {
	env := map[string]string{
		"PATH": "/usr/bin:/bin", "HOME": "/nonexistent", "U2NET_HOME": "/models",
		"NUMBA_CACHE_DIR": "/work/numba", "PIXELFORGE_MAX_PIXELS": "1000",
		"PIXELFORGE_SESSION_SECRET": "s3cr3t", "PIXELFORGE_OIDC_CLIENT_SECRET": "otro", "AWS_SECRET_ACCESS_KEY": "x",
	}
	got := Env(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	joined := strings.Join(got, "\n")
	for _, want := range []string{"PATH=/usr/bin:/bin", "U2NET_HOME=/models", "NUMBA_CACHE_DIR=/work/numba", "PIXELFORGE_MAX_PIXELS=1000", "HOME=/nonexistent"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, secret := range []string{"s3cr3t", "otro", "AWS_"} {
		if strings.Contains(joined, secret) {
			t.Errorf("%s leaked into Python's environment", secret)
		}
	}

	// And the child sees exactly that.
	dir := t.TempDir()
	out := filepath.Join(dir, "env")
	r := &Runner{Python: fake(t, `env > "`+out+`"`), Env: got}
	if _, err := r.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	seen, _ := os.ReadFile(out)
	if strings.Contains(string(seen), "s3cr3t") || !strings.Contains(string(seen), "U2NET_HOME=/models") {
		t.Errorf("child env:\n%s", seen)
	}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// waitGone polls until pid is gone (reaped by init, or a zombie of nobody).
func waitGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for alive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d is still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A grandchild in the same group (what a library spawning a helper would
// leave) dies with the job: no orphans.
func TestTimeoutKillsTheWholeGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	r := &Runner{
		Python:  fake(t, `sleep 30 & echo $! > "`+pidFile+`"; echo PIXELFORGE_IMAGEN_DEMASIADO_GRANDE >&2; wait`),
		Timeout: 300 * time.Millisecond,
	}
	start := time.Now()
	res, err := r.Run(context.Background())
	if !errors.Is(err, ErrKilled) {
		t.Fatalf("err %v, want ErrKilled", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
	if !strings.Contains(res.Stderr, "PIXELFORGE_IMAGEN_DEMASIADO_GRANDE") {
		t.Errorf("stderr is kept on a kill: %q", res.Stderr)
	}
	raw, _ := os.ReadFile(pidFile)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if pid == 0 {
		t.Fatal("no grandchild pid")
	}
	waitGone(t, pid)
}

func TestCancelKillsAndReportsTheContext(t *testing.T) {
	r := &Runner{Python: fake(t, "sleep 30")}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	_, err := r.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want context.Canceled", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}

func TestOutputBeyondMaxBufferKills(t *testing.T) {
	r := &Runner{Python: fake(t, `head -c 11000000 /dev/zero; sleep 30`)}
	start := time.Now()
	_, err := r.Run(context.Background())
	if !errors.Is(err, ErrKilled) {
		t.Fatalf("err %v, want ErrKilled", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}
