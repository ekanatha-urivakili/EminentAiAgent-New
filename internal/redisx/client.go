package redisx

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Client wraps a transient Redis connection with automatic graceful degradation
// to a bounded in-process rate limiter whenever Redis is unavailable.
type Client struct {
	rdb *redis.Client

	mu       sync.Mutex
	fallback map[string]*bucket
}

const maxFallbackKeys = 4096

type bucket struct {
	count     int
	expiresAt time.Time
}

// New creates a transient Redis client. addr is host:port, or a redis:// URL that carries its own
// credentials. If addr is empty, it runs cleanly in fallback mode.
func New(addr, password string) *Client {
	c := &Client{
		fallback: make(map[string]*bucket),
	}
	if addr == "" {
		return c
	}
	opts := &redis.Options{Addr: addr, Password: password}
	if strings.Contains(addr, "://") {
		parsed, err := redis.ParseURL(addr)
		if err != nil {
			slog.Error("redis_url_invalid", "detail", "rate limits are kept in memory") // the error can quote the password
			return c
		}
		opts = parsed
	}
	opts.DialTimeout, opts.ReadTimeout, opts.WriteTimeout = time.Second, 500*time.Millisecond, 500*time.Millisecond
	opts.PoolSize = 8
	c.rdb = redis.NewClient(opts)
	return c
}

// Close closes the underlying Redis pool.
func (c *Client) Close() error {
	if c != nil && c.rdb != nil {
		return c.rdb.Close()
	}
	return nil
}

// Health returns nil if Redis responds to PING, or an error (callers treat Redis failure as degraded, not fatal).
func (c *Client) Health(ctx context.Context) error {
	if c == nil || c.rdb == nil {
		return fmt.Errorf("redis unconfigured")
	}
	return c.rdb.Ping(ctx).Err()
}

// AllowRate enforces a fixed-window rate limit using Redis when healthy,
// falling back transparently to a bounded in-process limiter when Redis is unavailable.
func (c *Client) AllowRate(ctx context.Context, key string, limit int, window time.Duration) bool {
	if c == nil {
		return true
	}
	if c.rdb != nil {
		rctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		// SETNX carries the TTL, so the counter can never be left behind without an expiry.
		var n *redis.IntCmd
		_, err := c.rdb.TxPipelined(rctx, func(p redis.Pipeliner) error {
			p.SetNX(rctx, "rl:"+key, 0, window)
			n = p.Incr(rctx, "rl:"+key)
			return nil
		})
		if err == nil {
			return n.Val() <= int64(limit)
		}
	}
	return c.allowFallback(key, limit, window)
}

func (c *Client) allowFallback(key string, limit int, window time.Duration) bool {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()

	// Bound map size to prevent memory growth under high-cardinality fallback keys.
	if len(c.fallback) >= maxFallbackKeys {
		for k, b := range c.fallback {
			if now.After(b.expiresAt) {
				delete(c.fallback, k)
			}
		}
		if _, known := c.fallback[key]; !known && len(c.fallback) >= maxFallbackKeys {
			return false // saturated with live keys: fail closed rather than grow
		}
	}

	b, ok := c.fallback[key]
	if !ok || now.After(b.expiresAt) {
		c.fallback[key] = &bucket{count: 1, expiresAt: now.Add(window)}
		return true
	}
	b.count++
	return b.count <= limit
}
