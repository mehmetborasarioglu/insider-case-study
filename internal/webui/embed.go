// Package webui serves the embedded single page UI.
package webui

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"net/http"
	"strconv"
	"time"
)

//go:embed all:static
var assets embed.FS

// version is the cache-busting token for the UI bundle, set once at
// startup. Every deploy gets a fresh value, which changes the asset
// URLs in the rendered HTML and forces browsers past any stale cache.
var version = strconv.FormatInt(time.Now().UTC().Unix(), 36)

// Version returns the cache busting token. Exposed for tests and logs.
func Version() string { return version }

// Handler serves the embedded UI from "/". The root (and /index.html)
// is rendered as a template to inject the cache-busting token; every
// other asset is served straight from the embedded FS.
func Handler() (http.Handler, error) {
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}
	fileServer := http.FileServer(http.FS(sub))

	raw, err := assets.ReadFile("static/index.html")
	if err != nil {
		return nil, err
	}
	tmpl, err := template.New("index").Parse(string(raw))
	if err != nil {
		return nil, err
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			var buf bytes.Buffer
			if err := tmpl.Execute(&buf, map[string]string{"V": version}); err != nil {
				http.Error(w, "render index", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(buf.Bytes())
			return
		}
		fileServer.ServeHTTP(w, r)
	}), nil
}
