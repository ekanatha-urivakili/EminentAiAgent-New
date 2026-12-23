// Package diagrams serves the page that turns Mermaid and draw.io text into pictures. The chat pages load it
// in a hidden frame. Both libraries come from the draw.io project; the Docker build puts them into drawio.
package diagrams

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed frame all:drawio
var embedded embed.FS

// contentSecurityPolicy takes everything from the page but its own scripts: "sandbox" removes its origin, so it
// has no session and no storage, and without connect-src it cannot send anything anywhere. draw.io writes style
// elements, which is why this does not run in the chat page itself.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src data:; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'self'; sandbox allow-scripts"

// Handler serves the frame below the given path prefix.
func Handler(prefix string) http.Handler {
	return handler(prefix, embedded)
}

func handler(prefix string, files fs.FS) http.Handler {
	type asset struct {
		data   []byte
		packed bool
		etag   string
	}
	assets := map[string]asset{}
	for _, dir := range []string{"frame", "drawio"} {
		entries, _ := fs.ReadDir(files, dir)
		for _, e := range entries {
			data, err := fs.ReadFile(files, path.Join(dir, e.Name()))
			if err != nil || dir == "drawio" && !strings.HasSuffix(e.Name(), ".js.gz") {
				continue
			}
			sum := sha256.Sum256(data)
			name, packed := strings.CutSuffix(e.Name(), ".gz")
			assets[name] = asset{data, packed, `"` + hex.EncodeToString(sum[:8]) + `"`}
		}
	}
	return http.StripPrefix(prefix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		if name == "" {
			name = "index.html"
		}
		a, ok := assets[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Del("X-Frame-Options") // frame-ancestors says the same with an exception for this app
		h.Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
		h.Set("Cache-Control", "no-cache") // asks each time, and gets a short "not modified"
		h.Set("ETag", a.etag)
		h.Set("Vary", "Accept-Encoding")
		data := a.data
		if a.packed {
			if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				h.Set("Content-Encoding", "gzip")
			} else if data = unpack(data); data == nil {
				http.Error(w, "the file is damaged", http.StatusInternalServerError)
				return
			}
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	}))
}

func unpack(data []byte) []byte {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		return nil
	}
	return out
}
