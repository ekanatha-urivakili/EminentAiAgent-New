package httpapi

import (
	"context"
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/eminentai/eminentai-local/internal/guardrails"
	"github.com/eminentai/eminentai-local/internal/llm"
	"github.com/eminentai/eminentai-local/internal/remix"
	"github.com/eminentai/eminentai-local/internal/webtools"
)

//go:embed carousel.html
var carouselHTML []byte

var carouselCSP = strings.Replace(contentSecurityPolicy, inlineScriptHash(indexHTML), inlineScriptHash(carouselHTML), 1)

func (s *Server) handleCarouselUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Security-Policy", carouselCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(carouselHTML)
}

type carouselSlide struct {
	Title string   `json:"title"`
	Lines []string `json:"lines"`
	URL   string   `json:"url,omitempty"`
}

func (s *Server) handleCarousel(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.requireOwner(w, r)
	if !ok || !s.allowRate(w, r, "carousel:"+owner, 8) {
		return
	}
	var request struct {
		Source string `json:"source"`
		Brief  string `json:"brief"`
		Model  string `json:"model"`
		Count  int    `json:"count"`
	}
	if !decodeBody(w, r, 16<<10, &request) {
		return
	}
	if request.Count < 2 || request.Count > remix.MaxPictures {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "choose 2 to 6 slides"})
		return
	}

	var slides []carouselSlide
	var label string
	var err error
	switch request.Source {
	case "news", "x":
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		if request.Source == "news" {
			label = "Google Trends · " + s.cfg.CarouselNewsRegion
			slides, err = publicNews(ctx, s.cfg.CarouselNewsRegion, request.Count)
		} else {
			label = "X trends"
			slides, err = xTrends(ctx, s.cfg.CarouselXToken, s.cfg.CarouselXLocation, request.Count)
		}
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
	case "brief":
		request.Brief = strings.TrimSpace(request.Brief)
		if _, err := guardrails.CheckInput(request.Brief); err != nil || request.Brief == "" || len(request.Brief) > maxImagePromptBytes {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "enter a brief or source notes of up to 4 KiB"})
			return
		}
		planner, ok := s.ollama.(remix.Model)
		if !ok {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "a chat model is required for drafting from a brief"})
			return
		}
		model := request.Model
		if model == "" {
			model = s.cfg.DefaultModel
		}
		ctx, cancel := context.WithTimeout(r.Context(), remixPlanTimeout)
		defer cancel()
		const layout = "Write an Instagram carousel with one idea per slide. Use a concise hook on the first slide. Use at most 3 short lines per slide. Use any supplied source notes as evidence. Finish with a useful takeaway."
		pages, err := remix.MakeTextPages(ctx, planner, s.ctrl, model, layout+"\n\n"+request.Brief, request.Count)
		if err != nil {
			message := "The chat model could not finish this draft. Try a shorter brief or use the slide editor."
			var apiErr *llm.Error
			if errors.As(err, &apiErr) {
				message = apiErr.UserMessage()
				s.logger.Warn("model_api_failed", "error", apiErr)
			}
			s.logger.Warn("carousel_draft_failed")
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": message})
			return
		}
		label = "Draft"
		for _, p := range pages {
			slides = append(slides, carouselSlide{Title: p.Title, Lines: p.Lines})
		}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown carousel source"})
		return
	}
	if len(slides) < 2 {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "the source returned fewer than two usable items"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"slides": slides, "label": label})
}

type trendsRSS struct {
	Items []struct {
		Topic string `xml:"title"`
		News  []struct {
			Title     string `xml:"news_item_title"`
			URL       string `xml:"news_item_url"`
			Publisher string `xml:"news_item_source"`
		} `xml:"news_item"`
	} `xml:"channel>item"`
}

func publicNews(ctx context.Context, region string, count int) ([]carouselSlide, error) {
	feed, err := webtools.Fetch(ctx, "https://trends.google.com/trending/rss?geo="+url.QueryEscape(region))
	if err != nil {
		return nil, errors.New("Google Trends is unavailable")
	}
	return parseTrendNews(feed, count)
}

func parseTrendNews(feed string, count int) ([]carouselSlide, error) {
	var data trendsRSS
	if err := xml.Unmarshal([]byte(feed), &data); err != nil {
		return nil, errors.New("Google Trends returned an unreadable feed")
	}
	slides := make([]carouselSlide, 0, count)
	seen := make(map[string]bool)
	for _, item := range data.Items {
		topic := strings.TrimSpace(item.Topic)
		if topic == "" || seen[strings.ToLower(topic)] {
			continue
		}
		for _, article := range item.News {
			parsed, err := url.Parse(article.URL)
			headline := strings.TrimSpace(article.Title)
			if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || headline == "" {
				continue
			}
			slides = append(slides, carouselSlide{Title: topic, Lines: []string{headline, article.Publisher}, URL: parsed.String()})
			seen[strings.ToLower(topic)] = true
			break
		}
		if len(slides) == count {
			break
		}
	}
	return slides, nil
}

func xTrends(ctx context.Context, token, location string, count int) ([]carouselSlide, error) {
	woeid, err := strconv.ParseInt(strings.TrimSpace(location), 10, 32)
	if strings.TrimSpace(token) == "" || err != nil || woeid <= 0 {
		return nil, errors.New("configure CAROUSEL_X_BEARER_TOKEN and CAROUSEL_X_WOEID to fetch X trends")
	}
	endpoint := fmt.Sprintf("https://api.x.com/2/trends/by/woeid/%d?max_trends=%d", woeid, count)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("could not build the X Trends request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := webtools.NewSafeHTTPClient(10 * time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("X Trends is unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("X Trends returned HTTP %d. Check your API access and quota", resp.StatusCode)
	}
	var data struct {
		Trends []struct {
			Name string `json:"trend_name"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&data); err != nil {
		return nil, errors.New("X Trends returned an unreadable response")
	}
	slides := make([]carouselSlide, 0, count)
	for _, trend := range data.Trends {
		name := strings.TrimSpace(trend.Name)
		if name != "" {
			slides = append(slides, carouselSlide{Title: name, Lines: []string{"Trending on X"}, URL: "https://x.com/search?q=" + url.QueryEscape(name)})
		}
		if len(slides) == count {
			break
		}
	}
	return slides, nil
}
