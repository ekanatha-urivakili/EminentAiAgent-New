package redact

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestText_PKCS8KeysPhonesAndFalsePositives(t *testing.T) {
	for _, secret := range []string{
		"-----BEGIN PRIVATE KEY-----\nMIIabc\n-----END PRIVATE KEY-----",
		"4111 1111 1111 1111", "+44 7700 900123", "07700 900123", "(415) 555-2671",
	} {
		if out, hits := Text("x " + secret + " y"); len(hits) == 0 || strings.Contains(out, secret) {
			t.Errorf("not redacted: %q -> %q", secret, out)
		}
	}
	for _, ok := range []string{"1766261299123", "took 1500000000 ns", "127.0.0.1:11434", "2026-12-20"} {
		if out, hits := Text(ok); len(hits) != 0 {
			t.Errorf("false positive on %q: %q %v", ok, out, hits)
		}
	}
}

func TestLogHandler_RedactsStringsErrorsAndGroups(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(NewLogHandler(slog.NewJSONHandler(&buf, nil))).With("who", "a@example.com")
	l.Error("failed for b@example.com", "error", errors.New("dial postgres://u:hunter2@db/x"),
		slog.Group("g", "mail", "c@example.com"), "n", 7)
	if out := buf.String(); strings.Contains(out, "example.com") || strings.Contains(out, "hunter2") || !strings.Contains(out, `"n":7`) {
		t.Fatalf("bad log line: %s", out)
	}
}
