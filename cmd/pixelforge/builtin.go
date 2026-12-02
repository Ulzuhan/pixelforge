package main

import (
	"html/template"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Ulzuhan/pixelforge/internal/page"
)

// builtinRenderer stands in for internal/web until the Vite bundle is merged:
// a bare HTML shell with the mount element and its data-* attributes, and
// the files of public/ from disk. Delete this file and return web.New() from
// renderer() when integrating.
type builtinRenderer struct{}

var shell = template.Must(template.New("shell").Parse(`<!DOCTYPE html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
{{- if .NoIndex}}<meta name="robots" content="noindex">{{end}}
<title>Pixelforge</title></head>
<body><div id="root" data-page="{{.Page}}"{{range .Attrs}} {{.Name}}="{{.Value}}"{{end}}></div>
{{- if eq .Page "not-found"}}<main><h1>Nothing at this address</h1><p><a href="/">Go home</a></p></main>{{end}}
</body></html>
`))

type attr struct {
	Name  template.HTMLAttr
	Value string
}

func (builtinRenderer) Render(w io.Writer, f page.Frame) error {
	keys := make([]string, 0, len(f.Data))
	for k := range f.Data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	attrs := make([]attr, 0, len(keys))
	for _, k := range keys {
		if f.Data[k] == "" || strings.ContainsAny(k, " \"'<>=/") {
			continue
		}
		attrs = append(attrs, attr{Name: template.HTMLAttr("data-" + k), Value: f.Data[k]})
	}
	return shell.Execute(w, struct {
		page.Frame
		Attrs []attr
	}{f, attrs})
}

// Assets serves regular files of ./public, nothing else (404 otherwise).
func (builtinRenderer) Assets() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := path.Clean("/" + r.URL.Path)
		file := filepath.Join("public", filepath.FromSlash(name))
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() || strings.HasPrefix(path.Base(name), ".") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=3600")
		http.ServeFile(w, r, file)
	})
}
