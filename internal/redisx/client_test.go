package redisx

import (
	"context"
	"testing"
	"time"
)

func TestAllowRate_GracefulFallbackWithoutRedis(t *testing.T) {
	c := New("", "")
	ctx := context.Background()

	if !c.AllowRate(ctx, "user-1", 2, time.Minute) {
		t.Fatal("1st request should be allowed")
	}
	if !c.AllowRate(ctx, "user-1", 2, time.Minute) {
		t.Fatal("2nd request should be allowed")
	}
	if c.AllowRate(ctx, "user-1", 2, time.Minute) {
		t.Fatal("3rd request should be rate limited")
	}
}
