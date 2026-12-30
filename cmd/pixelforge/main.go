// Command pixelforge is the whole PixelForge server: API, page decisions and
// the web bundle in one binary, replacing the Next.js (Node) server. Node
// stays to build the interface and run the test suites, not to serve. The
// image engines stay in Python (python/process.py), one process per job.
//
//	pixelforge                      serve (HOSTNAME:PORT, default 0.0.0.0:3000)
//	pixelforge container            the four ONNX models verified (downloaded if needed), then serve:
//	                                the container's command (scripts/container-entrypoint.mjs)
//	pixelforge models               only the models, then exit
//	pixelforge health               GET the local /api/health; exit 0 only on 200
//	pixelforge drain ACTION LEASE   the private drain control (scripts/drain-control.mjs)
//
// Called as `pixelforge-drain` (a symlink at /usr/local/bin/pixelforge-drain,
// the neutral path the KaiCorp CD runs inside the container), it is the drain
// control without the subcommand word.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/config"
	"github.com/Ulzuhan/pixelforge/internal/drain"
	"github.com/Ulzuhan/pixelforge/internal/httpapi"
	"github.com/Ulzuhan/pixelforge/internal/models"
	"github.com/Ulzuhan/pixelforge/internal/oidc"
	"github.com/Ulzuhan/pixelforge/internal/page"
	"github.com/Ulzuhan/pixelforge/internal/queue"
	"github.com/Ulzuhan/pixelforge/internal/ratelimit"
	"github.com/Ulzuhan/pixelforge/internal/revocations"
	"github.com/Ulzuhan/pixelforge/internal/runner"
	"github.com/Ulzuhan/pixelforge/internal/session"
	"github.com/Ulzuhan/pixelforge/internal/sessioncheck"
	"github.com/Ulzuhan/pixelforge/internal/sweep"
	"github.com/Ulzuhan/pixelforge/internal/web"
)

func main() {
	log.SetFlags(0)
	if filepath.Base(os.Args[0]) == "pixelforge-drain" {
		os.Exit(drain.Main(os.Args[1:], os.Getenv("PIXELFORGE_DRAIN_DIR"), os.Stdout, os.Stderr))
	}
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "", "serve":
		if err := serve(false); err != nil {
			log.Fatalf("[pixelforge] %v", err)
		}
	case "container":
		if err := serve(true); err != nil {
			log.Fatalf("[pixelforge] %v", err)
		}
	case "models":
		if err := ensureModels(context.Background(), modelsDir()); err != nil {
			log.Fatal(err)
		}
	case "health":
		if err := health(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "drain":
		os.Exit(drain.Main(os.Args[2:], os.Getenv("PIXELFORGE_DRAIN_DIR"), os.Stdout, os.Stderr))
	default:
		fmt.Fprintln(os.Stderr, "usage: pixelforge [serve|container|models|health|drain ACTION LEASE]")
		os.Exit(2)
	}
}

// modelsDir is `process.env.U2NET_HOME || "/models"`, without the rest of
// the configuration (the models need no secret).
func modelsDir() string {
	if dir := os.Getenv("U2NET_HOME"); dir != "" {
		return dir
	}
	return "/models"
}

func ensureModels(ctx context.Context, dir string) error {
	return models.Ensure(ctx, dir, models.Base, models.List, nil, log.Printf)
}

// ─── Serving ────────────────────────────────────────────────────────

func serve(withModels bool) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if withModels {
		if err := ensureModels(context.Background(), cfg.ModelsDir); err != nil {
			return err
		}
	}

	logger := log.New(os.Stderr, "", 0)
	revoked := revocations.New(cfg.StateDir)
	jobs := queue.New(cfg.Queue, func() queue.Memory {
		return queue.ReadMemory(cfg.Queue.MinMemMiB, cfg.Queue.MinCgroupMiB)
	}, logger.Printf)
	drainState := drain.NewState(jobs)

	// The private drain socket, before anything listens: a directory that
	// already exists (stale, or somebody else's) stops the start, as in Node.
	if cfg.DrainDir != "" {
		if _, err := drain.Listen(cfg.DrainDir, drainState); err != nil {
			return fmt.Errorf("drain control: %w", err)
		}
	}

	checks, err := sessioncheck.FromEnv("PIXELFORGE")
	if err != nil {
		return err
	}
	if checks != nil && !cfg.OIDCConfigured() {
		return sessioncheck.ErrUnavailable
	}
	if checks != nil {
		revoked.AccountMode()
	}
	api := httpapi.New(httpapi.Options{
		SessionCheck: checks,
		Config:       cfg,
		Renderer:     renderer(),
		Sessions:     session.New(cfg.SessionSecret, cfg.SessionTTLMs, cfg.Production, revoked),
		Revocations:  revoked,
		OIDC:         oidc.NewClient(cfg.OIDC, oidc.Timeout),
		Queue:        jobs,
		Drain:        drainState,
		Runner:       &runner.Runner{Python: cfg.Python, Env: runner.Env(os.LookupEnv)},
		Limiter:      ratelimit.New(),
		Logger:       logger,
	})

	// Handlers run under this context; cancelling it is how shutdown stops
	// jobs that would otherwise outlive the grace period.
	base, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()

	srv := &http.Server{
		Addr:    cfg.Addr,
		Handler: api,
		// Node's headersTimeout. The 5-minute requestTimeout is set per
		// request by the middleware: a global ReadTimeout would also cancel a
		// job still running once it expired, and a WriteTimeout would cut
		// long responses in half.
		ReadHeaderTimeout: time.Minute,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return base },
		ErrorLog:          log.New(os.Stderr, "[pixelforge http] ", 0),
	}
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}

	tasks, stopTasks := context.WithCancel(context.Background())
	swept := sweep.Run(tasks, cfg.TmpDir)

	log.Printf("[pixelforge] listening on %s", srv.Addr)
	served := make(chan error, 1)
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			served <- err
			return
		}
		served <- nil
	}()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-served:
		stopTasks()
		<-swept
		return err
	case sig := <-signals:
		log.Printf("[pixelforge] %s: no longer accepting requests", sig)
	}
	shutdown(srv, api, cancelBase, budget(cfg.ShutdownBudget))
	stopTasks()
	<-swept
	log.Println("[pixelforge] stopped")
	return nil
}

// Budget splits the time allowed to stop. Everything fits INSIDE the total:
// the container gives 10 s before SIGKILL.
type Budget struct {
	Total    time.Duration
	Grace    time.Duration // for requests to finish by themselves
	Handlers time.Duration // for handlers to notice their cancelled context
}

func budget(total time.Duration) Budget {
	return Budget{Total: total, Grace: total / 2, Handlers: total / 4}
}

// inFlight is what shutdown needs from the server (*httpapi.Server).
type inFlight interface {
	InFlight() int64
	WaitIdle(timeout time.Duration) bool
}

// shutdown stops in order: stop accepting and let in-flight requests finish;
// if they will not, cancel them (which kills their Python process groups)
// and wait for the handlers to clean up their job directories; if even that
// does not do it, cut the connections.
func shutdown(srv *http.Server, api inFlight, cancelBase context.CancelFunc, b Budget) {
	deadline := time.Now().Add(b.Total)
	left := func() time.Duration { return max(0, time.Until(deadline)) }

	ctx, cancel := context.WithTimeout(context.Background(), min(b.Grace, left()))
	err := srv.Shutdown(ctx)
	cancel()
	if err != nil {
		log.Printf("[pixelforge] %d request(s) still running; cancelling them", api.InFlight())
		cancelBase()
		if !api.WaitIdle(min(b.Handlers, left())) {
			_ = srv.Close()
			if !api.WaitIdle(left()) {
				log.Printf("[pixelforge] WARNING: %d handler(s) did not finish in time", api.InFlight())
			}
		}
	}
}

// ─── Subcommands ────────────────────────────────────────────────────

// health is the container's health check: GET /api/health on the local
// port, healthy only on 200, redirects not followed.
func health() error {
	cfg, err := config.LoadFrom(func(name string) (string, bool) {
		if name == "PIXELFORGE_DRAIN_DIR" {
			return "", false // the check needs no drain directory
		}
		return os.LookupEnv(name)
	})
	if err != nil {
		return err
	}
	client := &http.Client{
		Timeout: 4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Get("http://127.0.0.1:" + cfg.Port + "/api/health")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("health: %d", res.StatusCode)
	}
	return nil
}

// renderer is the page.Renderer of the web bundle: the Vite build embedded in
// internal/web, drawn with the request's CSP nonce.
func renderer() page.Renderer { return web.New() }
