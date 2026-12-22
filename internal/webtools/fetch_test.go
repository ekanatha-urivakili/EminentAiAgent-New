package webtools

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestIsBlockedIP(t *testing.T) {
	blocked := []string{"127.0.0.1", "::1", "10.0.0.1", "172.16.5.4", "192.168.1.10", "169.254.169.254", "0.0.0.0"}
	for _, s := range blocked {
		if !IsBlockedIP(net.ParseIP(s)) {
			t.Fatalf("expected %s to be blocked by SSRF guard", s)
		}
	}
	if IsBlockedIP(net.ParseIP("93.184.216.34")) {
		t.Fatal("public IP 93.184.216.34 should be allowed")
	}
}

func TestFetch_BlocksLoopbackAndInvalidScheme(t *testing.T) {
	if _, err := Fetch(context.Background(), "file:///etc/passwd"); !errors.Is(err, ErrInvalidScheme) {
		t.Fatalf("expected ErrInvalidScheme for file://, got %v", err)
	}
	if _, err := Fetch(context.Background(), "http://127.0.0.1:11434/api/tags"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("expected ErrBlockedAddress for loopback, got %v", err)
	}
}
