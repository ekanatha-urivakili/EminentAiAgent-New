package routing

import (
	"regexp"
	"strings"

	"github.com/eminentai/eminentai-local/internal/skills"
)

// Intent identifies the resolved routing category for a user turn.
type Intent string

const (
	IntentGeneral      Intent = "general"
	IntentCode         Intent = "code"
	IntentArchitecture Intent = "architecture"
	IntentVision       Intent = "vision"
	IntentImageConfirm Intent = "image_confirm"
)

// Decision captures the deterministic routing outcome and its provenance.
type Decision struct {
	Intent      Intent `json:"intent"`
	RouteSource string `json:"route_source"` // skill | manual | attachment | rule | default
	StyleHint   string `json:"style_hint,omitempty"`
}

const maxInspectBytes = 4096

var (
	// Pre-compiled RE2 linear-time regexes (guaranteed ReDoS-safe).
	imageReqRe = regexp.MustCompile(`(?i)\b(generate|create|draw|make|design|render)\s+(an?\s+)?(image|infographic|diagram\s+image|poster|illustration|picture|photo|logo)\b`)
	codeRe     = regexp.MustCompile("(?i)(```|\\b(func\\s+\\w+|package\\s+\\w+|import\\s+\\(|def\\s+\\w+|class\\s+\\w+|SELECT\\s+.+\\s+FROM|panic:|stack\\s*trace|NullReferenceException|TypeError|SyntaxError|dockerfile|sqlc|pgx|golang|typescript|python|kubernetes)\\b|\\.(go|ts|tsx|py|sql|yaml|json|sh|rs|cs)\\b)")
	archRe     = regexp.MustCompile(`(?i)\b(hld|lld|high[- ]level\s+design|low[- ]level\s+design|system\s+design|architecture|sequence\s+diagram|mermaid|er\s+diagram|threat\s+model|adr|scalability|latency\s+budget|microservices|monolith)\b`)
)

// Route resolves the intent deterministically in sub-millisecond time without an LLM call.
// Ordinary chat routing NEVER implicitly promotes into side-effecting agent mode.
func Route(text string, manualIntent Intent, hasImageAttachment bool) Decision {
	if s, ok := skills.Match(text); ok { // the user asked for it by name, so it wins
		intent := IntentGeneral
		switch {
		case hasImageAttachment:
			intent = IntentVision
		case s.Code:
			intent = IntentCode
		case s.Design:
			intent = IntentArchitecture
		}
		return Decision{Intent: intent, RouteSource: "skill", StyleHint: s.Guidance}
	}
	if manualIntent != "" {
		return Decision{
			Intent:      manualIntent,
			RouteSource: "manual",
			StyleHint:   hintFor(manualIntent),
		}
	}
	if hasImageAttachment {
		return Decision{
			Intent:      IntentVision,
			RouteSource: "attachment",
			StyleHint:   hintFor(IntentVision),
		}
	}

	sample := text
	if len(sample) > maxInspectBytes {
		sample = sample[:maxInspectBytes]
	}
	sample = strings.TrimSpace(sample)

	if imageReqRe.MatchString(sample) {
		return Decision{
			Intent:      IntentImageConfirm,
			RouteSource: "rule",
		}
	}
	if codeRe.MatchString(sample) {
		return Decision{
			Intent:      IntentCode,
			RouteSource: "rule",
			StyleHint:   hintFor(IntentCode),
		}
	}
	if archRe.MatchString(sample) {
		return Decision{
			Intent:      IntentArchitecture,
			RouteSource: "rule",
			StyleHint:   hintFor(IntentArchitecture),
		}
	}

	return Decision{
		Intent:      IntentGeneral,
		RouteSource: "default",
	}
}

func hintFor(intent Intent) string {
	switch intent {
	case IntentCode:
		return "Focus on idiomatic, compile-ready code with explicit error handling and edge cases."
	case IntentArchitecture:
		return "Structure the response with clear trade-offs, failure modes, and concise Mermaid diagrams where helpful."
	case IntentVision:
		return "You can see the picture, but a chat reply cannot change it. Only if the user asks for a changed picture, answer in one sentence that they can attach the photo and type /generate-image followed by the change. Otherwise answer the question and do not mention this."
	default:
		return ""
	}
}
