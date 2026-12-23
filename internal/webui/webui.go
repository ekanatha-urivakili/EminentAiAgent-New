// Package webui serves the React app under /app/. The Docker build puts its files into dist.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var embedded embed.FS

// contentSecurityPolicy allows no inline script or style at all: the build puts both into files.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; script-src 'self'; style-src 'self'; " +
	"connect-src 'self'; manifest-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Handler serves the app that is built into this binary.
func Handler() http.Handler {
	dist, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err) // the directory is embedded, so this cannot happen
	}
	return handler(dist)
}

func handler(dist fs.FS) http.Handler {
	files := http.StripPrefix("/app/", http.FileServerFS(dist))
	index, indexErr := fs.ReadFile(dist, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		// The names of these files stay the same while their content changes, so ask every time.
		w.Header().Set("Cache-Control", "no-cache")
		if indexErr != nil {
			http.Error(w, "The new app is not part of this build. Build the gateway with its Dockerfile, or use the page at /.", http.StatusServiceUnavailable)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/app/")
		if info, err := fs.Stat(dist, name); err == nil && !info.IsDir() && name != "index.html" {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // the name has the hash
			}
			if strings.HasSuffix(name, ".webmanifest") {
				w.Header().Set("Content-Type", "application/manifest+json") // not in the image's type list
			}
			files.ServeHTTP(w, r)
			return
		}
		// Anything with a file ending is a missing file. A page here would be cached or run in its place.
		if path.Ext(name) != "" && name != "index.html" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
}
