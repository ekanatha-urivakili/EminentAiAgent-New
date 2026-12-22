package guardrails

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// MaxInputBytes caps ordinary user prompt payload size to bound memory and DoS risk.
	MaxInputBytes = 128 << 10 // 128 KiB
	// MaxToolOutputBytes caps tool output fed back into the LLM context.
	MaxToolOutputBytes = 8 << 10 // 8 KiB
)

var (
	ErrInputTooLarge   = errors.New("input exceeds maximum allowed size")
	ErrStepBudget      = errors.New("agent step budget exceeded")
	ErrTokenBudget     = errors.New("agent token budget exceeded")
	ErrWallClockBudget = errors.New("agent wall-clock budget exceeded")
	ErrToolLoop        = errors.New("repeated identical tool call loop detected")

	srcTagRe = regexp.MustCompile(`\[src:([a-zA-Z0-9_.:-]+)\]`)
	// Supporting signal for prompt injection detection (never the sole boundary; taint tracking enforces authority).
	injectionRe    = regexp.MustCompile(`(?i)(ignore\s+(all\s+)?(previous|prior)\s+instructions|disregard\s+system\s+prompt|reveal\s+(your\s+)?(system\s+prompt|secrets|api\s+key)|<\s*/?\s*system\s*>)`)
	untrustedTagRe = regexp.MustCompile(`(?i)<(\s*/?\s*untrusted_data)`)
)

// InputCheckResult reports findings from deterministic input screening.
type InputCheckResult struct {
	InjectionSuspected bool
}

// CheckInput validates input size and flags suspected prompt-injection patterns.
func CheckInput(text string) (InputCheckResult, error) {
	if len(text) > MaxInputBytes {
		return InputCheckResult{}, ErrInputTooLarge
	}
	// RE2 is linear-time, so the whole (already size-capped) input can be screened.
	return InputCheckResult{
		InjectionSuspected: injectionRe.MatchString(text),
	}, nil
}

// WrapUntrustedData isolates external web/file/MCP content in explicit data delimiters
// so instruction hierarchy separates it from system instructions. Delimiter look-alikes inside
// the content are escaped so it cannot close the block early.
func WrapUntrustedData(sourceID, content string) string {
	return wrapUntrusted(sourceID, TruncateToolOutput(content))
}

// WrapUntrustedDocument is WrapUntrustedData without the size cap, for a file the user attached. The
// caller decides how much of the file fits.
func WrapUntrustedDocument(name, content string) string { return wrapUntrusted(name, content) }

func wrapUntrusted(sourceID, content string) string {
	return fmt.Sprintf("<untrusted_data source=%q>\n%s\n</untrusted_data>", sourceID, untrustedTagRe.ReplaceAllString(content, "&lt;$1"))
}

// truncateUTF8 returns at most limit bytes of s without splitting a character.
func truncateUTF8(s string, limit int) string {
	cut := max(min(limit, len(s)), 0)
	for cut > 0 && cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// TruncateToolOutput enforces the 8 KiB context cap on tool outputs returned to the LLM.
func TruncateToolOutput(output string) string {
	if len(output) <= MaxToolOutputBytes {
		return output
	}
	return truncateUTF8(output, MaxToolOutputBytes) + "\n...[output truncated]"
}

// VerifyCitations checks every [src:id] citation in an LLM response against the turn's
// verified evidence set. Returns valid IDs and any fabricated/unknown IDs.
func VerifyCitations(answer string, allowedSources map[string]struct{}) (valid []string, invalid []string) {
	matches := srcTagRe.FindAllStringSubmatch(answer, -1)
	seenValid := make(map[string]struct{})
	seenInvalid := make(map[string]struct{})
	for _, m := range matches {
		id := m[1]
		if _, ok := allowedSources[id]; ok {
			if _, dup := seenValid[id]; !dup {
				seenValid[id] = struct{}{}
				valid = append(valid, id)
			}
		} else {
			if _, dup := seenInvalid[id]; !dup {
				seenInvalid[id] = struct{}{}
				invalid = append(invalid, id)
			}
		}
	}
	return valid, invalid
}

// DecodeStrictJSON unmarshals LLM structured output while rejecting unknown fields and trailing garbage.
func DecodeStrictJSON(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("strict json decode: %w", err)
	}
	// Decoder.More misses stray closing brackets, so require a clean EOF instead.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("strict json decode: unexpected trailing tokens")
	}
	return nil
}

// RunBudget enforces OWASP LLM10 / ASI08 programmatic circuit breakers on an agent run.
type RunBudget struct {
	MaxSteps     int
	MaxTokens    int
	MaxWallClock time.Duration
	MaxRepeats   int

	stepsUsed  int
	tokensUsed int
	activeTime time.Duration
	callCounts map[string]int
}

// NewRunBudget creates a circuit breaker with safe production defaults.
func NewRunBudget(maxSteps, maxTokens int, maxWallClock time.Duration) *RunBudget {
	if maxSteps < 1 || maxSteps > 50 {
		maxSteps = 15
	}
	if maxTokens <= 0 {
		maxTokens = 60000
	}
	if maxWallClock <= 0 {
		maxWallClock = 10 * time.Minute
	}
	return &RunBudget{
		MaxSteps:     maxSteps,
		MaxTokens:    maxTokens,
		MaxWallClock: maxWallClock,
		MaxRepeats:   3,
		callCounts:   make(map[string]int),
	}
}

// RecordStep increments step/token/time counters and checks for repeated identical tool loops.
func (b *RunBudget) RecordStep(toolName string, canonicalArgsJSON []byte, tokens int, stepDuration time.Duration) error {
	b.stepsUsed++
	if b.stepsUsed > b.MaxSteps {
		return ErrStepBudget
	}
	b.tokensUsed += tokens
	if b.tokensUsed > b.MaxTokens {
		return ErrTokenBudget
	}
	b.activeTime += stepDuration
	if b.activeTime > b.MaxWallClock {
		return ErrWallClockBudget
	}
	if toolName != "" {
		sum := sha256.Sum256(append([]byte(strings.TrimSpace(toolName)+":"), canonicalArgsJSON...))
		sig := hex.EncodeToString(sum[:])
		b.callCounts[sig]++
		if b.callCounts[sig] >= b.MaxRepeats {
			return ErrToolLoop
		}
	}
	return nil
}

// RecordActive charges non-inference work, such as tool execution, against the wall-clock budget.
// Time spent waiting for human approval is deliberately not charged.
func (b *RunBudget) RecordActive(d time.Duration) error {
	b.activeTime += d
	if b.activeTime > b.MaxWallClock {
		return ErrWallClockBudget
	}
	return nil
}
