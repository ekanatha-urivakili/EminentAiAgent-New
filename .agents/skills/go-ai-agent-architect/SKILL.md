---
name: go-ai-agent-architect
description: >-
  Principal Go AI Agent engineering standards, open-source framework patterns
  (CloudWeGo Eino, Official MCP Go SDK, Google ADK-Go), security controls
  (OWASP LLM & Agentic Top 10), compliance (NIST AI RMF, EU AI Act, GDPR),
  and zero-hallucination guardrails. Use this skill whenever designing,
  implementing, reviewing, or testing Go-based AI agents, LLM gateways,
  tool runners, MCP connectors, or prompt/evaluation pipelines.
---

# Go AI Agent Principal Engineering & Guardrails Skill

This skill defines the mandatory architecture, coding standards, guardrails, security controls, compliance requirements, and anti-hallucination rules for building production AI agents in **Go (1.24+)**.

---

## 1. Open-Source Go AI Agent Repositories & Selection Standard

Always build on proven, idiomatic open-source Go foundations rather than reinventing graph orchestration or protocol serialization from scratch:

| Role | Recommended Open-Source GitHub Repo | Go Module / Package | When to Use |
|---|---|---|---|
| **Primary Agent Framework** | **[CloudWeGo Eino](https://github.com/cloudwego/eino)** (+ [eino-ext](https://github.com/cloudwego/eino-ext), [eino-examples](https://github.com/cloudwego/eino-examples)) | `github.com/cloudwego/eino` | Default for Go agent orchestration: compile-time typed `compose.Graph` / Chain / Workflow, native zero-copy `schema.StreamReader`, built-in HITL `Interrupt` + `CheckPointStore`, and `callbacks.Handler` aspect middleware for guardrails & telemetry. |
| **Standard Tool Protocol (MCP)** | **[Official MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk)** | `github.com/modelcontextprotocol/go-sdk/mcp` | Mandatory for all MCP clients and servers (Stdio and Streamable HTTP transports, JSON-RPC, OAuth/auth primitives). |
| **Alternative: Multi-Agent / A2A / GCP** | **[Google ADK for Go](https://github.com/google/adk-go)** | `google.golang.org/adk` | Choose when building federated Agent-to-Agent (A2A) systems, Vertex AI / Gemini-first workloads, or Google Cloud Run deployments. |
| **Alternative: Flows & Local Dev UI** | **[Firebase Genkit (Go)](https://github.com/firebase/genkit)** | `github.com/firebase/genkit/go` | Choose for rapid prototyping that benefits from an out-of-the-box local trace/prompt Dev UI. |
| **Avoid for New Production Agents** | `tmc/langchaingo` | — | Non-idiomatic Python-ported abstractions; avoid unless maintaining legacy code. |

### Fast-Path vs. Agent-Path Rule
- **Interactive Chat Fast Path:** Bypass graph orchestration overhead; stream directly over a persistent `http.Transport` to the local/remote inference engine (e.g., native Ollama) with zero-copy SSE flushing.
- **Agent / Plan / Tool Path:** Orchestrate with **CloudWeGo Eino** (`compose.Graph`), wrapping your wire-exact LLM client behind Eino's `model.ToolCallingChatModel` interface so you retain full control over `num_ctx` stability, KV-cache prefix reuse, `think` flags, and GPU admission scheduling.

---

## 2. Go Production Engineering Standards

1. **Toolchain & Memory Discipline:**
   - Target **Go 1.24+**; pin exact Go toolchain and module checksums (`go.sum`).
   - Set `GOMEMLIMIT` in containerized services (75–80% of container `mem_limit`) to prevent OOM kills while keeping GC pauses sub-millisecond.
2. **Context, Cancellation & Streaming:**
   - Every LLM call, DB query, Redis op, and tool execution MUST accept `context.Context` as its first parameter and honor cancellation immediately.
   - Use `http.NewResponseController(w).Flush()` for SSE; never buffer full LLM responses before emitting tokens.
   - Bound every stream, ring buffer, HTTP body (`io.LimitReader`), and goroutine pool. Never spawn unbounded goroutines.
3. **Data & Persistence:**
   - Use **`pgx/v5` + `sqlc`** for compile-time type-safe PostgreSQL queries and `golang-migrate` for versioned DDL.
   - Never hold a SQL transaction open across LLM inference or external HTTP/MCP I/O.
   - Use PostgreSQL (`FOR UPDATE SKIP LOCKED` + fencing versions) for durable work queues and agent checkpoints; treat Redis strictly as a transient cache/rate-limiter/wake-hint layer that degrades gracefully.
4. **Regex & Parsing Safety:**
   - Use Go's standard `regexp` (RE2 linear-time engine) exclusively—immune to ReDoS catastrophic backtracking. Pre-compile all patterns with `regexp.MustCompile` at init/package level and cap inspected input length (e.g., 4 KiB).
5. **Error Handling & Observability:**
   - Wrap errors with `%w` and domain-typed sentinel errors; never swallow errors or panic in request/agent handlers.
   - Emit structured logs (`log/slog`) with mandatory PII/secret redaction; never log raw user prompts, attachments, CVs, or credentials.

---

## 3. Defense-in-Depth Guardrails Pipeline

**Golden Rule:** Never rely on system prompts ("please be safe", "do not hallucinate") as a security or correctness boundary. Enforce every guardrail programmatically in Go via Eino `callbacks.Handler` and explicit graph nodes:

```text
User Input
  └─► [1. InputGuard]      Size caps, rate limits, RE2 PII/secret scrub, injection heuristics
  └─► [2. ContextBuilder]  Byte-stable system prompt, sorted tool schemas, delimited untrusted data
  └─► [3. Admission + LLM] Bounded GPU/API lane, deterministic temperature/seed, explicit think flag
  └─► [4. OutputGuard]     Strict JSON Schema validation, citation verifier, abstention check
  └─► [5. Policy/Taint]    Least-privilege tool policy, taint escalation, HITL Interrupt + PG Checkpoint
  └─► [6. Sandbox/MCP]     network_mode: none runner / Official MCP Go SDK, 8 KiB output cap
```

### Required Circuit Breakers (Hardcoded in Go)
- **Step budget:** Max steps per agent run (default `15`, hard ceiling `50`).
- **Token budget:** Hard cumulative input+output token ceiling per run (e.g., `60,000`).
- **Wall-clock budget:** Hard execution timeout (e.g., `10m`, pausing clock during human approval waits).
- **Loop detector:** Hash `(tool_name, canonical_args_json)`; halt run after `3` identical consecutive or repeated tool calls.
- **Tool output cap:** Persist full tool output in PostgreSQL, but pass at most `8 KiB` (truncated cleanly) back into the LLM context.
- **GPU/Resource release on HITL:** When a step enters `AwaitingApproval`, trigger an Eino `Interrupt`, persist the checkpoint to PostgreSQL, and **immediately release the inference/GPU lane** until the user decides.

---

## 4. Zero-Hallucination & Grounding Protocol

Apply all five layers to eliminate fabricated facts, invented file paths, phantom APIs, and bogus citations:

1. **Deterministic Retrieval First (Never Let the LLM Guess State):**
   - Fetch workspace trees, file excerpts, DB records, metrics, and installed models deterministically in Go. Never ask an LLM to recall mutable system state from memory.
2. **Grammar-Constrained Structured Outputs:**
   - For plans, tool calls, extraction, and scoring, enforce JSON Schema decoding at the model layer (e.g., Ollama `format` schema) AND validate in Go with strict JSON decoding (`DisallowUnknownFields` + JSON Schema validator).
   - On schema failure, permit at most **1 deterministic repair retry** passing the exact validation error; if it still fails, fail closed and report the error—never guess or silently coerce.
3. **Grounded Citation Verification (`CitationVerifier`):**
   - Assign every retrieved file excerpt, tool output, or web snippet a unique opaque source ID (`[src:1]`, `[src:file_id:L10-L40]`).
   - Require the model to cite only provided source IDs. In `OutputGuard`, extract all cited IDs via regex and verify 100% membership against the turn's evidence map. Strip or flag any fabricated citation ID or URL before returning or persisting `sources_json`.
4. **Explicit Abstention Contract ("Insufficient Evidence"):**
   - Instruct and enforce that when evidence is missing, a tool returns an error/empty result, or a question cannot be verified from provided context, the agent MUST explicitly abstain (`"Insufficient verified evidence to answer..."`) rather than fabricating an answer.
   - Pin low temperature (`0.0–0.2`) for tool calling, extraction, code analysis, and factual Q&A.
5. **Automated Anti-Hallucination Evaluation Gate:**
   - Maintain a versioned frozen evaluation dataset (`bench/eval_hallucination.jsonl`) covering: unanswerable queries, false premises, missing files, conflicting tool outputs, and indirect prompt injections.
   - **Mandatory CI/Release Thresholds:**
     - `0%` fabricated tool names or invalid tool argument schemas.
     - `100%` valid citation IDs matching retrieved evidence.
     - `>= 95%` correct abstention rate on unanswerable/missing-evidence prompts.

---

## 5. Security Standards (OWASP LLM Top 10 & Agentic Top 10)

Every Go agent service MUST implement and test these controls:

| OWASP Risk | Mandatory Go Implementation |
|---|---|
| **LLM01 / ASI01: Prompt Injection & Goal Hijack** | Wrap all untrusted external data (web fetch, uploaded files, MCP results, emails) in explicit XML/fence data delimiters. Implement **taint tracking**: once a run reads untrusted external data, set `run.Tainted = true` in state and force explicit HITL approval for every write, delete, shell, or external-send tool. |
| **LLM02 / ASI06: Sensitive Data Disclosure** | Run deterministic RE2 PII/secret redaction (`internal/redact`) on all logs and outbound web/MCP payloads. Never inject API keys, DB passwords, or session tokens into system or user prompts. Encrypt connector secrets at rest with **AES-256-GCM** using a separate key file (`/run/secrets/data_key`). |
| **LLM03: Supply Chain** | Pin exact container digests, Go module versions, model SHA-256 digests, and trusted MCP binary paths/packages. Run `govulncheck ./...` in CI. |
| **LLM05: Improper Output Handling** | Treat LLM output as untrusted user input. Zero shell interpolation (`exec.Command` with explicit argv slices only, never `sh -c <llm_text>`). Sanitize Markdown/HTML/Mermaid on the client. |
| **LLM06 / ASI02: Excessive Agency** | Run file/shell tools in an isolated container (`network_mode: none`, `read_only: true`, `cap_drop: ALL`, `no-new-privileges`, `pids_limit`). Resolve symlinks (`filepath.EvalSymlinks`) and verify strict containment inside the authorized workspace; hard-deny `.ssh`, `.aws`, `.gnupg`, `.env*`, and private keys. Bind HITL approvals to `(run_id, step_id, action_digest, workspace_revision, expires_at)`. |
| **SSRF (Web Fetch / MCP HTTP)** | Resolve DNS once, pin the resolved IP in a custom `net.Dialer.Control`, block loopback/RFC1918/link-local/metadata IP ranges, and re-validate on every HTTP redirect. |
| **Localhost / Web Security** | Bind loopback-only (`127.0.0.1`), enforce `Host` and `Origin` allow-lists, use `HttpOnly` + `SameSite=Strict` cookies, and isolate DB/Redis on an `internal: true` Docker network unreachable from tool/MCP runners. |

---

## 6. Compliance & AI Governance (NIST AI RMF, EU AI Act, GDPR)

1. **Local-First Data Residency & Minimization (GDPR / UK-GDPR):**
   - Keep inference, embeddings, files, and conversation history strictly local by default.
   - Require explicit opt-in consent before enabling any external egress (cloud LLM, web search, Slack, Gmail, external MCP).
2. **Right to Erasure:**
   - Every user-owned table uses `ON DELETE CASCADE`; deleting a user, conversation, or file must deterministically delete associated artifact blobs and purge cached Redis keys.
3. **Human Oversight & Transparency (EU AI Act):**
   - Surface active model name/digest, routing source, thinking/reasoning trace, taint state, and external tool calls in the UI.
   - Require explicit human confirmation with exact action preview before irreversible or external side effects.
4. **Immutable Audit Trail:**
   - Persist an append-only `audit_events` record for every authentication event, policy decision, HITL approval/rejection, tool invocation, and outbound call:
     `(id, ts, user_id, run_id, action, resource_id, model_digest, prompt_version, policy_decision, tainted, outcome_hash)` — strictly free of raw secrets or unredacted PII.
5. **Model & Prompt Versioning (NIST AI RMF):**
   - Store a version hash of the system prompt, guardrail ruleset, and pinned model digest on every generation/run record so any output is reproducible and auditable.

---

## 7. Reference Go Implementation Patterns (CloudWeGo Eino)

### Pattern A: Guardrail Aspect via Eino `callbacks.Handler`

```go
package guardrails

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components/model"
)

// NewGuardrailHandler enforces input/output guardrails across every Eino node.
func NewGuardrailHandler(redactor Redactor, verifier CitationVerifier, audit AuditLogger) callbacks.Handler {
	return callbacks.NewHandlerBuilder().
		OnStartFn(func(ctx context.Context, info *callbacks.RunInfo, input callbacks.CallbackInput) context.Context {
			if req, ok := input.(*model.CallbackInput); ok {
				// 1. Scan messages for injection markers & redact secrets before logging/egress
				redactor.CheckAndTag(ctx, req.Messages)
			}
			return ctx
		}).
		OnEndFn(func(ctx context.Context, info *callbacks.RunInfo, output callbacks.CallbackOutput) context.Context {
			if resp, ok := output.(*model.CallbackOutput); ok && resp.Message != nil {
				// 2. Verify all [src:...] citations exist in retrieved evidence
				if invalid := verifier.FindInvalidCitations(ctx, resp.Message.Content); len(invalid) > 0 {
					audit.RecordGuardrailFlag(ctx, "invalid_citation", fmt.Sprintf("%v", invalid))
				}
			}
			return ctx
		}).
		Build()
}
```

### Pattern B: Anti-Hallucination Grounded Citation Check

```go
package guardrails

import "regexp"

var srcTagRe = regexp.MustCompile(`\[src:([a-zA-Z0-9_.:-]+)\]`)

// VerifyCitations returns any cited source IDs not present in the turn's verified evidence set.
func VerifyCitations(answer string, allowedSources map[string]struct{}) []string {
	matches := srcTagRe.FindAllStringSubmatch(answer, -1)
	var invalid []string
	seen := make(map[string]struct{})
	for _, m := range matches {
		id := m[1]
		if _, ok := allowedSources[id]; !ok {
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				invalid = append(invalid, id)
			}
		}
	}
	return invalid
}
```

---

## 8. Mandatory Verification Checklist (Run Before Completing Work)

Before marking any Go AI agent feature, PR, or architecture phase complete, verify:

1. **Static Analysis & Vulnerability Scan:**
   ```bash
   go vet ./...
   govulncheck ./...
   golangci-lint run ./...
   ```
2. **Concurrency & Unit Tests (with Race Detector):**
   ```bash
   go test -race -count=1 ./...
   ```
3. **SQL & Schema Contract Verification:**
   ```bash
   sqlc verify
   ```
4. **Guardrail & Anti-Hallucination Gates:**
   - Prompt prefix byte-stability test passes (no per-turn `num_ctx` or timestamp injection).
   - Security tests confirm sandboxed tool runner has zero network/DB access, symlink escape fails closed, and tainted runs require HITL approval.
   - Anti-hallucination eval suite (`bench/eval_hallucination.jsonl`) meets `0%` fabricated tool calls, `100%` valid citations, and `>= 95%` abstention on unanswerable prompts.
   - `audit_events` captures every policy/tool decision with zero raw secrets or unredacted PII.
