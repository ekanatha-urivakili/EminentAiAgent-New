package webtools

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchImage(t *testing.T) {
	robots := ""
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /"))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("other site"))
	}))
	t.Cleanup(other.Close)
	mux := http.NewServeMux()
	page := func(path, contentType, body string) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			_, _ = w.Write([]byte(body))
		})
	}
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, _ *http.Request) {
		if robots == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(robots))
	})
	page("/pic.png", "image/png", "picture")
	page("/post", "text/html; charset=utf-8", `<head><meta name="x" content="y"><meta content='/pic.png?a=1&amp;b=2' property='og:image'></head>`)
	page("/plain", "text/html", `<p>no picture</p>`)
	page("/file", "text/html", `<meta property="og:image" content="file:///etc/passwd">`)
	page("/pdf", "application/pdf", "%PDF")
	mux.Handle("GET /away", http.RedirectHandler(other.URL+"/x.png", http.StatusFound))
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	fetch := func(path string, limit int64) (string, error) {
		raw, err := fetchImage(t.Context(), ts.Client(), ts.URL+path, limit)
		return string(raw), err
	}

	for _, path := range []string{"/pic.png", "/post"} {
		if got, err := fetch(path, 100); err != nil || got != "picture" {
			t.Errorf("%s: got %q %v", path, got, err)
		}
	}
	for path, want := range map[string]error{"/plain": ErrNoPicture, "/file": ErrNoPicture, "/pdf": ErrNoPicture} {
		if _, err := fetch(path, 100); !errors.Is(err, want) {
			t.Errorf("%s: got %v", path, err)
		}
	}
	if _, err := fetch("/pic.png", 3); !errors.Is(err, ErrTooLarge) {
		t.Errorf("over the limit: got %v", err)
	}
	var disallowed DisallowedError
	if _, err := fetch("/away", 100); !errors.As(err, &disallowed) {
		t.Errorf("a redirect to a site that disallows apps: got %v", err)
	}
	robots = "User-agent: *\nDisallow: /post"
	if _, err := fetch("/post", 100); !errors.As(err, &disallowed) || !strings.Contains(err.Error(), "screenshot") {
		t.Errorf("a disallowed page: got %v", err)
	}
	if _, err := FetchImage(t.Context(), ts.URL+"/pic.png", 100); !errors.Is(err, ErrBlockedAddress) {
		t.Errorf("a loopback address: got %v", err)
	}
}

func TestRobotsAllow(t *testing.T) {
	const instagram = "# Notice: automated collection is prohibited\nUser-agent: Googlebot\nDisallow: /ajax/\n\nUser-agent: *\nDisallow: /\n\nSitemap: https://x/y.xml"
	for _, tc := range []struct {
		robots, path string
		want         bool
	}{
		{"", "/a", true},
		{instagram, "/p/abc/", false},
		{"User-agent: a\nUser-agent: *\nDisallow: /x", "/x/1", false},
		{"User-agent: *\nDisallow: /\nAllow: /pub", "/pub/1", true},
		{"User-agent: *\nDisallow: /a\nAllow: /a", "/a", true},
		{"User-agent: *\nDisallow:", "/a", true},
		{"User-agent: *\nDisallow: /\n\nUser-agent: EminentAI-Local\nDisallow: /no", "/yes", true},
		{"User-agent: *\nDisallow: /\n\nUser-agent: eminentai-local\n", "/yes", true},
		{"User-agent: *\nDisallow: /*.png$", "/a/b.png", false},
		{"User-agent: *\nDisallow: /*.png$", "/a/b.png?x=1", true},
		{"User-agent: *\nDisallow: /a$", "/ab", true},
	} {
		if got := robotsAllow(tc.robots, tc.path); got != tc.want {
			t.Errorf("%q for %q: got %v", tc.robots, tc.path, got)
		}
	}
}
