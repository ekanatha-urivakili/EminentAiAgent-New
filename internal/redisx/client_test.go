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

func TestNew_AcceptsURL(t *testing.T) {
	c := New("redis://user:pass@cache.internal:6380/2", "")
	defer func() { _ = c.Close() }()
	if o := c.rdb.Options(); o.Addr != "cache.internal:6380" || o.Username != "user" || o.Password != "pass" || o.DB != 2 {
		t.Errorf("got %s, db %d", o.Addr, o.DB)
	}
	if New("redis://%zz", "").rdb != nil {
		t.Error("a broken URL must fall back to memory")
	}
}
