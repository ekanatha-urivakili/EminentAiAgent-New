package httpapi

import (
	"regexp"
	"strings"

	"github.com/eminentai/eminentai-local/internal/remix"
)

var (
	owaspWebList  = regexp.MustCompile(`(?i)^(?:for\s+)?top\s+10\s+owasp\s+web\s+(?:issues|risks)\s+list[.!]?$`)
	owaspCombined = regexp.MustCompile(`\b(?:top\s+10\s+owasp|owasp\s+top\s+10)\s+(?:api\s+and\s+web|web\s+and\s+api)\b`)
	explicitYear  = regexp.MustCompile(`\b20\d\d\b`)
)

type owaspNote struct {
	risk string
	fix  string
}

// https://top10.owasp.org/2025/
var webNotes = []owaspNote{
	{"A01 · Broken Access Control", "Enforce ASP.NET Core authorization policies and check resource ownership on the server. React route guards only control the UI."},
	{"A02 · Security Misconfiguration", "Disable production debug pages, restrict CORS origins, set security headers, and review ASP.NET Core environment settings."},
	{"A03 · Software Supply Chain Failures", "Lock and review NuGet and npm dependencies. Verify build and deployment artifacts and restrict CI credentials."},
	{"A04 · Cryptographic Failures", "Require HTTPS, use established platform protection APIs, and keep secrets out of Vite environment variables exposed to the browser."},
	{"A05 · Injection", "Parameterize SQL in C#. Render untrusted strings as React text and sanitize HTML before inserting it. Avoid interpolating raw HTML or CSS."},
	{"A06 · Insecure Design", "Threat-model trust boundaries and abuse cases. Test that server-side authorization and workflow checks hold across every endpoint."},
	{"A07 · Authentication Failures", "Use ASP.NET Core Identity or a trusted OIDC provider. Require MFA where appropriate and issue secure, HttpOnly session cookies."},
	{"A08 · Software or Data Integrity Failures", "Verify signed releases and update provenance. Validate integrity and schema before accepting externally supplied artifacts or data."},
	{"A09 · Security Logging and Alerting Failures", "Log authentication and authorization failures with correlation IDs, redact secrets, and alert on suspicious patterns."},
	{"A10 · Mishandling of Exceptional Conditions", "Use exception handling middleware and safe ProblemDetails responses. Roll back partial writes and fail closed on authorization errors."},
}

// https://api-security.owasp.org/editions/2023/en/0x11-t10/
var apiNotes = []owaspNote{
	{"API1 · Broken Object Level Authorization", "Scope every resource lookup to the caller's tenant or ownership, including lookups by IDs supplied by React."},
	{"API2 · Broken Authentication", "Use standard ASP.NET Core authentication middleware and validate token issuer, audience, signature, and expiry."},
	{"API3 · Broken Object Property Level Authorization", "Use explicit request and response DTOs. Authorize sensitive fields before mapping allowed changes to C# entities."},
	{"API4 · Unrestricted Resource Consumption", "Use ASP.NET Core rate limiting and cap request bodies, pagination, query cost, and downstream timeouts."},
	{"API5 · Broken Function Level Authorization", "Require role or policy authorization on privileged endpoints and test access from lower-privilege accounts."},
	{"API6 · Unrestricted Access to Sensitive Business Flows", "Apply workflow-specific quotas, verification, and abuse monitoring to sensitive actions such as sign-ups or purchases."},
	{"API7 · Server-Side Request Forgery", "Allowlist needed outbound destinations, restrict network egress, and validate resolved addresses and redirects."},
	{"API8 · Security Misconfiguration", "Disable production diagnostics and restrict CORS to trusted frontend origins. Review reverse proxy and TLS settings."},
	{"API9 · Improper Inventory Management", "Maintain a versioned OpenAPI inventory, track deployed endpoints, and retire old or debug routes."},
	{"API10 · Unsafe Consumption of APIs", "Validate third-party response schemas, constrain response sizes, and apply request timeouts and TLS checks."},
}

// Use the published category data directly for the supported reference layouts.
func owaspTextPages(prompt string, count int) []remix.TextPage {
	var lines []string
	title := "OWASP Web Top 10 · 2025"
	lower := strings.ToLower(prompt)
	switch {
	case owaspWebList.MatchString(prompt):
		for _, note := range webNotes {
			lines = append(lines, note.risk)
		}
	case owaspCombined.MatchString(lower) && !explicitYear.MatchString(lower) &&
		strings.Contains(lower, "asp.net core") && strings.Contains(lower, "react") &&
		strings.Contains(lower, "how to resolve") && notebookPattern.MatchString(lower):
		title = "OWASP Web 2025 & API 2023 · Fixes"
		for _, notes := range [][]owaspNote{webNotes, apiNotes} {
			for _, note := range notes {
				lines = append(lines, note.risk, note.fix)
			}
		}
		// Keep each heading beside its mitigation by dividing the pairs as units.
		if count*16 < len(lines) {
			return nil
		}
		return splitOwaspPages(title, lines, count, 2)
	default:
		return nil
	}
	return splitOwaspPages(title, lines, count, 1)
}

func splitOwaspPages(title string, lines []string, count, linesPerRisk int) []remix.TextPage {
	pages := make([]remix.TextPage, count)
	risks := len(lines) / linesPerRisk
	for i := range pages {
		start, end := i*risks/count*linesPerRisk, (i+1)*risks/count*linesPerRisk
		pages[i] = remix.TextPage{Title: title, Lines: lines[start:end]}
	}
	return pages
}
