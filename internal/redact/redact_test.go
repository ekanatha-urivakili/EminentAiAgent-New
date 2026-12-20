package redact

import (
	"strings"
	"testing"
)

func TestText_RedactsAllSensitivePatterns(t *testing.T) {
	input := "email jane@example.com, aws AKIA1234567890ABCDEF, gh ghp_1234567890abcdefghij123456, ssn 123-45-6789, db postgres://user:pass@localhost:5432/db"
	redacted, matched := Text(input)

	for _, leaked := range []string{"jane@example.com", "AKIA1234567890ABCDEF", "ghp_1234567890", "123-45-6789", "user:pass"} {
		if strings.Contains(redacted, leaked) {
			t.Fatalf("sensitive token leaked after redaction: %q in %q", leaked, redacted)
		}
	}
	if len(matched) < 5 {
		t.Fatalf("expected at least 5 matched rules, got %v", matched)
	}
}
