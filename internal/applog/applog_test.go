package applog

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/eminentai/eminentai-local/internal/redact"
)

func TestLog_KeepsTheNewestEntriesNewestFirst(t *testing.T) {
	l := New(3)
	if got := l.Recent(); len(got) != 0 {
		t.Fatalf("a new log has %d entries", len(got))
	}
	logger := slog.New(l.Handler(slog.NewJSONHandler(io.Discard, nil)))
	for i := range 5 {
		logger.Info(fmt.Sprintf("event_%d", i))
		if i == 1 && len(l.Recent()) != 2 {
			t.Fatalf("want 2 entries, got %v", l.Recent())
		}
	}
	got := l.Recent()
	if len(got) != 3 || got[0].Event != "event_4" || got[2].Event != "event_2" {
		t.Fatalf("got %v", got)
	}
}

func TestLog_CountsRepeatsOnOneLine(t *testing.T) {
	l := New(3)
	logger := slog.New(l.Handler(slog.NewJSONHandler(io.Discard, nil)))
	for range 4 {
		logger.Warn("offline", "error", "refused")
	}
	logger.Warn("offline", "error", "timeout")
	got := l.Recent()
	if len(got) != 2 || got[0].Count != 1 || got[1].Count != 4 {
		t.Fatalf("got %+v", got)
	}
}

func TestLog_KeepsFieldsAndNoSecrets(t *testing.T) {
	l := New(10)
	logger := slog.New(redact.NewLogHandler(l.Handler(slog.NewJSONHandler(io.Discard, nil))))
	logger.With("part", "mail").WithGroup("smtp").Warn("send_failed", "error", errors.New("mailbox someone@example.com is full"), "tries", 3)
	logger.Debug("not_shown")
	got := l.Recent()
	if len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	e := got[0]
	if e.Level != "warn" || e.Event != "send_failed" || !strings.Contains(e.Detail, "part: mail") || !strings.Contains(e.Detail, "smtp.tries: 3") {
		t.Fatalf("got %+v", e)
	}
	if strings.Contains(e.Detail, "someone@example.com") {
		t.Fatalf("an email address reached the log view: %q", e.Detail)
	}
}

func TestLog_ConcurrentUse(t *testing.T) {
	l := New(8)
	logger := slog.New(l.Handler(slog.NewJSONHandler(io.Discard, nil)))
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 50 {
				logger.Info(fmt.Sprintf("event_%d_%d", g, i))
				l.Recent()
			}
		})
	}
	wg.Wait()
	if got := l.Recent(); len(got) != 8 {
		t.Fatalf("got %d entries", len(got))
	}
}
