// Package web carries inside the binary what the browser needs: the Vite build
// (script, stylesheet, self-hosted fonts) together with public/ (og.jpg, the
// KaiCorp mark), and the HTML document React mounts on. One file to deploy: no
// static volume and no Node.
//
// It implements page.Renderer. The server decides which page a request gets and
// with what data; this package only draws it and serves the files.
package web

import (
	"embed"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Ulzuhan/pixelforge/internal/page"
)

// dist is the Vite build (vite.config.mts writes it here). Only a placeholder is
// committed, so a binary built without Node still compiles and serves the API:
// its pages have no interface, which is what the HTTP suites need.
//
//go:embed all:dist
var dist embed.FS

//go:embed templates/document.html
var documentHTML string

// What src/app/layout.tsx declared in its metadata.
const (
	title       = "Pixelforge — background removal and vectorisation, self-hosted"
	description = "Cut the background out of a photo or turn a logo into a scalable vector, on hardware you control. Full resolution, no watermark, nothing kept afterwards."
	imageAlt    = "Pixelforge: a photo before and after its background is removed"
)

// New returns the renderer over the embedded build. A build that is there but
// unreadable is a broken binary, and it says so at start-up rather than with a
// blank page on every request.
func New() page.Renderer {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" is embedded; Sub cannot fail on it
	}
	r, err := newRenderer(files)
	if err != nil {
		panic(err)
	}
	return r
}

type renderer struct {
	files fs.FS
	build build
	doc   *template.Template
}

func newRenderer(files fs.FS) (*renderer, error) {
	b, err := loadBuild(files)
	if err != nil {
		return nil, err
	}
	doc, err := template.New("document").Parse(documentHTML)
	if err != nil {
		return nil, fmt.Errorf("document template: %w", err)
	}
	return &renderer{files: files, build: b, doc: doc}, nil
}

// ─── The build ─────────────────────────────────────────────────────────────

// build holds the hashed names of this build, read from Vite's manifest rather
// than written by hand: a stale name is a blank page that says nothing.
type build struct {
	// Script is the entry module, "" without a Vite build.
	Script string
	Styles []string
	// Fonts are preloaded, as next/font did, so the text is not drawn twice.
	Fonts []string
	// Preload are the chunks the entry imports, fetched alongside it.
	Preload []string
}

type manifestEntry struct {
	File    string   `json:"file"`
	CSS     []string `json:"css"`
	Assets  []string `json:"assets"`
	Imports []string `json:"imports"`
	IsEntry bool     `json:"isEntry"`
}

// loadBuild reads the manifest of the build. No build is not an error (see
// dist); a manifest that does not parse, or names no entry, is.
func loadBuild(files fs.FS) (build, error) {
	raw, err := fs.ReadFile(files, ".vite/manifest.json")
	if err != nil {
		return build{}, nil
	}
	var manifest map[string]manifestEntry
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return build{}, fmt.Errorf("vite manifest: %w", err)
	}
	var b build
	seen := map[string]bool{}
	var imports func(key string)
	imports = func(key string) {
		for _, imp := range manifest[key].Imports {
			if seen[imp] {
				continue
			}
			seen[imp] = true
			if e, ok := manifest[imp]; ok {
				b.Preload = append(b.Preload, "/"+e.File)
				b.Styles = append(b.Styles, prefixed(e.CSS)...)
				imports(imp)
			}
		}
	}
	// Sorted keys: the same build always writes the same document.
	keys := make([]string, 0, len(manifest))
	for k := range manifest {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, key := range keys {
		e := manifest[key]
		if !e.IsEntry {
			continue
		}
		if b.Script != "" {
			return build{}, fmt.Errorf("vite manifest: more than one entry")
		}
		b.Script = "/" + e.File
		b.Styles = append(b.Styles, prefixed(e.CSS)...)
		for _, asset := range e.Assets {
			if strings.HasSuffix(asset, ".woff2") {
				b.Fonts = append(b.Fonts, "/"+asset)
			}
		}
		imports(key)
	}
	if b.Script == "" {
		return build{}, fmt.Errorf("vite manifest: no entry")
	}
	return b, nil
}

func prefixed(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "/" + n
	}
	return out
}

// ─── The document ──────────────────────────────────────────────────────────

type document struct {
	Lang, Nonce, Page string
	NoIndex           bool
	Title             string
	Description       string
	ImageAlt          string
	// Origin is https://PIXELFORGE_PUBLIC_HOST, for canonical and social
	// previews; "" without one, and then none is written: a canonical pointing
	// at localhost is worse than no canonical at all.
	Origin string
	// Mount is the data-* attributes of #app, already escaped.
	Mount template.HTMLAttr
	Build build
}

// Render writes the document for f. The status line is the server's.
func (r *renderer) Render(w io.Writer, f page.Frame) error {
	lang := f.Lang
	if lang == "" {
		lang = "en"
	}
	return r.doc.ExecuteTemplate(w, "document", document{
		Lang:        lang,
		Nonce:       f.Nonce,
		Page:        f.Page,
		NoIndex:     f.NoIndex,
		Title:       title,
		Description: description,
		ImageAlt:    imageAlt,
		Origin:      origin(f.Data["public-host"]),
		Mount:       mountAttrs(f.Data),
		Build:       r.build,
	})
}

// origin is what layout.tsx built with new URL(`https://${host}`): only a host
// (and port), never a path, credentials or anything else riding along.
func origin(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	u, err := url.Parse("https://" + host)
	if err != nil || u.Host != host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" ||
		strings.ContainsAny(host, "/\\?#@ ") {
		return ""
	}
	return "https://" + strings.ToLower(host)
}

// dataKey is what may follow "data-": lower case words joined by hyphens, which
// the browser hands to React as dataset.camelCase.
var dataKey = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// mountAttrs writes f.Data as data-* attributes, in key order. html/template
// will not take an attribute NAME from data, so they are built here: the name
// is checked against dataKey and the value escaped for a double-quoted
// attribute. Empty values are left out, and "page" is Frame.Page's alone.
func mountAttrs(data map[string]string) template.HTMLAttr {
	keys := make([]string, 0, len(data))
	for k, v := range data {
		if v != "" && k != "page" && dataKey.MatchString(k) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(" data-")
		b.WriteString(k)
		b.WriteString(`="`)
		b.WriteString(html.EscapeString(data[k]))
		b.WriteByte('"')
	}
	return template.HTMLAttr(b.String())
}

// ─── Static files ──────────────────────────────────────────────────────────

// Assets serves the build and public/. Files under /assets/ carry a content
// hash in their name and are cached for a year; the rest (og.jpg, the mark)
// keep their names across releases, so an hour, or a stale link card would
// live in somebody's cache forever. Anything else is a plain 404.
func (r *renderer) Assets() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		name, ok := staticName(req.URL.Path)
		if !ok || !isFile(r.files, name) {
			http.NotFound(w, req)
			return
		}
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		if name == "assets/browser-BdNxG6Zp.js" {
			// The old editor imports this fixed URL. Its contents now come
			// from the current fflate version, not the original content hash.
			w.Header().Set("Cache-Control", "no-store")
		} else if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		// Set here and not left to the host's mime.types: the runtime image may
		// not have one, and a font or a script must not depend on it.
		if ct, ok := contentTypes[path.Ext(name)]; ok {
			w.Header().Set("Content-Type", ct)
		}
		http.ServeFileFS(w, req, r.files, name)
	})
}

var contentTypes = map[string]string{
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".woff2": "font/woff2",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".svg":   "image/svg+xml",
	".ico":   "image/x-icon",
	".map":   "application/json",
}

// staticName maps a request path onto the build. It must already be clean,
// and any segment that starts with a dot is refused: that covers .vite/ (the
// manifest belongs to the build, not to the site) and .gitkeep.
func staticName(urlPath string) (string, bool) {
	if urlPath == "" || urlPath[0] != '/' || path.Clean(urlPath) != urlPath || urlPath == "/" {
		return "", false
	}
	name := urlPath[1:]
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") {
			return "", false
		}
	}
	return name, fs.ValidPath(name)
}

func isFile(files fs.FS, name string) bool {
	info, err := fs.Stat(files, name)
	return err == nil && info.Mode().IsRegular()
}
