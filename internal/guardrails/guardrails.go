package guardrails

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	// MaxInputBytes caps ordinary user prompt payload size to bound memory and DoS risk.
	MaxInputBytes = 128 << 10 // 128 KiB
	// MaxToolOutputBytes caps tool output fed back into the LLM context (full output stays in Postgres).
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
	injectionRe = regexp.MustCompile(`(?i)(ignore\s+(all\s+)?(previous|prior)\s+instructions|disregard\s+system\s+prompt|reveal\s+(your\s+)?(system\s+prompt|secrets|api\s+key)|<\s*/?\s*system\s*>)`)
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
	sample := text
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	return InputCheckResult{
		InjectionSuspected: injectionRe.MatchString(sample),
	}, nil
}

// WrapUntrustedData isolates external web/file/MCP content in explicit data delimiters
// so instruction hierarchy separates it from system instructions.
func WrapUntrustedData(sourceID, content string) string {
	truncated := TruncateToolOutput(content)
	return fmt.Sprintf("<untrusted_data source=%q>\n%s\n</untrusted_data>", sourceID, truncated)
}

// TruncateToolOutput enforces the 8 KiB context cap on tool outputs returned to the LLM.
func TruncateToolOutput(output string) string {
	if len(output) <= MaxToolOutputBytes {
		return output
	}
	return output[:MaxToolOutputBytes] + "\n...[truncated; full output stored in PostgreSQL]"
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
	if dec.More() {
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

	stepsUsed   int
	tokensUsed  int
	activeTime  time.Duration
	callCounts  map[string]int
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
