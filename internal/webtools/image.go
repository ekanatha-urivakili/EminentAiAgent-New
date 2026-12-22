package webtools

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	userAgent    = "EminentAI-Local/1.0"
	robotsAgent  = "eminentai-local" // the name this app answers to in robots.txt
	maxPageBytes = 2 << 20           // the tags are in the head, which some sites fill with scripts
	maxRobots    = 500 << 10         // the size RFC 9309 asks for
)

var (
	// ErrNoPicture is safe to show to the user.
	ErrNoPicture = errors.New("there is no picture to import at that link")
	// ErrTooLarge is safe to show to the user.
	ErrTooLarge = errors.New("the picture at that link is too large")
)

// DisallowedError means that the site asks automated clients to stay away. It is safe to show to the user.
type DisallowedError struct{ Host string }

func (e DisallowedError) Error() string {
	return e.Host + " does not allow apps to read its pages. Save the picture or take a screenshot, then drop or paste it here."
}

// FetchImage downloads the picture at a link, or the preview picture (og:image) of a web page. It follows
// the site's robots.txt. The bytes are untrusted: the caller checks what they are.
func FetchImage(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	return fetchImage(ctx, NewSafeHTTPClient(20*time.Second), rawURL, maxBytes)
}

func fetchImage(ctx context.Context, client *http.Client, rawURL string, maxBytes int64) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, ErrInvalidScheme
	}
	if u.User != nil {
		return nil, errors.New("credentials in URLs are not permitted")
	}
	// A redirect may lead to another site, which has its own rules.
	follow := client.CheckRedirect
	guarded := *client
	guarded.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if follow != nil {
			if err := follow(req, via); err != nil {
				return err
			}
		} else if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if req.URL.Host != via[len(via)-1].URL.Host {
			return allowedByRobots(req.Context(), client, req.URL)
		}
		return nil
	}
	if err := allowedByRobots(ctx, client, u); err != nil {
		return nil, err
	}
	body, mediaType, final, err := get(ctx, &guarded, u, max(maxBytes, maxPageBytes))
	if err != nil {
		return nil, err
	}
	if mediaType == "text/html" || mediaType == "application/xhtml+xml" {
		src := previewImage(string(body))
		img, err := final.Parse(src)
		if src == "" || err != nil || (img.Scheme != "http" && img.Scheme != "https") {
			return nil, ErrNoPicture
		}
		// The page publishes this address for others to show, so the image host is not asked again.
		if body, mediaType, _, err = get(ctx, client, img, maxBytes); err != nil {
			return nil, err
		}
	}
	if !strings.HasPrefix(mediaType, "image/") {
		return nil, ErrNoPicture
	}
	if int64(len(body)) > maxBytes {
		return nil, ErrTooLarge
	}
	return body, nil
}

// get reads up to one byte more than limit, so that the caller can tell a cut from a fit.
func get(ctx context.Context, client *http.Client, u *url.URL, limit int64) (body []byte, mediaType string, final *url.URL, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", nil, fmt.Errorf("build fetch request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", nil, statusError(resp.StatusCode)
	}
	mediaType, _, _ = mime.ParseMediaType(resp.Header.Get("Content-Type"))
	body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	return body, mediaType, resp.Request.URL, err
}

type statusError int

func (e statusError) Error() string { return fmt.Sprintf("the site answered with status %d", int(e)) }

var (
	metaTagRe  = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	metaAttrRe = regexp.MustCompile(`(?is)([a-z:_-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
)

// previewImage returns the address of the picture that a page offers for link previews.
func previewImage(page string) string {
	found := map[string]string{}
	for _, tag := range metaTagRe.FindAllString(page, 500) {
		name, content := "", ""
		for _, m := range metaAttrRe.FindAllStringSubmatch(tag, -1) {
			switch strings.ToLower(m[1]) {
			case "property", "name":
				name = strings.ToLower(m[2] + m[3])
			case "content":
				content = strings.TrimSpace(html.UnescapeString(m[2] + m[3]))
			}
		}
		if _, seen := found[name]; !seen && content != "" {
			found[name] = content
		}
	}
	for _, name := range []string{"og:image:secure_url", "og:image", "og:image:url", "twitter:image"} {
		if found[name] != "" {
			return found[name]
		}
	}
	return ""
}

// allowedByRobots follows RFC 9309: a missing file allows everything, a failing server allows nothing.
func allowedByRobots(ctx context.Context, client *http.Client, u *url.URL) error {
	body, _, _, err := get(ctx, client, &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/robots.txt"}, maxRobots)
	var status statusError
	if errors.As(err, &status) && status >= 400 && status < 500 {
		return nil
	}
	if err != nil {
		return err
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	if !robotsAllow(string(body), path) {
		return DisallowedError{Host: u.Hostname()}
	}
	return nil
}

// robotsAllow applies the group for this app, or else the group for every client. The longest matching
// rule wins, and Allow wins a tie.
func robotsAllow(robots, path string) bool {
	type rule struct {
		pattern string
		allow   bool
	}
	groups := map[string][]rule{}
	var agents []string
	inRules := false
	for _, text := range strings.Split(robots, "\n") {
		text, _, _ = strings.Cut(text, "#")
		key, value, ok := strings.Cut(text, ":")
		if !ok {
			continue
		}
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(value)
		switch key {
		case "user-agent":
			if inRules {
				agents, inRules = nil, false
			}
			agent := strings.ToLower(value)
			agents = append(agents, agent)
			if groups[agent] == nil {
				groups[agent] = []rule{} // a group without rules still counts
			}
		case "allow", "disallow":
			inRules = true
			if value == "" {
				continue // an empty rule matches nothing
			}
			for _, a := range agents {
				groups[a] = append(groups[a], rule{value, key == "allow"})
			}
		}
	}
	rules, ok := groups[robotsAgent]
	if !ok {
		rules = groups["*"]
	}
	longest, allow := -1, true
	for _, r := range rules {
		if n := len(r.pattern); robotsMatch(r.pattern, path) && (n > longest || n == longest && r.allow) {
			longest, allow = n, r.allow
		}
	}
	return allow
}

// robotsMatch matches a path against a rule, where * stands for any text and a final $ for the end.
func robotsMatch(pattern, path string) bool {
	pattern, anchored := strings.CutSuffix(pattern, "$")
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(path, parts[0]) {
		return false
	}
	rest := path[len(parts[0]):]
	for i, part := range parts[1:] {
		if anchored && i == len(parts)-2 {
			return strings.HasSuffix(rest, part)
		}
		at := strings.Index(rest, part)
		if at < 0 {
			return false
		}
		rest = rest[at+len(part):]
	}
	return !anchored || rest == ""
}
