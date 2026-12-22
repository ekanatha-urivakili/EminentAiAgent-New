package webtools

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var (
	ErrBlockedAddress = errors.New("ssrf protection: target IP address is private, loopback, or link-local")
	ErrInvalidScheme  = errors.New("only http and https schemes are permitted")
)

const maxFetchBytes = 512 << 10 // 512 KiB max web fetch body

// blockedPrefixes are non-public ranges that netip's classification helpers do not cover.
// The IPv6 translation prefixes are included because they can embed a private IPv4 address.
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // CGNAT, also used by Tailscale
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"), // reserved and broadcast
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"), // Teredo
	netip.MustParsePrefix("2002::/16"), // 6to4
	netip.MustParsePrefix("fec0::/10"),
}

// IsBlockedIP returns true if the IP is loopback, private (RFC1918/ULA), link-local (metadata),
// multicast, unspecified, or otherwise not a public unicast address.
func IsBlockedIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified()
}

// NewSafeHTTPClient returns an HTTP client whose Dialer.Control validates the resolved IP
// before establishing any TCP socket, preventing DNS rebinding and redirect-based SSRF.
func NewSafeHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return ErrBlockedAddress
			}
			ip := net.ParseIP(host)
			if ip == nil || IsBlockedIP(ip) {
				return ErrBlockedAddress
			}
			return nil
		},
	}

	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:       nil,
			DialContext: dialer.DialContext,
			// Clients are per-call; keep-alives would leak idle connections.
			DisableKeepAlives: true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return ErrInvalidScheme
			}
			return nil
		},
	}
}

// Fetch performs an SSRF-protected GET request for a text resource and returns up to
// maxFetchBytes of it, with HTML reduced to readable text.
func Fetch(ctx context.Context, rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", ErrInvalidScheme
	}
	if u.User != nil {
		return "", errors.New("credentials in URLs are not permitted")
	}
	client := NewSafeHTTPClient(10 * time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", fmt.Errorf("build fetch request: %w", err)
	}
	req.Header.Set("User-Agent", "EminentAI-Local/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("fetch returned status %d", resp.StatusCode)
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !isTextual(mediaType) {
		return "", fmt.Errorf("unsupported content type %q", mediaType)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBytes))
	if err != nil {
		return "", err
	}
	text := strings.ToValidUTF8(string(body), "")
	if mediaType == "text/html" || mediaType == "application/xhtml+xml" {
		text = htmlToText(text)
	}
	return text, nil
}

func isTextual(mediaType string) bool {
	return mediaType == "" || strings.HasPrefix(mediaType, "text/") ||
		strings.HasSuffix(mediaType, "json") || strings.HasSuffix(mediaType, "xml") ||
		mediaType == "application/javascript" || mediaType == "application/yaml"
}

var (
	htmlDropRe  = regexp.MustCompile(`(?is)<script\b.*?</script\s*>|<style\b.*?</style\s*>|<svg\b.*?</svg\s*>|<!--.*?-->`)
	htmlBlockRe = regexp.MustCompile(`(?i)</?(p|div|br|li|ul|ol|tr|h[1-6]|section|article|pre|table)\b[^>]*>`)
	htmlTagRe   = regexp.MustCompile(`<[^>]*>`)
	spaceRe     = regexp.MustCompile(`[ \t\r\f\v]+`)
	blankRe     = regexp.MustCompile(`\s*\n\s*`)
)

// htmlToText keeps page text within a small model's context. It is a readability aid, not a
// sanitizer: callers must still treat the result as untrusted.
func htmlToText(page string) string {
	page = htmlDropRe.ReplaceAllString(page, " ")
	page = htmlBlockRe.ReplaceAllString(page, "\n")
	page = htmlTagRe.ReplaceAllString(page, "")
	page = spaceRe.ReplaceAllString(html.UnescapeString(page), " ")
	return strings.TrimSpace(blankRe.ReplaceAllString(page, "\n"))
}
