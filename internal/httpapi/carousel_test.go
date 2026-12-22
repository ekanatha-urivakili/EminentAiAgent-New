package httpapi

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/config"
)

func TestCarouselIsRoutedAndLinkedFromSettings(t *testing.T) {
	s := NewServer(config.Load(), slog.New(slog.NewTextHandler(io.Discard, nil)), nil, admission.NewController(4), stubHealth{})
	r := httptest.NewRequest(http.MethodGet, "http://localhost/carousel", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), carouselHTML) || w.Header().Get("Content-Security-Policy") != carouselCSP {
		t.Fatalf("GET /carousel got %d", w.Code)
	}

	_, nav, _ := bytes.Cut(indexHTML, []byte(`id="setNav"`))
	nav, _, _ = bytes.Cut(nav, []byte("</nav>"))
	if !bytes.Contains(nav, []byte(`href="/carousel"`)) {
		t.Error("the settings navigation has no link to Carousel Studio")
	}
}

func TestCarouselPageUsesItsOwnScriptHash(t *testing.T) {
	w := httptest.NewRecorder()
	s := &Server{}
	s.handleCarouselUI(w, httptest.NewRequest(http.MethodGet, "/carousel", nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Security-Policy") != carouselCSP || carouselCSP == contentSecurityPolicy {
		t.Fatal("carousel needs a CSP for its own inline script")
	}
}

func TestParseTrendNewsUsesOnePublisherArticlePerTopic(t *testing.T) {
	const feed = `<rss xmlns:ht="https://trends.google.com/trending/rss"><channel>
		<item><title>First topic</title><ht:news_item>
			<ht:news_item_title>Unsafe link</ht:news_item_title><ht:news_item_url>javascript:alert(1)</ht:news_item_url>
		</ht:news_item><ht:news_item>
			<ht:news_item_title>Article title</ht:news_item_title><ht:news_item_url>https://example.com/first</ht:news_item_url>
			<ht:news_item_source>Example Press</ht:news_item_source>
		</ht:news_item></item>
		<item><title>FIRST TOPIC</title><ht:news_item>
			<ht:news_item_title>Duplicate</ht:news_item_title><ht:news_item_url>https://example.com/duplicate</ht:news_item_url>
		</ht:news_item></item>
		<item><title>Next topic</title><ht:news_item>
			<ht:news_item_title>Another article</ht:news_item_title><ht:news_item_url>https://example.org/second</ht:news_item_url>
		</ht:news_item></item>
	</channel></rss>`
	slides, err := parseTrendNews(feed, 2)
	if err != nil || len(slides) != 2 {
		t.Fatalf("got %d slides, %v", len(slides), err)
	}
	if slides[0].URL != "https://example.com/first" || slides[0].Lines[1] != "Example Press" || slides[1].Title != "Next topic" {
		t.Fatalf("unexpected slides %+v", slides)
	}
}
