package diagrams

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	_, _ = io.WriteString(zw, "var Graph;")
	_ = zw.Close()
	h := handler("/diagrams/", fstest.MapFS{
		"frame/index.html":    {Data: []byte("<!doctype html>")},
		"drawio/viewer.js.gz": {Data: packed.Bytes()},
		"drawio/README":       {Data: []byte("notes")},
	})
	get := func(path string, header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		for i := 0; i < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		w.Header().Set("X-Frame-Options", "DENY") // the gateway sets it on every answer
		h.ServeHTTP(w, r)
		return w
	}

	page := get("/diagrams/")
	csp := page.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self';", "frame-ancestors 'self'", "sandbox allow-scripts"} {
		if !strings.Contains(csp, want) {
			t.Errorf("the policy lacks %q", want)
		}
	}
	if strings.Contains(csp, "allow-same-origin") || strings.Contains(csp, "connect-src") || page.Header().Get("X-Frame-Options") != "" {
		t.Errorf("headers: %v", page.Header())
	}
	if page.Code != 200 || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Errorf("page: %d %v", page.Code, page.Header())
	}

	if w := get("/diagrams/viewer.js"); w.Body.String() != "var Graph;" || w.Header().Get("Content-Encoding") != "" {
		t.Errorf("without gzip: %q %v", w.Body.String(), w.Header())
	}
	w := get("/diagrams/viewer.js", "Accept-Encoding", "gzip, br")
	if !bytes.Equal(w.Body.Bytes(), packed.Bytes()) || w.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
		t.Errorf("with gzip: %v", w.Header())
	}
	if again := get("/diagrams/viewer.js", "Accept-Encoding", "gzip", "If-None-Match", w.Header().Get("ETag")); again.Code != http.StatusNotModified {
		t.Errorf("a known file was sent again: %d", again.Code)
	}
	for _, path := range []string{"/diagrams/README", "/diagrams/viewer.js.gz", "/diagrams/../README", "/diagrams/x"} {
		if w := get(path); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	if real := Handler("/diagrams/"); real == nil || assetMissing(real, "/diagrams/frame.js") {
		t.Error("frame.js is not part of the binary")
	}
}

func assetMissing(h http.Handler, path string) bool {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w.Code != http.StatusOK
}
