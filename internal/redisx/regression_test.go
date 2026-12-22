package redisx

import (
	"context"
	"strconv"
	"testing"
	"time"
)

func TestFallback_IsBounded(t *testing.T) {
	c := New("", "")
	for i := range maxFallbackKeys + 100 {
		c.AllowRate(context.Background(), strconv.Itoa(i), 5, time.Hour)
	}
	if n := len(c.fallback); n > maxFallbackKeys {
		t.Fatalf("limiter map grew to %d", n)
	}
	if c.AllowRate(context.Background(), "new", 5, time.Hour) {
		t.Error("a saturated limiter must fail closed for new keys")
	}
	if !c.AllowRate(context.Background(), "1", 5, time.Hour) {
		t.Error("known keys must keep working")
	}
}
