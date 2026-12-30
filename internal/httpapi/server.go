// Package httpapi is the HTTP side of PixelForge: the router, the middleware,
// the API routes and the page decisions, behaving over HTTP exactly as the
// Next.js server did (routes, status codes, JSON bodies, cookies, headers).
// The HTML itself is drawn by a page.Renderer (internal/web); the server only
// decides which page and with what data.
package httpapi

import (
	"bytes"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/config"
	"github.com/Ulzuhan/pixelforge/internal/drain"
	"github.com/Ulzuhan/pixelforge/internal/oidc"
	"github.com/Ulzuhan/pixelforge/internal/page"
	"github.com/Ulzuhan/pixelforge/internal/queue"
	"github.com/Ulzuhan/pixelforge/internal/ratelimit"
	"github.com/Ulzuhan/pixelforge/internal/revocations"
	"github.com/Ulzuhan/pixelforge/internal/runner"
	"github.com/Ulzuhan/pixelforge/internal/session"
	"github.com/Ulzuhan/pixelforge/internal/sessioncheck"
)

// Options is everything New needs.
type Options struct {
	SessionCheck *sessioncheck.Client
	Config       config.Config
	Renderer     page.Renderer
	Sessions     *session.Sessions
	Revocations  *revocations.Store
	OIDC         *oidc.Client
	Queue        *queue.Queue
	Drain        *drain.State
	Runner       *runner.Runner
	Limiter      *ratelimit.Limiter
	// Logger defaults to a logger on stderr.
	Logger *log.Logger
	// Now defaults to time.Now (cookie expiry dates).
	Now func() time.Time
}

// Server is the whole HTTP surface.
type Server struct {
	checks      *sessioncheck.Client
	cfg         config.Config
	renderer    page.Renderer
	assets      http.Handler
	sessions    *session.Sessions
	revocations *revocations.Store
	oidc        *oidc.Client
	queue       *queue.Queue
	drain       *drain.State
	runner      *runner.Runner
	limiter     *ratelimit.Limiter
	logger      *log.Logger
	now         func() time.Time
	mux         *http.ServeMux

	// Requests being served, so shutdown can wait for them.
	inFlight atomic.Int64
}

// New builds the server and registers every route.
func New(o Options) *Server {
	if o.Logger == nil {
		o.Logger = log.New(os.Stderr, "", 0)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Limiter == nil {
		o.Limiter = ratelimit.New()
	}
	s := &Server{
		checks:      o.SessionCheck,
		cfg:         o.Config,
		renderer:    o.Renderer,
		sessions:    o.Sessions,
		revocations: o.Revocations,
		oidc:        o.OIDC,
		queue:       o.Queue,
		drain:       o.Drain,
		runner:      o.Runner,
		limiter:     o.Limiter,
		logger:      o.Logger,
		now:         o.Now,
	}
	s.assets = o.Renderer.Assets()
	s.routes()
	return s
}

// methods maps an HTTP method to its handler for one path.
type methods map[string]http.HandlerFunc

// routes registers every path the Node server answered: one line per route
// file of src/app, with the methods it exported.
func (s *Server) routes() {
	m := http.NewServeMux()
	s.mux = m
	h := func(pattern string, ms methods) { m.Handle(pattern, dispatch(ms)) }

	h("/api/health", methods{"GET": s.health})
	h("/api/job", methods{"GET": s.jobStatus})
	h("/api/removebg", methods{"POST": s.process(removebg)})
	h("/api/vectorize", methods{"POST": s.process(vectorize)})
	h("/api/auth/login", methods{"GET": s.login})
	h("/api/auth/callback", methods{"GET": s.callback})
	h("/api/auth/logout", methods{"POST": s.logout})
	h("/api/auth/backchannel-logout", methods{"POST": s.backchannelLogout})
	// src/app/api/[...slug]/route.ts: any other /api path.
	h("/api/", methods{"GET": s.apiNotFound, "POST": s.apiNotFound, "PUT": s.apiNotFound,
		"PATCH": s.apiNotFound, "DELETE": s.apiNotFound, "HEAD": s.apiNotFound})
	// `[...slug]` needs at least one segment: /api itself is the HTML 404,
	// and registering it stops ServeMux redirecting /api to /api/.
	m.HandleFunc("/api", s.notFound)

	m.HandleFunc("/{$}", s.pageOnly(s.home))
	h("/robots.txt", methods{"GET": s.robots})
	h("/sitemap.xml", methods{"GET": s.sitemap})
	// Everything else: a file of the web bundle, or the not-found page.
	m.HandleFunc("/", s.staticOrNotFound)
}

// dispatch answers one path the way a Next route file does: the exported
// method runs, HEAD falls back to GET, OPTIONS lists what is allowed (204,
// `Allow` sorted, with HEAD and OPTIONS), and any other method is a bare 405.
func dispatch(ms methods) http.Handler {
	allowed := map[string]bool{"OPTIONS": true}
	for method := range ms {
		allowed[method] = true
		if method == "GET" {
			allowed["HEAD"] = true
		}
	}
	list := make([]string, 0, len(allowed))
	for method := range allowed {
		list = append(list, method)
	}
	slices.Sort(list)
	allow := strings.Join(list, ", ")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fn, ok := ms[r.Method]; ok {
			fn(w, r)
			return
		}
		if r.Method == http.MethodHead {
			if fn, ok := ms["GET"]; ok {
				fn(w, r)
				return
			}
		}
		if r.Method == http.MethodOptions {
			w.Header().Set("Allow", allow)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	})
}

// pageOnly is how Next answered a page for any method: rendered, except
// OPTIONS, which it refused with an empty 400.
func (s *Server) pageOnly(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fn(w, r)
	}
}

// ServeHTTP counts the request in flight, recovers a panicking handler into
// an empty 500 (what Next sent for an uncaught exception) and runs the
// middleware chain.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.inFlight.Add(1)
	defer s.inFlight.Add(-1)
	defer func() {
		if rec := recover(); rec != nil {
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			s.logger.Printf("[pixelforge] panic in %s %s: %v", r.Method, r.URL.Path, rec)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}()
	s.serve(w, r)
}

// InFlight is how many requests are being served right now.
func (s *Server) InFlight() int64 { return s.inFlight.Load() }

// WaitIdle waits until no request is in flight, or until timeout, and says
// whether the server went idle.
func (s *Server) WaitIdle(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if s.inFlight.Load() == 0 {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// health is src/app/api/health/route.ts. (Its own `no-store` never reached
// the client: next.config's /api header won, and wins here too.)
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, `{"ok":true}`)
}

// apiNotFound is src/app/api/[...slug]/route.ts.
func (s *Server) apiNotFound(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusNotFound, `{"error":"not_found"}`)
}

// render writes the page f through the renderer.
func (s *Server) render(w http.ResponseWriter, f page.Frame) {
	var buf bytes.Buffer
	if err := s.renderer.Render(&buf, f); err != nil {
		s.logger.Printf("[pixelforge] render %s: %v", f.Page, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(f.Status)
	_, _ = w.Write(buf.Bytes())
}
