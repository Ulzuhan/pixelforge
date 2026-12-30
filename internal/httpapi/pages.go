package httpapi

import (
	"bytes"
	"net/http"
	"strconv"

	"github.com/Ulzuhan/pixelforge/internal/page"
	"github.com/Ulzuhan/pixelforge/internal/queue"
	"github.com/Ulzuhan/pixelforge/internal/session"
	"github.com/Ulzuhan/pixelforge/internal/sessioncheck"
)

// notFoundCache is what Next sent with its not-found page, over the
// proxy's no-store.
const notFoundCache = "private, no-cache, no-store, max-age=0, must-revalidate"

// frame is the data every page shares: the account, its links and the
// footer, as src/app/layout.tsx read them.
func (s *Server) frame(r *http.Request, account *session.Account, view string, status int) page.Frame {
	data := map[string]string{}
	set := func(k, v string) {
		if v != "" {
			data[k] = v
		}
	}
	if account != nil {
		set("signed-in", "1")
		if view == "tool" {
			set("editor", s.sessions.EditorTag(account.Sub))
		}
		set("queue-wait", strconv.FormatInt(s.cfg.Queue.MaxWait.Milliseconds(), 10))
		if queue.LimitedForISNet() {
			set("limited-models", "1")
		}
		set("email", account.Email)
		if account.Name != nil {
			set("name", *account.Name)
		}
	}
	set("account-url", s.cfg.AccountURL)
	if s.cfg.FooterLinks {
		set("footer-links", "1")
	}
	set("public-host", s.cfg.PublicHost)
	q := query(r)
	if v, _ := q.Get("error"); v == "signin" {
		set("error", "signin")
	}
	if v, _ := q.Get("signed_out"); v == "1" {
		set("signed-out", "1")
	}
	return page.Frame{
		Status:  status,
		Lang:    "en",
		Nonce:   Nonce(r),
		NoIndex: status == http.StatusNotFound,
		Page:    view,
		Data:    data,
	}
}

// home is src/app/page.tsx: the front door, decided on the server. A
// stranger gets the landing page, somebody signed in gets the tool. Linked
// with `?sso=1` from the hub (exactly one sso, as Next's searchParams gave a
// list for a repeated one), it bounces straight into signing in, or cleans
// the URL when already signed in, so there is no landing flash.
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	account, err := s.account(r)
	if err != nil {
		sessioncheck.RetryPage(w, r, "PixelForge")
		return
	}
	if values := query(r).GetAll("sso"); len(values) == 1 && values[0] == "1" {
		if account != nil {
			s.pageRedirect(w, "/")
			return
		}
		if s.oidc.Configured() {
			s.pageRedirect(w, "/api/auth/login")
			return
		}
	}
	if account == nil {
		f := s.frame(r, nil, "landing", http.StatusOK)
		if s.cfg.EnrollURL != "" {
			f.Data["enroll-url"] = s.cfg.EnrollURL
		}
		if s.oidc.Configured() && s.cfg.AccountSessionURL != "" {
			f.Data["account-session-url"] = s.cfg.AccountSessionURL
		}
		s.render(w, f)
		return
	}
	s.render(w, s.frame(r, account, "tool", http.StatusOK))
}

// pageRedirect is redirect() inside a page: 307.
func (s *Server) pageRedirect(w http.ResponseWriter, location string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	redirect(w, http.StatusTemporaryRedirect, location)
}

// notFound is src/app/not-found.tsx: the HTML 404 for any path no route or
// file claims.
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", notFoundCache)
	account, _ := s.account(r)
	s.render(w, s.frame(r, account, "not-found", http.StatusNotFound))
}

// staticOrNotFound serves a file of the web bundle (GET and HEAD), or the
// not-found page. There is no SPA fallback: an unknown path is a 404.
func (s *Server) staticOrNotFound(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		catcher := &notFoundCatcher{w: w, header: w.Header().Clone()}
		s.assets.ServeHTTP(catcher, r)
		if !catcher.missing {
			if !catcher.wrote {
				catcher.commit(http.StatusOK)
			}
			return
		}
	}
	s.notFound(w, r)
}

// notFoundCatcher lets the asset handler answer, unless it answers 404:
// then nothing it wrote reaches the client and the not-found page is drawn
// instead (the renderer's 404 is not the application's).
type notFoundCatcher struct {
	w       http.ResponseWriter
	header  http.Header
	wrote   bool
	missing bool
}

func (c *notFoundCatcher) Header() http.Header { return c.header }

func (c *notFoundCatcher) WriteHeader(status int) {
	if c.wrote || c.missing {
		return
	}
	if status == http.StatusNotFound {
		c.missing = true
		return
	}
	c.commit(status)
}

func (c *notFoundCatcher) commit(status int) {
	c.wrote = true
	h := c.w.Header()
	for k := range h {
		delete(h, k)
	}
	for k, v := range c.header {
		h[k] = v
	}
	c.w.WriteHeader(status)
}

func (c *notFoundCatcher) Write(p []byte) (int, error) {
	if c.missing {
		return len(p), nil
	}
	if !c.wrote {
		c.commit(http.StatusOK)
	}
	return c.w.Write(p)
}

// Unwrap lets http.ResponseController reach the real writer.
func (c *notFoundCatcher) Unwrap() http.ResponseWriter { return c.w }

// robots is src/app/robots.ts through Next's resolveRobots. Evaluated per
// request: the public host is not known at build time.
func (s *Server) robots(w http.ResponseWriter, r *http.Request) {
	var b bytes.Buffer
	b.WriteString("User-Agent: *\nAllow: /\nDisallow: /api/\n\n")
	if s.cfg.PublicHost != "" {
		base := "https://" + s.cfg.PublicHost
		b.WriteString("Host: " + base + "\n")
		b.WriteString("Sitemap: " + base + "/sitemap.xml\n")
	}
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b.Bytes())
}

// sitemap is src/app/sitemap.ts through Next's resolveSitemap: one page, or
// an empty set without a public host (no absolute origin to write).
func (s *Server) sitemap(w http.ResponseWriter, r *http.Request) {
	var b bytes.Buffer
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	b.WriteString("<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n")
	if s.cfg.PublicHost != "" {
		b.WriteString("<url>\n<loc>https://" + s.cfg.PublicHost + "/</loc>\n")
		b.WriteString("<changefreq>monthly</changefreq>\n<priority>1</priority>\n</url>\n")
	}
	b.WriteString("</urlset>\n")
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b.Bytes())
}
