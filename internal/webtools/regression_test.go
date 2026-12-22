package webtools

import (
	"context"
	"net"
	"strings"
	"testing"
)

func TestIsBlockedIP_NonPublicRanges(t *testing.T) {
	for _, s := range []string{"100.100.100.200", "198.18.0.1", "255.255.255.255", "0.1.2.3", "64:ff9b::7f00:1", "2002:7f00:1::", "::ffff:127.0.0.1", "fd00::1"} {
		if !IsBlockedIP(net.ParseIP(s)) {
			t.Errorf("%s must be blocked", s)
		}
	}
	if IsBlockedIP(net.ParseIP("2606:4700:4700::1111")) {
		t.Error("public IPv6 must be allowed")
	}
}

func TestFetch_RejectsURLCredentials(t *testing.T) {
	if _, err := Fetch(context.Background(), "http://user:pass@example.com/"); err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("got %v", err)
	}
}

func TestHTMLToText(t *testing.T) {
	got := htmlToText("<head><style>p{}</style></head><h1>Hi &amp; bye</h1><script>evil()</script><p>a <b>b</b></p>")
	if got != "Hi & bye\na b" {
		t.Fatalf("got %q", got)
	}
}
