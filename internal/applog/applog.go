// Package applog keeps the most recent log entries in memory, so that the app can show them.
package applog

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Entry is one log line. Count is how often it was written in a row; Time is the last of those.
type Entry struct {
	Time   time.Time `json:"time"`
	Level  string    `json:"level"`
	Event  string    `json:"event"`
	Detail string    `json:"detail,omitempty"`
	Count  int       `json:"count"`
}

// Log holds the newest entries, up to a fixed number.
type Log struct {
	mu      sync.Mutex
	started time.Time
	ring    []Entry
	next    int
	full    bool
}

// New returns a log that keeps the newest size entries.
func New(size int) *Log { return &Log{started: time.Now(), ring: make([]Entry, size)} }

// Started is when this log began; older entries are not in it.
func (l *Log) Started() time.Time { return l.started }

// Recent returns the entries, newest first.
func (l *Log) Recent() []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.next
	if l.full {
		n = len(l.ring)
	}
	out := make([]Entry, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, l.ring[(l.next-i+len(l.ring))%len(l.ring)])
	}
	return out
}

func (l *Log) add(e Entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	last := &l.ring[(l.next-1+len(l.ring))%len(l.ring)]
	if last.Count > 0 && last.Level == e.Level && last.Event == e.Event && last.Detail == e.Detail {
		last.Time = e.Time
		last.Count++
		return
	}
	e.Count = 1
	l.ring[l.next] = e
	l.next = (l.next + 1) % len(l.ring)
	l.full = l.full || l.next == 0
}

// Handler passes every record on to next and keeps a copy. Put the redacting handler in front of it, so
// that the copy holds no secrets either.
func (l *Log) Handler(next slog.Handler) slog.Handler { return handler{log: l, next: next} }

type handler struct {
	log    *Log
	next   slog.Handler
	prefix string
	detail string
}

func (h handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h handler) Handle(ctx context.Context, rec slog.Record) error {
	var b strings.Builder
	b.WriteString(h.detail)
	rec.Attrs(func(a slog.Attr) bool {
		writeAttr(&b, h.prefix, a)
		return true
	})
	h.log.add(Entry{Time: rec.Time, Level: strings.ToLower(rec.Level.String()), Event: rec.Message, Detail: b.String()})
	return h.next.Handle(ctx, rec)
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	var b strings.Builder
	b.WriteString(h.detail)
	for _, a := range attrs {
		writeAttr(&b, h.prefix, a)
	}
	h.next, h.detail = h.next.WithAttrs(attrs), b.String()
	return h
}

func (h handler) WithGroup(name string) slog.Handler {
	h.next = h.next.WithGroup(name)
	if name != "" {
		h.prefix += name + "."
	}
	return h
}

func writeAttr(b *strings.Builder, prefix string, a slog.Attr) {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		for _, g := range v.Group() {
			writeAttr(b, prefix+a.Key+".", g)
		}
		return
	}
	if a.Key == "" {
		return
	}
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	fmt.Fprintf(b, "%s%s: %s", prefix, a.Key, v)
}
