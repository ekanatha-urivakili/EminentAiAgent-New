package policy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// Effect represents the outcome of evaluating a tool call against policy & taint state.
type Effect string

const (
	EffectAllow Effect = "allow"
	EffectAsk   Effect = "ask"
	EffectDeny  Effect = "deny"
)

// Decision explains the policy outcome and whether taint forced escalation.
type Decision struct {
	Effect        Effect `json:"effect"`
	Reason        string `json:"reason"`
	TaintOverride bool   `json:"taint_override,omitempty"`
	ActionDigest  string `json:"action_digest"`
}

// Rule represents a remembered scoped policy rule.
type Rule struct {
	Tool   string
	Effect Effect
}

// CanonicalArgs re-encodes JSON arguments with sorted keys and no insignificant whitespace.
// Numbers keep their literal text: decoding through float64 would give distinct large
// integers the same digest. Invalid JSON is returned trimmed but otherwise untouched.
func CanonicalArgs(args json.RawMessage) []byte {
	trimmed := bytes.TrimSpace(args)
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var normalized any
	if err := dec.Decode(&normalized); err != nil || dec.InputOffset() != int64(len(trimmed)) {
		return trimmed
	}
	b, err := json.Marshal(normalized)
	if err != nil {
		return trimmed
	}
	return b
}

// ComputeActionDigest hashes (tool, canonicalArgs) to bind HITL approvals to the exact action.
func ComputeActionDigest(tool string, args json.RawMessage) string {
	canonical := CanonicalArgs(args)
	h := sha256.New()
	h.Write([]byte(strings.TrimSpace(tool)))
	h.Write([]byte{0})
	h.Write(canonical)
	return hex.EncodeToString(h.Sum(nil))
}

// Evaluate applies least-privilege defaults, remembered rules, and OWASP LLM01/ASI01 taint escalation.
// Precedence: remembered Deny, always-ask tools, taint escalation, remembered Allow/Ask, defaults.
// Once a run is tainted by external web/MCP content, every tool that is not a known read-only
// workspace tool needs fresh human approval, even if a remembered Allow rule exists. That includes
// web.fetch, because a URL can carry workspace data out.
func Evaluate(tool string, args json.RawMessage, tainted bool, remembered []Rule) Decision {
	digest := ComputeActionDigest(tool, args)

	for _, r := range remembered {
		if r.Tool == tool && r.Effect == EffectDeny {
			return Decision{Effect: EffectDeny, Reason: "denied by scoped policy rule", ActionDigest: digest}
		}
	}

	if isAlwaysAskTool(tool) {
		return Decision{
			Effect:       EffectAsk,
			Reason:       "high-impact tool always requires explicit human approval",
			ActionDigest: digest,
		}
	}

	// If run is tainted by untrusted external data, override remembered Allow rules.
	if tainted && !isReadOnlyWorkspaceTool(tool) {
		return Decision{
			Effect:        EffectAsk,
			Reason:        "run is tainted by external content; fresh human approval required for side effect",
			TaintOverride: true,
			ActionDigest:  digest,
		}
	}

	for _, r := range remembered {
		if r.Tool == tool && (r.Effect == EffectAllow || r.Effect == EffectAsk) {
			return Decision{
				Effect:       r.Effect,
				Reason:       "matched scoped policy rule",
				ActionDigest: digest,
			}
		}
	}

	if isReadOnlyWorkspaceTool(tool) {
		return Decision{
			Effect:       EffectAllow,
			Reason:       "read-only workspace tool allowed by default",
			ActionDigest: digest,
		}
	}

	return Decision{
		Effect:       EffectAsk,
		Reason:       "default least-privilege policy requires approval",
		ActionDigest: digest,
	}
}

func isReadOnlyWorkspaceTool(tool string) bool {
	switch tool {
	case "read_file", "list_directory", "list_tree", "search_files", "search_content":
		return true
	default:
		return false
	}
}

func isAlwaysAskTool(tool string) bool {
	switch tool {
	case "delete_path", "shell.run":
		return true
	default:
		return false
	}
}
