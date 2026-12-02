// Package runner starts python/process.py for one job, as the process routes
// did with execFile: the same argv, 180 s at most, 10 MiB of stdout and
// stderr kept, and killed if the client goes away.
//
// Two declared differences from Node:
//
//   - The child gets a minimal environment (Env): Node's execFile passed it
//     the server's whole environment, session secret and OIDC client secret
//     included, which a Python dependency had no business seeing.
//   - It runs in its own process group, and a timeout or a cancellation kills
//     the whole group (SIGKILL); WaitDelay stops waiting for pipes a
//     grandchild might hold. On Linux the group's leader also dies with the
//     server (Pdeathsig). Node sent SIGTERM to the child alone.
package runner

import (
	"bytes"
	"context"
	"errors"

	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Timeout and MaxBuffer are execFile's options in the routes.
const (
	Timeout   = 180 * time.Second
	MaxBuffer = 10 * 1024 * 1024
)

// waitDelay is how long Wait waits for output pipes once the process is gone.
const waitDelay = 2 * time.Second

// envAllowed are the only variables passed to Python: what it, rembg,
// onnxruntime, numba and a dev setup actually read.
var envAllowed = []string{
	"PATH", "HOME", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TMPDIR",
	"U2NET_HOME", "NUMBA_CACHE_DIR", "XDG_DATA_HOME", "XDG_CACHE_HOME",
	"PIXELFORGE_MAX_PIXELS",
	"OMP_NUM_THREADS", "OPENBLAS_NUM_THREADS", "MKL_NUM_THREADS", "NUMBA_NUM_THREADS", "NUMEXPR_NUM_THREADS",
	"PYTHONDONTWRITEBYTECODE", "PYTHONUNBUFFERED", "PYTHONIOENCODING", "PYTHONWARNINGS",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "REQUESTS_CA_BUNDLE",
}

// Env is the environment Python gets: the allowed variables that are set.
func Env(lookup func(string) (string, bool)) []string {
	var env []string
	for _, name := range envAllowed {
		if v, ok := lookup(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}

// Runner runs one interpreter with a fixed environment.
type Runner struct {
	Python  string
	Env     []string
	Timeout time.Duration // 0: Timeout
}

// Result is what came out: stderr (for the markers) and how it ended.
type Result struct {
	Stderr string
}

// ErrKilled is a run ended by its timeout or a full output buffer.
var ErrKilled = errors.New("process killed")

// Run executes Python with args. A nil error means exit status 0. Otherwise
// the error is the exit, ErrKilled, or ctx's error when the caller cancelled;
// Stderr is filled in every case, as execFile's error carried it.
func (r *Runner) Run(ctx context.Context, args ...string) (Result, error) {
	timeout := r.Timeout
	if timeout == 0 {
		timeout = Timeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, r.Python, args...)
	cmd.Env = r.Env
	if cmd.Env == nil {
		cmd.Env = []string{}
	}
	var stdout, stderr capped
	stdout.limit, stderr.limit = MaxBuffer, MaxBuffer
	stdout.overflow, stderr.overflow = cancel, cancel
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = procAttr()
	cmd.Cancel = func() error {
		// The process handle first: it refuses once the child has been
		// reaped, so the group id cannot belong to anybody else yet.
		if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
			return err
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		return nil
	}
	cmd.WaitDelay = waitDelay

	err := cmd.Run()
	res := Result{Stderr: stderr.String()}
	switch {
	case err == nil:
		return res, nil
	case ctx.Err() != nil:
		return res, ctx.Err()
	case runCtx.Err() != nil || stdout.full() || stderr.full():
		return res, ErrKilled
	}
	return res, err
}

// capped keeps up to limit bytes and calls overflow once past it, as
// execFile killed a child whose output exceeded maxBuffer.
type capped struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	limit    int
	over     bool
	overflow func()
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := c.limit - c.buf.Len(); len(p) > room {
		c.buf.Write(p[:max(room, 0)])
		if !c.over {
			c.over = true
			go c.overflow()
		}
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

func (c *capped) full() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.over
}

func (c *capped) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}
