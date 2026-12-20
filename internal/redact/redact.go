package redact

import "regexp"

type rule struct {
	name        string
	pattern     *regexp.Regexp
	replacement string
}

// 12 deterministic RE2 linear-time PII and secret redaction rules.
// Applied to all structured logs and outbound external web/MCP payloads.
var rules = []rule{
	{
		name:        "private_key_block",
		pattern:     regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]+PRIVATE KEY-----.*?-----END [A-Z0-9 ]+PRIVATE KEY-----`),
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
		pattern:     regexp.MustCompile(`\b(?:\d[ -]*?){13,19}\b`),
		replacement: "[REDACTED:CARD]",
	},
	{
		name:        "phone_number",
		pattern:     regexp.MustCompile(`\b(?:\+\d{1,3}[-.\s]?)?(?:\(?\d{3,4}\)?[-.\s]?)\d{3,4}[-.\s]?\d{3,4}\b`),
		replacement: "[REDACTED:PHONE]",
	},
}

// Text scrubs sensitive PII and secrets from input and returns the redacted string and matched rule names.
func Text(input string) (string, []string) {
	out := input
	var matched []string
	for _, r := range rules {
		if r.pattern.MatchString(out) {
			matched = append(matched, r.name)
			out = r.pattern.ReplaceAllString(out, r.replacement)
		}
	}
	return out, matched
}
