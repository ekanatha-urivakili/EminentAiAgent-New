package redact

import (
	"context"
	"log/slog"
	"regexp"
)

type rule struct {
	name        string
	pattern     *regexp.Regexp
	replacement string
	accept      func(match string) bool // optional extra check on each match
}

// 12 deterministic RE2 linear-time PII and secret redaction rules.
// Applied to all structured logs and outbound external web/MCP payloads.
var rules = []rule{
	{
		name:        "private_key_block",
		pattern:     regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
		replacement: "[REDACTED:PRIVATE_KEY]",
	},
	{
		name:        "aws_access_key",
		pattern:     regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`),
		replacement: "[REDACTED:AWS_KEY]",
	},
	{
		name:        "github_token",
		pattern:     regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr|github_pat)_[A-Za-z0-9_]{20,}\b`),
		replacement: "[REDACTED:GITHUB_TOKEN]",
	},
	{
		name:        "openai_anthropic_key",
		pattern:     regexp.MustCompile(`\b(sk-[A-Za-z0-9_-]{20,})\b`),
		replacement: "[REDACTED:API_KEY]",
	},
	{
		name:        "jwt_token",
		pattern:     regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
		replacement: "[REDACTED:JWT]",
	},
	{
		name:        "bearer_token",
		pattern:     regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{16,}\b`),
		replacement: "Bearer [REDACTED:TOKEN]",
	},
	{
		name:        "db_connection_string",
		pattern:     regexp.MustCompile(`(?i)\b(postgres|postgresql|redis|rediss|mysql|mongodb)://[^\s"']+`),
		replacement: "[REDACTED:CONN_URI]",
	},
	{
		name:        "email",
		pattern:     regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`),
		replacement: "[REDACTED:EMAIL]",
	},
	{
		name:        "uk_nino",
		pattern:     regexp.MustCompile(`(?i)\b[A-CEGHJ-PR-TW-Z]{2}\s?\d{2}\s?\d{2}\s?\d{2}\s?[A-D]\b`),
		replacement: "[REDACTED:UK_NINO]",
	},
	{
		name:        "us_ssn",
		pattern:     regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`),
		replacement: "[REDACTED:SSN]",
	},
	{
		name:        "payment_card",
		pattern:     regexp.MustCompile(`\b(?:\d[ -]?){12,18}\d\b`),
		replacement: "[REDACTED:CARD]",
		accept:      luhnValid,
	},
	{
		name:        "phone_number",
		pattern:     regexp.MustCompile(`(?:\+\d{1,3}[-.\s]?(?:\(0\))?|\b0)\(?\d{2,4}\)?(?:[-.\s]?\d{2,4}){2,3}\b|\(?\b\d{3}\)?[-.\s]\d{3}[-.\s]\d{4}\b`),
		replacement: "[REDACTED:PHONE]",
	},
}

// Text scrubs sensitive PII and secrets from input and returns the redacted string and matched rule names.
func Text(input string) (string, []string) {
	out := input
	var matched []string
	for _, r := range rules {
		hit := false
		out = r.pattern.ReplaceAllStringFunc(out, func(m string) string {
			if r.accept != nil && !r.accept(m) {
				return m
			}
			hit = true
			return r.replacement
		})
		if hit {
			matched = append(matched, r.name)
		}
	}
	return out, matched
}

// luhnValid keeps timestamps, IDs and other long digit runs from being mistaken for card numbers.
func luhnValid(s string) bool {
	sum, double := 0, false
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] < '0' || s[i] > '9' {
			continue
		}
		d := int(s[i] - '0')
		if double {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

// NewLogHandler wraps a slog.Handler so messages and string or error attributes are redacted.
func NewLogHandler(next slog.Handler) slog.Handler { return logHandler{next} }

type logHandler struct{ next slog.Handler }

func (h logHandler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

func (h logHandler) Handle(ctx context.Context, rec slog.Record) error {
	msg, _ := Text(rec.Message)
	clean := slog.NewRecord(rec.Time, rec.Level, msg, rec.PC)
	rec.Attrs(func(a slog.Attr) bool {
		clean.AddAttrs(redactAttr(a))
		return true
	})
	return h.next.Handle(ctx, clean)
}

func (h logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clean := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		clean[i] = redactAttr(a)
	}
	return logHandler{h.next.WithAttrs(clean)}
}

func (h logHandler) WithGroup(name string) slog.Handler { return logHandler{h.next.WithGroup(name)} }

func redactAttr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		s, _ := Text(v.String())
		return slog.String(a.Key, s)
	case slog.KindGroup:
		group := v.Group()
		clean := make([]slog.Attr, len(group))
		for i, g := range group {
			clean[i] = redactAttr(g)
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(clean...)}
	case slog.KindAny:
		if err, ok := v.Any().(error); ok {
			s, _ := Text(err.Error())
			return slog.String(a.Key, s)
		}
	}
	return slog.Attr{Key: a.Key, Value: v}
}
