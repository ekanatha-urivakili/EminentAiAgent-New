package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestHandler_CachesOnlyHashedFiles(t *testing.T) {
	h := handler(fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html>app")},
		"sw.js":                {Data: []byte("worker")},
		"manifest.webmanifest": {Data: []byte("{}")},
		"assets/main-1a2b.js":  {Data: []byte("code")},
	})
	for path, want := range map[string]struct {
		code        int
		cache, body string
	}{
		"/app/":                     {200, "no-cache", "app"},
		"/app/index.html":           {200, "no-cache", "app"},
		"/app/c/0196f3e2-0000":      {200, "no-cache", "app"}, // a deep link; the app reads the path itself
		"/app/sw.js":                {200, "no-cache", "worker"},
		"/app/assets/main-1a2b.js":  {200, "public, max-age=31536000, immutable", "code"},
		"/app/assets/main-gone.js":  {404, "", "not found"}, // never the page in place of a script
		"/app/assets/../../etc/x.y": {404, "", "not found"},
	} {
		w := get(h, path)
		if w.Code != want.code || !strings.Contains(w.Body.String(), want.body) || want.code == 200 && w.Header().Get("Cache-Control") != want.cache {
			t.Errorf("%s got %d %q %q", path, w.Code, w.Header().Get("Cache-Control"), w.Body)
		}
	}
	if ct := get(h, "/app/manifest.webmanifest").Header().Get("Content-Type"); ct != "application/manifest+json" {
		t.Errorf("manifest type %q", ct)
	}
	csp := get(h, "/app/").Header().Get("Content-Security-Policy")
	if csp == "" || strings.Contains(csp, "unsafe") {
		t.Errorf("policy %q", csp)
	}
}

func TestHandler_SaysWhenTheAppIsNotBuilt(t *testing.T) {
	if w := get(handler(fstest.MapFS{"README": {}}), "/app/"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("got %d", w.Code)
	}
}
