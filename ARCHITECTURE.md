# EminentAI Local Architecture and Migration Plan

| | |
|---|---|
| Status, 23 December 2026 | Partly built. [Section 0](#0-as-built) describes what runs today. Sections 1 to 9 are the plan it came from, and also name things that were never built. Where they differ, section 0 and the code are right. |
| Legacy baseline | [EminentAiAgent](../EminentAiAgent), clean checkout at `a4aef6b` |
| Target | Apple Silicon MacBook M2 family, 16 GiB unified memory, Docker Desktop |
| Decision | Go 1.27 backend with a direct Ollama adapter, existing React/TypeScript UI, PostgreSQL 17 + Redis 8.x + Mailpit in Docker, native Ollama on macOS, Tauri desktop shell, official MCP Go SDK. Validate Eino for Plan/Agent. |
| Scope | Migrate working non-extension behaviors and inventory partial and advertised options. Keep local inference as the default. |

## Contents

0. [As built](#0-as-built)
1. [Recommendation and latency review](#1-recommendation-and-latency-review)
2. [High-level design](#2-high-level-design)
3. [Low-level design](#3-low-level-design)
4. [Numbered sequences](#4-numbered-sequences)
5. [Technology, cost and maintenance](#5-technology-cost-and-maintenance)
6. [Legacy feature and option audit](#6-legacy-feature-and-option-audit)
7. [Implementation and cutover plan](#7-implementation-and-cutover-plan)
8. [Review findings and release gates](#8-review-findings-and-release-gates)
9. [References](#9-references)

## 0. As built

### 0.1 System

```mermaid
flowchart TB
  subgraph client [Browser]
    APP["App at /app/<br/>React, TypeScript"]
    FRAME["Diagram frame at /diagrams/<br/>draw.io viewer, no session, no network"]
    CLASSIC["Classic page<br/>links in mails, and fixes until it goes"]
  end
  subgraph docker [Docker]
    GW["gateway<br/>Go, net/http"]
    PG[("PostgreSQL")]
    RD[("Redis")]
    MAIL["Mailpit"]
    DOC["doc-runner<br/>no network"]
    WS["workspace-runner<br/>no network"]
    MCP["mcp-runner<br/>optional"]
  end
  subgraph mac [macOS]
    OL["Ollama"]
    BR["host-bridge"]
    ENG["sd-server and whisper-server<br/>started when needed"]
  end
  CLOUD["Cloud model APIs<br/>optional"]
  APP -->|"HTTP and SSE"| GW
  CLASSIC -->|"HTTP and SSE"| GW
  APP -->|"diagram text"| FRAME
  GW -->|"pgx"| PG
  GW --> RD
  GW -->|"SMTP, and its HTTP API for the inbox"| MAIL
  GW -.->|"job search, with your key"| REED["Reed<br/>optional"]
  GW -->|"Unix socket"| DOC
  GW -->|"Unix socket"| WS
  GW -.-> MCP
  GW -->|"lease, then stream"| OL
  GW -.->|"provider/model only"| CLOUD
  GW -->|"token"| BR
  BR --> ENG
```

### 0.2 A chat turn

`internal/prompt` builds every prompt. The fixed preamble and the messages that were sent before stay the same from turn to turn, because Ollama reuses its cache only up to the first changed byte. Your own instructions and those of the chat's project follow the preamble in the system message, so they change only when you edit them or move the chat. Everything that belongs to one turn, such as the guidance of a slash command, documents and recalled messages, goes with the newest message.

```mermaid
sequenceDiagram
  participant B as App
  participant G as Gateway
  participant D as PostgreSQL
  participant M as Model
  B->>G: POST /api/branches/{id}/generations
  G->>D: Save the question, reserve the reply
  G-->>B: Address of the event stream
  G->>D: Read the branch
  G->>G: Route by fixed rules, fit into the context
  Note over G: Older messages that do not fit are searched for the question
  G->>M: Take the lease, stream
  M-->>G: Tokens
  G-->>B: Server-Sent Events
  G->>D: Save the reply
```

**Recall** (`internal/prompt/recall.go`). Local models load with a small context, so a long chat does not fit. The newest messages are kept. The others are cut into passages and ranked with BM25, the same way as documents, and the best matches go in front of the question, wrapped as untrusted text and with their place in the chat. It needs no second model. `prompt.Fit` reports recalled, shortened and left-out messages, and the page shows them. Only the open branch is searched. Questions about the order of messages work less well than questions about a topic.

**Temporary chats** (`web/src/state/chat.ts`, `web/src/lib/temporary.ts`) live in the page only. Each question sends the whole chat to `POST /api/chat/generations`, which builds the prompt in the same way and saves nothing. Pictures and documents travel with it instead of being uploaded. Opening another chat cancels a reply that is still being written.

### 0.3 Diagrams

`/architecture` and `/diagram` make the model write Mermaid, which small models know far better than the XML of draw.io. The page draws it with the code of draw.io, so the picture and the saved `.drawio` file are the same diagram.

```mermaid
sequenceDiagram
  participant M as Model
  participant C as Chat page
  participant F as Frame at /diagrams/
  M->>C: Reply with a mermaid block
  C->>F: postMessage with the text
  F->>F: Mermaid to draw.io shapes
  F->>F: Lay out groups with ELK
  F-->>C: SVG and .drawio file, or an error
  C->>C: Show the SVG as an img
```

| Decision | Reason |
|---|---|
| Three files from one commit of `jgraph/drawio`, with checksums, added by the Docker build | No npm package, no CDN at run time, and the version is fixed |
| A frame with `sandbox allow-scripts` and no `connect-src` | The text comes from a model. The code that reads it has no session, no storage and no network |
| The result is an `<img>` with a data address | Nothing in an SVG can run there, and the page needs no weaker policy |
| ELK for flowcharts with groups | Mermaid's usual layout can put one group over another and hide its boxes |

### 0.4 Pictures, GIFs and videos

The page asks for a job and reads its progress as lines of JSON. The result is uploaded and added to the chat as a message. A job takes the same lease as a chat, alone, and the chat model leaves memory first.

```mermaid
flowchart LR
  A["Command, or a plain wish<br/>about the last picture"] --> B{"Which kind"}
  B -->|"picture, photo"| I["/api/images/generations"]
  B -->|"GIF"| G["/api/gifs/generations"]
  B -->|"new set"| R["/api/images/remix"]
  B -->|"video"| V["/api/videos/generations"]
  I --> L["Exclusive lease"]
  G --> L
  R --> L
  V --> L
  L --> S["sd-server, through host-bridge"]
  S --> U["Upload, then a message in the chat"]
```

### 0.5 Plan and reality

| Area | Plan | Today |
|---|---|---|
| Backend | Go gateway, direct Ollama adapter | Built. Cloud models too, through `internal/llm` |
| Agents | CloudWeGo Eino graph | Own loop in `internal/agent`, tools and limits in `internal/agents` and `internal/policy`. Eino is not used |
| MCP | Official Go SDK | Own small client in `internal/mcp`, used for Buffer |
| Database | sqlc, golang-migrate | Hand-written pgx in `internal/store`; own runner for the numbered files in `migrations/` |
| Web | Existing React UI | New React app in `web/`, with every feature. The classic page `internal/httpapi/ui.html` stays until step 6 of [the plan](docs/pwa-plan.md) |
| Desktop | Tauri | Not built. The app installs from the browser |
| Documents | PDF and Word | Built, in `doc-runner` |
| Voice | Whisper, spoken replies | Built. Replies are read aloud with the voices of the device |
| Pictures | Infographics | Built and extended: sets, photo changes, styles, GIFs, video, carousels |
| Mail | Inbox in the app | Built: `internal/mail/inbox.go` reads Mailpit. Each account sees only mail to its own address |
| Job search, CVs, digests | Section 4, SD-13 | Built: Reed, import of a JSON file, one CV, daily schedule, digest in Dot and by mail. No Slack or Gmail |
| Import from the old app | `cmd/importer` | Built as `host/import.sh` and the gateway's `import-legacy` command: chats, pictures and documents. No settings, passwords or agent runs |
| Phone | Not planned | Built: local certificate or Cloudflare Tunnel, see [docs/phone.md](docs/phone.md) |
| Hosting | Not planned | Built: Railway with cloud models, see [docs/railway.md](docs/railway.md) |

## 1. Recommendation and latency review

Use **Go for the application backend**. Its standard HTTP streaming and cancellation primitives, PostgreSQL tooling, and single-binary deployment suit a local, single-instance app. Keep Rust in the existing Tauri shell. Go and Rust both spend most of a chat turn waiting on the same Ollama runtime. Compare them only if profiling shows application overhead is material. Reuse the React feature surfaces and port observable contracts before changing interaction semantics.

Keep **Ollama native on macOS** to use Metal. Docker Desktop runs the gateway, PostgreSQL, Redis and Mailpit. Ollama's Linux container cannot use Apple Metal through Docker Desktop. Docker Model Runner has separate Apple Silicon support and APIs, but adopting it would require validating Ollama-specific model lifecycle, capability, and stream behavior again. [Ollama FAQ](https://docs.ollama.com/faq) · [Docker Model Runner](https://docs.docker.com/ai/model-runner/)

### 1.1 Findings from the legacy code

| Priority | Evidence | Design response |
|---|---|---|
| P0 | The smart route's `ToolCallingIntentResolver` buffers a model response. `ChatService.SendPrehydratedMessageAsync` can send that answer as one delta. The classifier request uses a short context and omits branch history. The ordinary branch route already streams. | Route without a model request for ordinary chat, then stream the selected model directly with the active branch context. Measure old smart and old manual paths separately. |
| P0 | The configured model matrix can switch among text, vision, planner and image models. Request contexts also differ across paths. | Start with one resident multimodal candidate, one active generation and one context profile. Measure runner loads and context effects for the pinned artifact. |
| P0 | Smart dispatch has GPU coordination, while planning, agent, regenerate and other inference entry points have separate paths. | Route every app-owned native inference operation through one admission controller. Verify cancellation and restart behavior on the pinned runtime. |
| P1 | History and attachment payloads travel together in legacy persistence paths. Settings and archived state also live in browser storage. | Load only the selected branch tail and authorized attachment excerpts. Migrate browser settings through a separate import. |
| P1 | Streaming state can drive React message rerenders and Markdown work. Host observability invokes commands on polling paths. | Isolate active stream rendering. Sample host metrics off-path and report unavailable counters distinctly. |

Evidence: [legacy chat](../EminentAiAgent/src/EminentAi.Application/Chat/ChatService.cs) · [classifier](../EminentAiAgent/src/EminentAi.Infrastructure/Routing/ToolCallingIntentResolver.cs) · [orchestration facade](../EminentAiAgent/src/EminentAi.Application/Orchestration/AgentOrchestratorFacade.cs) · [observability](../EminentAiAgent/src/EminentAi.Api/Observability/ObservabilityService.cs).

### 1.2 Performance targets and measurement

Targets below are **provisional budgets** for the base M2 planning profile. No hardware measurements or speedup claims are carried over from the previous draft. Phase 0 records the actual chip, macOS, Docker Desktop, CPU/GPU placement, Ollama version, exact model digest, engine, quantization, context, prompt size, power state and background load.

| ID | Metric | Initial target and method |
|---|---|---|
| N1 | Backend overhead | ≤25 ms p95 added to a reused-connection first delta with a fixed-delay streaming stub, including session lookup, prompt lookup and gateway processing. Record cold connections separately. |
| N2 | First visible answer text | ≤0.8 s p50 and ≤1.5 s p95 for idle, warm, short text chat with no tools, no images, approximately 128 input tokens, and thinking disabled on a supporting model. Browser measures submit to first painted nonempty answer delta. |
| N3 | First progress | ≤150 ms p95 to accepted/queued status for an authenticated, valid local request. Record queue wait, first thinking delta and first answer paint independently. |
| N4 | Longer and cold turns | Report cold load separately and report p50/p95 at ~2K and ~4K input, plus vision, reasoning and tool workloads. Set achievable budgets after Phase 0. |
| N5 | Throughput | Record model tokens/s from Ollama `eval_count / eval_duration`, per-token display cadence, and p95 UI frame time. Compare direct native Ollama with the candidate under the same model and prompt. |
| N6 | Cancellation | UI acknowledges stop within 150 ms p95. Measure upstream stop and time until the next request starts safely as separate metrics. |
| N7 | Thread and endurance | Open a warm 200-message thread in ≤300 ms p95 with a paginated first view. During a 30-minute representative workload, require stable memory pressure, no sustained swap growth or OOM, and bounded queues. |

Run direct Ollama, legacy smart/manual, and Go container paths side by side in separate runs so they do not compete for the same model. Use identical inputs where supported and record route/model differences elsewhere. Use at least 100 warm short turns per comparison, an independent cold-load series, and a mixed workload of long turns, vision, cancellation, voice, model switches and images. Compare unstructured chat, follow-up references, code/architecture, schema adherence, vision, actual tool selection and refusal to route implicitly into side effects. Freeze the fixtures and report distributions and failures, including timeout and overload rate.

Start with roughly 4K allocated context, one loaded model and one parallel request. Reserve space inside the window for outputs, images and tool results. Try an 8K profile only after memory/quality measurements. First validate `qwen3.5:4b` and a smaller fast candidate. Keep an installed 9B-class model as an explicit quality profile only if it passes the memory gate. Model digests and profile names belong in the deployment manifest. Warm the default model at controlled startup or on explicit request. Confirm the loaded model and context with `ollama ps`. Keep model, prompt prefix and tool ordering stable to improve the opportunity for reuse, and measure the result against control turns. [Ollama context](https://docs.ollama.com/context-length) · [Ollama chat API](https://docs.ollama.com/api/chat) · [Qwen model catalog](https://ollama.com/library/qwen3.5)

## 2. High-level design

### HLD-01 System context

```mermaid
flowchart LR
  U["Browser / installed PWA / Tauri"] --> G["Go gateway and React static assets"]
  G --> P["PostgreSQL: durable application state and work"]
  G --> R["Redis: transient cache and rate limits"]
  G --> M["Mailpit: local email capture"]
  G --> H["Native engine adapter"]
  H --> O["Ollama on macOS"]
  H --> V["whisper.cpp on macOS"]
  H --> I["Image engine on macOS"]
  G --> T["Workspace runner"]
  G --> E["Explicitly enabled external integrations"]
```

### HLD-02 Deployment and trust boundaries

```mermaid
flowchart TB
  C["Same-origin loopback UI"] --> G["Compose gateway: 127.0.0.1:5210"]
  subgraph Docker["Docker Desktop ARM64"]
    G --> D["Internal data network"]
    D --> P["PostgreSQL"]
    D --> R["Redis"]
    D --> M["Mailpit SMTP and inbox"]
    G --> S["Shared Unix socket volume"]
    S --> T["Workspace runner: network none"]
    G --> E["Restricted integration boundary"]
  end
  G --> H["Authenticated, narrow host adapter"]
  subgraph Mac["Native macOS"]
    H --> O["Loopback Ollama"]
    H --> V["Loopback Whisper"]
    H --> I["Loopback image engine"]
  end
```

Only publish the gateway by default. The in-app mail view uses a same-origin API that shows each account only mail to its own address, also for the admin, because a password link signs in whoever holds it. A direct Mailpit UI port is an opt-in loopback mapping. The gateway-to-native reachability and LAN isolation check is mandatory on the installed Docker Desktop version. Use `host.docker.internal` for discovery and verify the adapter's actual bind and firewall behavior. If the verified container path cannot be made private, run the same Go gateway natively with Docker infrastructure and scoped, authenticated loopback-only data and mail ports. Keep the same browser origin and rerun the latency and security gates for that topology. [Docker Desktop networking](https://docs.docker.com/desktop/features/networking/)

### HLD-03 Request, compute, and unified memory lanes

```mermaid
flowchart LR
  C["Chat and interactive voice turn"] --> A["Bounded admission controller"]
  P["Plan and next agent step"] --> A
  I["Vision and exclusive image rendering"] --> A
  B["Warm-up, optional title/summary, other background inference"] --> A
  A --> G["One in-flight GPU-heavy operation"]
  J["Job search, SMTP, ingest and external I/O"] --> W["Durable PG work loop with separate CPU and I/O limits"]
```

```mermaid
flowchart LR
  ID["Idle<br/>No model loaded"] -->|"App opened / warm"| CR["Chat Ready<br/>Default 4B resident"]
  CR -->|"Keep-alive idle"| ID
  CR <-->|"Each turn"| CB["Chat Busy<br/>Chat, Plan, Agent, Vision"]
  CR <-->|"User selects 9B,<br/>returns to 4B"| QU["Quality Lane<br/>9B model only (if passes gate)"]
  CR <-->|"Image confirmed,<br/>chat model released then rewarmed"| IM["Image Lane<br/>sd-server exclusive"]
```

Interactive requests outrank queued background work, with age-based fairness and bounded wait. An already running GPU-heavy operation holds its slot until the engine reaches a terminal state or the coordinator has a safe recovery. Approvals and network tool calls release inference capacity between agent steps. Jobs use deterministic scoring by default.

### HLD-04 Fast path vs. slow path

```mermaid
flowchart LR
  M["User Message"] --> A["Auth & Idempotency<br/>(PG + Redis cache)"]
  A --> R{"Deterministic Router<br/>RE2 rules, no LLM call"}
  R -->|"general, code,<br/>architecture, vision"| P["Prompt Assembler<br/>Byte-stable prefix"]
  P --> Q["Admission Controller<br/>Interactive lane"]
  Q --> O["Resident Model<br/>Warm on Metal GPU"]
  O -->|"Zero-copy NDJSON -> SSE<br/>+ local replay ring"| UI["Browser (rAF batched)"]
  R -->|"image request"| C["Confirm Chip"]
  C --> I["Exclusive Image Lane"]
  R -->|"plan or agent"| AG["Eino Agent Runtime<br/>+ 5-Layer Guardrails"]
  AG --> Q
  I --> UI
```

The fast path has **zero model reloads, zero classifier LLM round-trips, and zero response buffering**.

### HLD-05 Trust boundaries and network segmentation

```mermaid
flowchart TB
  subgraph Z1["Zone 1 - Browser / Tauri"]
    B["React 19 UI<br/>HttpOnly SameSite Cookie"]
  end
  subgraph Z2["Zone 2 - Gateway (edge + data)"]
    G["Go Gateway<br/>Auth, Policy, Eino Guardrails, PII Redaction"]
    K["AES-256-GCM Master Key<br/>File-Backed Secret"]
  end
  subgraph Z3["Zone 3 - Data Plane (internal: true)"]
    PG[("PostgreSQL 17<br/>SCRAM-SHA-256")]
    RD[("Redis 7<br/>Auth + Bounded TTL")]
    MP["Mailpit<br/>Internal SMTP + Admin Inbox"]
  end
  subgraph Z4["Zone 4 - Workspace Sandbox (network_mode: none)"]
    T["workspace-runner<br/>Shared Unix Socket IPC Only<br/>No Net, No Host, No DB/Redis"]
  end
  subgraph Z5["Zone 5 - MCP Integration Boundary"]
    X["mcp-runner (profile mcp)<br/>Scoped Connector Secrets<br/>No DB/Redis Access"]
  end
  subgraph Z6["Zone 6 - macOS Host"]
    H["Loopback Ollama, whisper, sd-server<br/>Authenticated host-bridge"]
  end

  B -->|"Same-origin only"| G
  G --- K
  G -->|"data net"| PG
  G -->|"data net"| RD
  G -->|"data net"| MP
  G -->|"Unix socket volume"| T
  G -->|"edge net"| X
  G -->|"host.docker.internal"| H
  T -.->|"BLOCKED (network_mode: none)"| H
  T -.->|"BLOCKED (not on data net)"| PG
  X -.->|"BLOCKED (not on data net)"| PG
```

### HLD-06 Durable state and delivery

```mermaid
flowchart LR
  C["Request"] --> P["PostgreSQL: resource, idempotency and pending work"]
  P --> W["Single execution owner"]
  W --> B["Bounded in-process replay ring"]
  B --> S["SSE subscribers"]
  W --> P
  W --> F["App-owned artifact volume"]
  W -. "Transient lookup cache or wake hint" .-> R["Redis"]
  P --> X["Backup and restart recovery"]
  F --> X
```

## 3. Low-level design

### LLD-01 Modules, contracts and boundaries

```mermaid
flowchart TB
  subgraph GW["Go Gateway Process (Modular Monolith)"]
    HTTP["HTTP Router (stdlib net/http)<br/>Auth, CSRF/Origin, RateLimit, Idempotency"]
    CHAT["Chat & Streaming Service<br/>(Direct Fast Path)"]
    ROUT["Compiled RE2 Intent Router"]
    PRMT["Prefix-Safe Prompt Assembler"]
    SCHD["Bounded Admission Controller"]
    AGNT["CloudWeGo Eino Agent Runtime<br/>+ 5-Layer Guardrails & Policy"]
    IMGP["Image Adapter (Exclusive Lane)"]
    VOIC["Voice & Transcription Handler"]
    JOBS["Durable PG Work Loop & Jobs"]
    OBSV["Redacted Metrics & Health"]
    STOR["Repository Layer (pgx/v5 + sqlc)"]
    RCCH["Transient Redis Cache / Limiter"]
    OLLC["Custom Ollama NDJSON Client"]
  end

  HTTP --> CHAT
  HTTP --> AGNT
  HTTP --> IMGP
  HTTP --> VOIC
  HTTP --> JOBS
  HTTP --> OBSV
  CHAT --> ROUT
  CHAT --> PRMT
  CHAT --> SCHD
  CHAT --> RCCH
  AGNT --> SCHD
  IMGP --> SCHD
  VOIC --> CHAT
  SCHD --> OLLC
  CHAT --> STOR
  AGNT --> STOR
  JOBS --> STOR
  JOBS --> RCCH
```

| Module | Responsibility |
|---|---|
| `cmd/gateway`, `internal/httpapi` | Same-origin React assets, JSON and SSE APIs, authentication middleware, composition |
| `internal/chat`, `routing`, `ollama`, `admission` | Immutable request snapshot, model capability selection, bounded NDJSON decoding, scheduling, rendering events |
| `internal/store`, `migrations`, `internal/work` | pgx/sqlc repositories, versioned DDL, idempotency, checkpointing, leased work (`FOR UPDATE SKIP LOCKED`) and outbox delivery |
| `internal/agent`, `guardrails`, `policy`, `connectors` | **CloudWeGo Eino** graph/ADK runtime (interrupt/checkpoint/resume), 5-layer guardrail & anti-hallucination callbacks, scoped policy/taint engine, **Official MCP Go SDK** (`modelcontextprotocol/go-sdk`) connector discovery and constrained dispatch |
| `cmd/workspace-runner`, `cmd/mcp-runner`, `cmd/host-bridge` | Workspace and parsing isolation (`network_mode: none`), isolated MCP connector host, native inference adapters & owned process lifecycle |
| `internal/jobs`, `auth`, `mail`, `redact`, `telemetry` | Source ingestion, filters, session lifecycle, outbox, 12 RE2 PII redaction rules, redacted metrics |
| `web/`, `desktop/`, `cmd/importer`, `bench/` | Existing React 19 UI, Tauri 2 shell, read-only legacy SQLite import, repeatable latency and hallucination fixtures |

Proposed repository layout:

```text
EminentAiAgent-New/
  ARCHITECTURE.md
  .agents/skills/go-ai-agent-architect/SKILL.md
  compose.yaml                  # Core stack: gateway, postgres, redis, mailpit, workspace-runner, mcp-runner (profile)
  sqlc.yaml
  migrations/                   # golang-migrate SQL migrations (0001_init.up.sql, ...)
  cmd/
    gateway/                    # Main HTTP/SSE server entrypoint
    workspace-runner/           # Sandboxed file/shell/zip RPC over Unix socket (network_mode: none)
    doc-runner/                 # PDF/DOCX text extraction over its own Unix socket (network_mode: none, no mounts)
    mcp-runner/                 # Isolated MCP stdio/Streamable HTTP connector host (profile: mcp)
    host-bridge/                # Native macOS ARM64 engine supervisor, started by .start.sh
    importer/                   # One-time read-only SQLite -> PostgreSQL migration CLI
  internal/
    httpapi/                    # Same-origin handlers, SSE, CSRF/Origin, idempotency
    chat/                       # Fast-path streaming, replay ring, checkpointing
    routing/                    # Compiled RE2 intent router
    ollama/                     # Wire-exact persistent NDJSON client (no per-turn num_ctx)
    admission/                  # Single-lane GPU admission controller & safe release
    agent/                      # CloudWeGo Eino graph, PostgreSQL CheckPointStore, Go fallback
    guardrails/                 # Input/output guards, JSON schema validator, citation verifier, abstention
    policy/                     # Scoped action authorization, taint tracking, HITL approvals
    connectors/                 # Official MCP Go SDK client & per-connector credential isolation
    store/                      # sqlc-generated queries + pgxpool + artifact volume manager
    work/                       # PostgreSQL FOR UPDATE SKIP LOCKED queue, leases, fencing, outbox
    redact/                     # 12 deterministic RE2 PII/secret redaction rules
    jobs/ auth/ mail/ telemetry/
  web/                          # React 19 + Vite UI
  desktop/                      # Tauri 2 desktop shell
  host/                         # LaunchAgent plists, install.sh, doctor.sh, backup.sh
  bench/                        # Latency harness, eval_hallucination.jsonl, frozen fixtures
```

Start with one gateway process and background goroutines. Keep domain modules in-process. Create a separate process where there is a distinct privilege or resource boundary.

### LLD-02 Start, stream, replay and stop

```mermaid
flowchart LR
  O["Ollama NDJSON<br/>(Reused Transport)"] --> S["Bounded Scanner<br/>Per-Line Decode"]
  S --> G["Generation Owner<br/>(Independent Context)"]
  G --> R["In-Process Replay Ring<br/>(Ordered Monotonic Seq)"]
  G --> K["Async Bounded Checkpoint<br/>PostgreSQL"]
  R --> W["SSE Subscribers<br/>Flush First Delta Immediately"]
  W --> F["Browser fetch() Reader"]
  F --> P["Ref Buffer -> 1 Paint<br/>per requestAnimationFrame"]
```

1. A generation POST accepts `Idempotency-Key` and expected branch revision. In one short transaction, check ownership and idempotency, lock the branch row, and verify its revision. For a new turn, append the user message and reserve that revision for one generation. For regenerate, record the chosen parent path without appending a user message. Commit the generation and stable request hash with the reservation. A repeat with the same body returns the existing generation ID. A changed body or stale branch returns `409`. The committed row survives loss of the HTTP response.
2. The UI immediately connects to `GET /api/generations/{id}/events`. The gateway authenticates the stream and checks ownership before replay and again on each reconnect. The worker owns its own context. Subscriber disconnect detaches the subscriber. An explicit cancel or expiry ends execution. Bound maximum runtime, heartbeat cadence, per-stream queue and overall lifetime.
3. Read Ollama NDJSON on a reused transport with bounded record size, separate request/decode/idle budgets and defensive parsing. Append each typed event to the ordered local ring before publishing it. Flush first visible delta immediately. Coalesce subsequent small adjacent text deltas when profiling justifies it. Parse partial tool calls and reasoning separately. A slow subscriber can reconnect without holding the upstream reader.
4. Use a generation ID plus monotonic sequence. Register subscriber and capture replay cutoff under a shared lock. Replay through the cutoff, then consume live events above it. Deduplicate IDs client-side. Heartbeats carry no ID. On a gap or restart, read the generation snapshot and emit a replace event with its checkpoint sequence, then resume from a valid cursor or render the terminal snapshot. Never splice a stale checkpoint onto an unchecked live cursor.
5. Write periodic bounded partial snapshots asynchronously. Commit final content, usage, status and branch head atomically with the matching revision before emitting the terminal event. A checkpoint is progress and does not imply completion. After process loss, reconcile active generations to interrupted with their most recent committed partial before accepting conflicting branch writes. A user can explicitly retry. Bound retained replay bytes and age independently of message persistence.
6. Stop is a durable, idempotent command. Cancel the upstream request in the generation owner, settle the race with completion through a conditional PostgreSQL state transition, and keep the checkpoint or latest partial. A closed HTTP stream does not prove Metal work has stopped. Hold the lane until the adapter satisfies its release contract or marks the engine unavailable for recovery.

```mermaid
stateDiagram-v2
  [*] --> Queued
  Queued --> Running
  Queued --> Cancelled
  Running --> Completed
  Running --> CancelRequested
  Running --> Failed
  Running --> Interrupted
  CancelRequested --> Cancelled
  CancelRequested --> Interrupted
```

```mermaid
flowchart LR
  N["Ollama NDJSON"] --> D["Bounded decoder"]
  D --> W["Generation worker"]
  W --> R["Ordered replay ring"]
  R --> E["SSE subscribers with write deadlines"]
  W --> P["PostgreSQL checkpoint and terminal state"]
  P --> E
```

### LLD-03 Admission, durable work and Redis

- PostgreSQL owns jobs, delivery outbox, retry state, generation, schedule occurrences, locks and status. One worker claims ready work in a short transaction using a unique work key and `FOR UPDATE SKIP LOCKED`. Record a lease expiry and fencing version. Reclaim abandoned retry-safe work with a new version, and reject stale completion. Do not keep a SQL transaction open during inference or provider I/O. Route model work through the admission controller and adapter lifecycle checks.
- Redis holds short-lived status/cache entries, bounded operational rate-limit counters, and optional wake hints. It never grants access, owns a lease or stores the only copy of a job or event required for correctness. Use short TTLs and an explicit memory budget. On Redis failure, fall back to PostgreSQL for state, use a stricter bounded in-process limiter, and poll ready work with backoff. If PostgreSQL is unavailable, return a bounded error for stateful operations and reconcile active work during recovery.
- Limit active tasks and queued requests per branch and owner. Use separately bounded external I/O workers. Keep matching term, offer and job IDs stable across retries. Redis Streams can be a future notification transport if there is more than one gateway. The single-instance gateway has no cross-node cancellation dependency.

### LLD-04 Routing, models and prompt construction

```mermaid
flowchart TD
  A["Message + UI State"] --> B{"Manual mode or model<br/>selected?"}
  B -->|yes| B1["Selected mode & model<br/>source: manual"]
  B -->|no| C{"Image attached?"}
  C -->|yes| C1["Vision<br/>source: attachment"]
  C -->|no| D{"Explicit image request?<br/>(verb + image noun)"}
  D -->|yes| D1["Confirm chip<br/>(no implicit side effect)"]
  D -->|no| E{"Code signals?<br/>(fence, stack trace, lang)"}
  E -->|yes| E1["Code<br/>source: rule"]
  E -->|no| F{"Architecture signals?<br/>(HLD, LLD, sequence)"}
  F -->|yes| F1["Architecture<br/>source: rule"]
  F -->|no| G["General / Inherit Branch<br/>source: default"]
```

```mermaid
flowchart LR
  subgraph STABLE["Reused from Ollama KV Prefix Cache"]
    S["Byte-Stable System Preamble<br/>Fixed version, no clock/date"] --> T["Canonically Sorted<br/>Tool Schemas"] --> H1["Turn 1"] --> H2["Turn 2"]
  end
  subgraph NEW["Prefilled This Turn"]
    N["New User Message<br/>+ Verified Excerpts"]
  end
  H2 --> N
```

- Resolve explicit Chat/Plan/Agent mode, manual intent and model selection first. For Auto, use explicit attachment type and high-confidence language rules. Ambiguous follow-ups inherit the current branch context or ask for clarification. Never implicitly promote into action mode. Keep a visible intent/model badge and override.
- Build the model catalog from locally installed models and capability probes. Retain legacy configured aliases and tier labels as importable metadata. Select only installed, compatible models and distinguish chat, coding, vision, tools, embedding and image capabilities. Offer a replacement or report a missing capability instead of silently losing the selected mode.
- Keep a stable ordered preamble with versioned custom rules and tool schemas. Build messages from the selected branch path and stable attachment references. Reserve room for the next output and tools, cap history, and produce a bounded summary with provenance. Preserve original history. No classifier call, per-turn model pull, external network call or Redis RPC is required for ordinary routing.
- Send attached documents whole while all of them fit. Otherwise rank passages of about 900 bytes against the newest question with BM25 in the gateway (`internal/prompt/passages.go`), honour a page or section named in the question, and sample evenly for summaries. The passages travel with the newest question, so earlier turns stay byte-identical for the prefix cache. The page names what was read. Embeddings were left out because a second resident model would compete with the chat model for memory; the cost is that a question sharing no words with the text can miss it.
- Pin the context profile on the serving instance initially. Send supported thinking options only on models that advertise them, including nonboolean controls where applicable. Surface reasoning separately from answer text and define retention explicitly. Document any switch that changes actual source prompts, model or cache behavior. [Ollama streaming](https://docs.ollama.com/capabilities/streaming) · [Ollama thinking](https://docs.ollama.com/capabilities/thinking)

### LLD-05 PostgreSQL schema, query paths and artifacts

```mermaid
erDiagram
  users ||--o{ sessions : has
  users ||--o{ conversations : owns
  conversations ||--o{ branches : has
  conversations ||--o{ messages : contains
  messages ||--o{ messages : "parent of"
  branches }o--|| messages : "head points to"
  branches ||--o{ generations : "tracks"
  messages ||--o{ message_attachments : has
  files ||--o{ message_attachments : "stored as"
  users ||--o{ files : owns
  conversations ||--o{ agent_runs : has
  agent_runs ||--o{ agent_steps : has
  agent_steps ||--o{ approvals : requests
  connectors ||--o{ connector_secrets : has
  connectors ||--o{ policy_rules : has
  job_runs ||--o{ job_results : has
  job_runs ||--o{ outbox_items : queues
  users ||--o{ audit_events : generates
```

| Data | Keys and invariants |
|---|---|
| Users, sessions, reset tokens, scoped API credentials, setup state | Stable user ID, unique normalized email, expiry and revocation. Store token verifiers. Consume one-time tokens transactionally. |
| Conversations, branches, messages | Conversation owner, branches with head and revision, immutable parent-linked messages. Parent and head reference the same conversation, enforced by composite foreign keys. Index by owner/update time and conversation/parent. |
| Generations, idempotency, feedback | Owner, branch, base revision, status, sequence checkpoint, usage, error class and completion time. One active writer per branch. Unique owner/operation/idempotency key and bounded retention for completed keys. |
| Files, links, generated images | Owner-scoped artifact row, content hash, byte count, storage key, media type and ingest state. References link messages or jobs to validated artifacts. Files travel over authenticated handlers. |
| Plans, agent runs, steps, approvals | Run ownership, immutable plan version, ordered attempts and exact normalized action snapshot. Approve by run, step, action digest, workspace revision and expiry. |
| Audit events | Append-oriented audit rows with actor and resource references, policy and prompt versions, outcome, retention and separate operator permissions. |
| Connectors, policy rules, settings | Versioned per-owner settings and connector policy. Secret references are scoped. Separate host deployment settings from browser preferences. |
| Job criteria, source events, job runs, results, schedule occurrences, outbox | Owner/source/source-key uniqueness, run snapshots, deduplication, attempt/fencing fields and next-attempt index. Store delivery outcomes separately from report generation. |

Load bounded branch ancestry, plus only authorized excerpts needed for the current turn. Regenerate creates a sibling answer from the original answer's parent, excluding the replaced sibling from the prompt. Fork points a new branch at a chosen immutable message. Keep titles/archive/search filters as shipped and add content search with a GIN full-text index as a separately testable enhancement. Preserve legacy case-insensitive title substring matching.

Stage blobs in a managed volume, validate and atomically publish them under an opaque key before committing the reference. Reconcile staged/orphaned files, reject dangling references, and defer unreferenced deletion through a retention period. A hash is a deduplication aid; every read still verifies ownership. Use migrations under a dedicated role and separate runtime DB privileges. Backups must cover both rows and referenced bytes at a consistent point.

**Branch context query (`sqlc`) & append-only compliance audit DDL:**

```sql
-- name: GetBranchPath :many
WITH RECURSIVE path AS (
  SELECT m.id, m.parent_id, m.role, m.content, m.prompt_suffix, 0 AS depth
    FROM messages m
    JOIN branches b ON b.head_message_id = m.id
   WHERE b.id = $1 AND b.user_id = $2
  UNION ALL
  SELECT m.id, m.parent_id, m.role, m.content, m.prompt_suffix, p.depth + 1
    FROM messages m
    JOIN path p ON m.id = p.parent_id
)
SELECT id, role, content, prompt_suffix
  FROM path
 ORDER BY depth DESC;

-- Append-only compliance audit trail (runtime DB role granted INSERT/SELECT only)
CREATE TABLE audit_events (
  id              UUID PRIMARY KEY,
  ts              TIMESTAMPTZ NOT NULL DEFAULT now(),
  user_id         UUID REFERENCES users(id) ON DELETE SET NULL,
  actor_type      TEXT NOT NULL CHECK (actor_type IN ('user','agent','system')),
  action          TEXT NOT NULL,
  resource_type   TEXT NOT NULL,
  resource_id     TEXT NOT NULL,
  model_digest    TEXT,
  prompt_version  TEXT,
  policy_decision TEXT,
  tainted         BOOLEAN NOT NULL DEFAULT false,
  outcome_hash    BYTEA
);
CREATE INDEX ix_audit_events_user_ts ON audit_events (user_id, ts DESC);
```

### LLD-06 Planning, agent steps and workspace

```mermaid
stateDiagram-v2
  [*] --> Planning
  Planning --> Thinking: Plan accepted or skipped
  Thinking --> Checking: Tool call requested
  Thinking --> Done: Verified final answer
  Checking --> Executing: Policy allows
  Checking --> AwaitingApproval: Policy asks (Eino Interrupt -> PG Checkpoint -> Free GPU)
  Checking --> Thinking: Policy denies (reason returned)
  AwaitingApproval --> Executing: Approved (exact action digest)
  AwaitingApproval --> Thinking: Rejected or expired
  Executing --> Thinking: Bounded result (8 KiB cap) appended
  Thinking --> Halted: Step, token, loop, or time limit
  Executing --> Halted: Cancelled or ambiguous interruption
  AwaitingApproval --> Halted: Cancelled
  Done --> [*]
  Halted --> [*]
```

Plan mode produces editable structured text or schema-validated steps. Persist the chosen revision so promotion uses exactly the reviewed plan. Budget model calls, tool results, wall time and iterations. Start with a single agent loop and scoped workspace tools. Persist the run across disconnects and make outcomes visible after restart. A cancelled or expired approval never authorizes a side effect. Before dispatch, authorize the action, revalidate workspace scope, and persist the action intent. After dispatch, record outcome. On an ambiguous interruption of a side-effecting step, mark it for user review and avoid automatic rerun.

Run file operations and explicitly user-authorized local developer commands in a dedicated, resource-capped Linux runner with `network_mode: none`, a read-only root filesystem and no Docker socket. Give it only the selected project mount and a gateway IPC volume. Bound path traversal, symlink resolution, archive expansion, output and process lifetime. Keep read and write permissions separately configurable. Host-only toolchains such as Xcode are a behavior change. Offer manual execution for those workflows and carry this limitation into user acceptance. The app's action surface is for local project work and authorized integrations, with unattended SSH, arbitrary network shell and autonomous offensive workflows outside the tool policy.

**Project folders, as built:** access has two levels. `WORKSPACE_ROOT` is all that Docker mounts; `host/workspace.sh` sets it on the Mac, because a container cannot open a folder dialog or add a mount. Below it, the admin account allows single folders in the page, to read or to change (`workspace_folders`, bound to the root they were allowed under). Other accounts cannot, because the files belong to the owner of the Mac. A run gets one folder: the gateway checks the permission in the database on every tool call, so taking it back stops a run that has started, and the runner opens the folder with `os.Root`, so paths and symlinks cannot leave it. An agent that writes is refused in a read-only folder before it starts. Without a database, in local single-user mode, a run gets the whole root.

### LLD-07 MCP, web and network policy

Retain the 14 suggested connector cards of the legacy app (the catalog now has 15, with Buffer), role filters and dependency/setup guidance. Register trusted stdio programs by pinned executable or package, validate connector config and enforce effective tool capabilities per run. Provide Streamable HTTP as a tested transport for enabled connectors, with explicit egress, authenticated requests and least-privilege credentials. Existing transport and policy labels that lack implementation must stay visibly unavailable until their behavior passes tests. External integrations get per-connector credentials only. The built-in PostgreSQL connector requires a separate user-authorized database or read replica with scoped credentials. Keep it outside the app data network. [MCP transport specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports)

**MCP, as built:** Buffer is the only connector with a working connection. `internal/mcp` is a small hand-written client for Streamable HTTP and for OAuth with PKCE and client registration, instead of the MCP SDK: one trusted server and four tools did not justify a fifth dependency. `internal/buffer` fixes the server address, the tools and the arguments, and uploads only to Buffer's own host. The gateway calls it directly, not through `mcp-runner`, because it needs the user's encrypted grant (`connector_secrets`, sealed with the data key and bound to the user). Posting starts only from a dialog that the user confirms, with the policy “Ask” checked in Go. Models and agents have no Buffer tools. See [docs/buffer.md](docs/buffer.md). Revisit the SDK when a second remote server is added.

**As built:** cloud inference is available and off by default. `internal/llm` routes a model named `provider/model` to the Anthropic Messages API, the OpenAI Responses API or a Chat Completions API, and everything else to Ollama. It uses `net/http` instead of the vendors' SDKs. A provider exists only when its key is set, and a key does not change the default model while Ollama is on. The page names the provider that receives the messages. On a public address (Railway) the gateway requires a database, a setup token for each account and secure cookies; the runners and the host bridge are not available there. See [docs/railway.md](docs/railway.md).

Web search and web fetch are separate capabilities. Default to local inference with cloud inference disabled and outbound integration opt-in. Detect whether the configured local-only runtime permits its web search option. Use an explicitly configured search adapter when needed. Gate all remote destinations, check redirects, and keep models, prompts, files and credentials local unless the specific integration allows the minimum required payload. Treat tool results as data and make action decisions from normalized, locally evaluated policy. [Ollama local FAQ](https://docs.ollama.com/faq) · [Ollama web search](https://docs.ollama.com/capabilities/web-search)

### LLD-08 Image and vision

```mermaid
flowchart LR
  A["Brief + optional<br/>reference image"] --> B["Resident LLM:<br/>Analyze reference & JSON cards"]
  B --> C["Release Ollama model<br/>(if memory policy requires)"]
  C --> D["host-bridge:<br/>Start native image server"]
  D --> E["Exclusive Image Lane<br/>(FLUX.2-klein / candidate)"]
  E --> F["Commit artifact + PG row"]
  F --> G["Stop image server &<br/>confirm memory release"]
  G --> H["Offer idle chat rewarm"]
```

Use Ollama's vision API for supported image analysis and keep dedicated installed vision models selectable. The infographic flow validates prompt intent, can analyze a supplied reference and produces a structured briefing, then submits an exclusive image job. Prefer testing a native `stable-diffusion.cpp` adapter with pinned engine/model and capability discovery. The legacy source uses experimental Ollama image tags and the binding on the chosen Ollama version needs verification. FLUX.2 klein 4B is a candidate subject to its full encoder, decoder, resolution and license set passing the memory gate. Include a lower-footprint candidate and gate image launch on available headroom. Stream actual engine progress when available and show its current stage otherwise. After terminal/cancel, confirm engine memory release, commit the image artifact if complete, and offer chat rewarm when idle.

**As built:** Ollama 0.32.6 removed image generation, so images use `sd-server` only. `cmd/host-bridge` starts it on demand and stops it after each job. The catalog in `internal/image/models.go` holds FLUX.2 Klein 4B and Z-Image Turbo, which share one text encoder. The gateway holds the GPU lease, unloads the resident chat model first and stops the image engine before it releases the lease. A photo sent with the prompt is edited: it goes to FLUX.2 Klein as a reference image, so `sd-server` decodes an uploaded PNG or JPEG natively on the host. The gateway only checks its signature. A plain message such as "add a hat" also starts an edit: `internal/routing/photoedit.go` holds the rule, `/api/models` hands it to the page, and the page runs the job. Other messages with a photo go to the chat model, with a hint that names the command.

**Sets, as built:** `/remix-images` is the reference flow above, without the infographic layout. `internal/remix` gives 1 to 4 references to the chat model and gets a JSON plan back: the copied content, one shared style, a post text and 1 to 6 pictures. The plan is checked strictly, with one repair. The pictures are then drawn from the plan as text, never from the reference pixels, under one GPU lease and one engine start. `POST /api/images/import` fetches a picture by link through the SSRF guard and follows `robots.txt`.

**Styles, as built:** `/style-images`, and `/generate-image` with a phrase such as “in this style”, use the attached pictures as examples. `internal/remix/style.go` has the chat model describe their look in fixed fields, without their content, and adds that text to each prompt. FLUX.2 Klein ignored the style when it got the example as a reference image, and Z-Image and Wan take no reference, so the pixels are never sent. The lease order is the same as for sets: read first, then unload, then draw.

**Progress, as built:** image, set and video requests answer with lines of JSON (`application/x-ndjson`): `progress`, then results, then `done` or `error`. The numbers come from the `progress` object of the `sd-server` job. `internal/image/progress.go` maps its stages to one bar; the build in use also reports a `loading` stage that its documentation does not list. A stage without counts holds the bar still.

**Video, as built:** `/generate-video` uses the same engine, lease and unload steps for a fixed 5 second, 480×832 clip: Wan 2.1 T2V 1.3B with the self-forcing LoRA (4 steps) and the TAEHV decoder, because the full VAE does not fit in 16 GB. The finished WebM is stored in `uploads`. The job lives only as long as the request, so closing the page cancels it.

**GIFs, as built:** `/generate-gifs` makes 1 to 3 clips of 33 frames at 480×480 with the same model, in one engine start. The engine returns an AVI of JPEG frames, and `internal/image/gif.go` turns it into a looping GIF below 6 MB with the standard library, so there is no `ffmpeg`. [Image server API](https://github.com/leejet/stable-diffusion.cpp/blob/master/examples/server/api.md) · [FLUX.2 integration](https://github.com/leejet/stable-diffusion.cpp/blob/master/docs/models/flux2.md)

### LLD-09 Voice

```mermaid
flowchart LR
  M["Microphone<br/>(Bounded duration/bytes)"] --> G["Go Gateway<br/>Multipart / Voice Handler"]
  G --> W["Native whisper.cpp<br/>(Lazy-started)"]
  W --> C["Active Conversation<br/>Regular Chat Fast Path"]
  C --> S["Answer / Optional<br/>Sentence Splitter"]
  S --> T["Browser Speech /<br/>macOS Local Voice Fallback"]
```

Preserve microphone dictation, `whisper` health/start and multipart transcription plus read-aloud/voice replies. Use localhost browser permissions or validated Tauri WKWebView permissions, explicit capture controls, bounded audio duration/bytes, native `whisper.cpp` and the active conversation's regular chat pipeline. Default to the existing browser speech experience where a verified local voice is available. Offer a tested native macOS voice adapter as a local fallback. Add incremental sentence playback and barge-in behind a capability flag with a separate acceptance test. The legacy SignalR endpoint contains placeholder handlers and has no in-repo web client. Track live audio/video as scaffold parity, with any replacement protocol enabled only after a real client and OS permissions pass testing. [whisper.cpp](https://github.com/ggml-org/whisper.cpp)

**As built:** the browser converts a recording to 16 kHz mono WAV and posts it to `POST /api/voice/transcriptions`, so the server never decodes a media format. `cmd/host-bridge` runs `whisper-server` on demand. Audio is not stored. There are no `/api/whisper/*` routes.

### LLD-10 Jobs, CVs and notifications

**As built:** `internal/jobs` holds the rules without a database: matching, the Reed client, reading an imported file, the schedule and the Markdown report. `internal/jobrunner` runs a search, by hand or from a loop that looks once a minute. The tables are in migration 0009.

- **Sources:** Reed with the person's own key, encrypted with `secrets/data_key`, and a JSON file that the person imports. Indeed has no open interface, so its jobs come only through such a file. There are no script adapters.
- **Matching** uses rules, not a model, so a search takes no lease and works without Ollama. The CV is parsed by `doc-runner` and compared by its words. It never leaves the machine.
- **Schedule:** one run for each account and local date, by a unique key. A missed run is made up for 12 hours; after that it is listed as skipped. A failed run is tried three times.
- **Delivery:** a note in Dot, and a mail if the person wants one. The mail is claimed before it is sent, so it is sent at most once; if the connection breaks in between, it may be missing.
- **Not built:** Slack and Gmail. Both need an account and an app registration of the person. `/api/jobs/score` is unchanged.

The rest of this section is the plan.

Preserve manual source health/status, settings, existing Indeed JSON ingest and script adapters, CV upload/list/delete, result filtering/scoring and Markdown report. Preserve location/postcode/radius, recency, title, skills, exclusions, employment type, work mode, salary/day rate and contract duration criteria. Use the existing scoring outputs as fixtures: normalized posts, recommendation, reasons, risks and rejection summary. Reed needs fixture and opt-in live contract tests. Indeed uses user-provided exports or an approved feed through scoped ingestion; validate and atomically apply replace mode. Keep credential masks in settings responses and never import executable script paths as trusted configuration.

Add durable scheduling and report delivery as completion work. Use an IANA time zone and a unique occurrence per schedule and local date/time. During a repeated hour run once at the first occurrence. During a spring-forward gap use the first valid time that day. On startup, enqueue only the most recent missed occurrence within the configured catch-up window and show skipped runs in the UI. PostgreSQL claims and retries after restart. Store per-source errors for partial success and per-channel report delivery status. Slack and Gmail are explicit external adapters with user consent. Gmail alerts need a scoped read-only integration and synthetic fixtures. Slack delivery uses the outbox. If a delivery times out after a provider may have accepted it, show the outcome as unknown and follow provider idempotency support or require operator review. Mailpit is local capture for password resets and development notifications.

### LLD-11 Frontend, browser preferences and Tauri

**As built:** there are two pages on the same API and session. `/` is one embedded file without a build step, `internal/httpapi/ui.html`. `/app/` is a React, Vite and TypeScript PWA in `web/`, built in the gateway's Dockerfile and served by `internal/webui`. It has sign-in, chat and installing; [docs/pwa-plan.md](docs/pwa-plan.md) has the remaining steps and replaces the frontend part of this section. It uses a small store of its own instead of Zustand, and no Mermaid or KaTeX.

**Addresses:** the gateway is bound to loopback. Two opt-in overlays add others: `compose.https.yaml` publishes a TLS listener on the network with a local certificate, and `compose.tunnel.yaml` runs `cloudflared` on a network that it shares with the gateway only. `EXTRA_PUBLIC_URLS` adds them to the allowed hosts and origins, and makes new accounts need `SETUP_TOKEN`. `CF-Connecting-IP` is trusted only on the plain listener with the tunnel overlay, never on the TLS one.

Reuse the current React/TypeScript UI and Zustand stores where useful. Isolate the actively streaming message, batch paints per animation frame and defer heavier Markdown work until completed blocks or terminal. Retain Mermaid, KaTeX, tables, code, citations, copy/share, feedback, exports, branch switching, recent files, toolbar and themes. Render untrusted Markdown and diagrams with restrictive settings. Static PWA assets may be cached; API responses, documents and session data stay out of service-worker caches. Version the cache and delete obsolete caches on activation.

Tauri 2 opens the same gateway origin with a narrow navigation and permission allowlist. The existing scaffold spawns a .NET sidecar. Target Tauri checks readiness and guides startup of the Compose stack, while the user/operator owns Docker lifecycle. Closing the window does not stop a shared stack. For local builds validate icons, DMG/app launch, startup failure, already-running mode, microphone, downloads and PWA behavior separately. Signing, notarization and updates gate wider distribution, and the source scaffold has no verified implementation for them.

### LLD-12 Auth, Mailpit and operations

**As built:** `GET /api/inbox` lists mail to the exact address of the account, without its text. Reading or deleting one needs a recent confirmation of who is there, as other sensitive actions do, and is in the audit log. It exists only where `MAILPIT_URL` is set, which `compose.yaml` does. Mailpit keeps mail in memory, so a restart empties it. Someone who is signed out cannot open the inbox: for a password link they need another signed-in device or `compose.mailpit-ui.yaml`.

- Gate first admin setup using an expiring one-use secret and a PostgreSQL uniqueness invariant for setup completion. Sessions use a host-only HttpOnly cookie with SameSite policy, CSRF and Origin checks for writes, and bounded expiry. Verify Secure cookie behavior at the chosen loopback origin or use trusted local HTTPS when required. Separate scoped machine credentials for API clients and Indeed ingest. Database validation remains authoritative for session revocation.
- Preserve current user, register, sign-in/out, change password, forgot/reset, SMTP flow, in-app inbox/list/detail and readiness/start UX. Use a dedicated expiring single-use reset record and commit password update, session revocation and token consumption together. Store any reset link needed by the asynchronous mail worker in a short-lived protected outbox payload, then purge it upon completion or expiry. Mailpit stores reset messages locally behind auth or the explicit opt-in UI mapping. The in-app start action presents Compose status and documented startup when Mailpit is operator-managed.
- Expose liveness, readiness and dependency status separately. Readiness covers core PostgreSQL state, engine availability is visible by capability, and Redis failure is degraded. Sample model load, queue depth, cancellation-to-release delay, TTFT, prompt/decode duration, file size, DB pool and memory/swap pressure. Redact logs and avoid prompt, attachment, secret or CV contents. GPU counters are optional, with unavailable values shown as such.

### LLD-13 Compose, engine ownership and capacity

| Service | Startup and placement | Initial sizing to test |
|---|---|---|
| Gateway | ARM64 Compose, edge + data networks, sole loopback publish | 256 MiB cap, small DB pool, 1 active heavy inference per host |
| PostgreSQL 17 | ARM64 Compose, named volume, data network, health probe | 512 MiB cap, 64 MiB shared buffers, 2 MiB work_mem, 20–30 max connections, gateway pool 4–8 |
| Redis | Supported Redis 8.x ARM64 build pinned to its tested patch, internal service, no durability dependency | 192 MiB cap with 64 MiB key budget initially. Measure actual RSS and allocator overhead. |
| Mailpit | ARM64 Compose, internal SMTP :1025, admin inbox UI/API :8025, optional opt-in host UI :18025 | 128 MiB cap, bounded message retention, dedicated volume if history is retained |
| Document runner | Always on, own Unix socket, no network, mounts or secrets | 256 MiB cap, 1 CPU, one document at a time, 20 s per document |
| Workspace runner | On-demand profile, shared Unix socket, exact workspace mount | Start at 256–512 MiB, cap CPU and process count, measure with approved project builds |
| Native engines | Ollama resident, voice/image lazy, managed adapter or operator-managed Ollama | Begin with one model, one parallel request, ~4K context and 10–30 minute keep-alive under test |

Use explicit service resource settings, ARM64 image digests, volumes, health checks and file-backed local secrets. Keep public runtime config free of secrets. Separate migration jobs from database health. File-backed Compose secrets are local files with OS-level protection. The native adapter exposes fixed health, warm, stream and managed lifecycle operations. Keep engine APIs loopback, approve only declared engine identifiers, authenticate container-side requests and keep arbitrary process execution, command configuration and Docker controls out of the native adapter. For externally managed Ollama, provide status and operator guidance. The app can stop only instances it owns. Reconcile engine state after gateway restart before scheduling new work. Phase 0 tests actual teardown, direct native clients, sleep/wake and collision when legacy and new app share Ollama.

**Initial Ollama LaunchAgent Environment (Validated in Phase 0):**

| Variable | Initial Value | Purpose |
|---|---|---|
| `OLLAMA_HOST` | `127.0.0.1:11434` | Loopback-only; verify reachability and zero LAN exposure in Phase 0 |
| `OLLAMA_CONTEXT_LENGTH` | `4096` (test `8192` if memory gate passes) | Single pinned global context; never override `num_ctx` per request |
| `OLLAMA_NUM_PARALLEL` | `1` | Avoids multiplying KV-cache RAM |
| `OLLAMA_MAX_LOADED_MODELS` | `1` | Prevents two large models competing in 16 GiB |
| `OLLAMA_KEEP_ALIVE` | `10m`–`30m` | Eliminates frequent cold-start reloads |
| `OLLAMA_FLASH_ATTENTION` | `1` | Enables quantized KV cache on supported GGUF backends |
| `OLLAMA_KV_CACHE_TYPE` | `q8_0` | Reduces KV-cache RAM on GGUF backends |

**Reference Hardened `compose.yaml` Skeleton:**

```yaml
name: eminentai-local

x-logging: &default-logging
  driver: json-file
  options:
    max-size: "10m"
    max-file: "3"

services:
  gateway:
    build: { context: ., dockerfile: cmd/gateway/Dockerfile }
    ports: ["127.0.0.1:5210:8080"]
    environment:
      APP_ADDR: ":8080"
      GOMEMLIMIT: "192MiB"
      OLLAMA_BASE_URL: "http://host.docker.internal:11434"
      HOST_BRIDGE_URL: "http://host.docker.internal:5211"
      WORKSPACE_RUNNER_SOCK: "/run/eai-ipc/runner.sock"
      POSTGRES_HOST: "postgres"
      REDIS_ADDR: "redis:6379"
      SMTP_HOST: "mailpit"
      SMTP_PORT: "1025"
    secrets: [bridge_token, mcp_token, data_key, pg_password, redis_password]
    volumes:
      - eai-files:/data/files
      - eai-ipc:/run/eai-ipc
    networks: [edge, data]
    read_only: true
    tmpfs: ["/tmp:size=32m"]
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    mem_limit: 256m
    depends_on:
      postgres: { condition: service_healthy }
      redis: { condition: service_healthy }
    logging: *default-logging

  postgres:
    image: postgres:17-alpine # pin exact ARM64 digest in Phase 0
    environment:
      POSTGRES_DB: "eminentai"
      POSTGRES_USER: "eai_app"
      POSTGRES_PASSWORD_FILE: "/run/secrets/pg_password"
      POSTGRES_INITDB_ARGS: "--auth-host=scram-sha-256 --data-checksums"
    command: ["postgres", "-c", "shared_buffers=64MB", "-c", "work_mem=2MB", "-c", "max_connections=25"]
    secrets: [pg_password]
    volumes: [eai-pgdata:/var/lib/postgresql/data]
    networks: [data]
    mem_limit: 512m
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U eai_app -d eminentai"]
      interval: 10s
      timeout: 3s
      retries: 5
    logging: *default-logging

  redis:
    image: redis:7-alpine # pin exact ARM64 digest in Phase 0
    command: ["sh", "-c", "exec redis-server --maxmemory 64mb --maxmemory-policy allkeys-lru --requirepass \"$(cat /run/secrets/redis_password)\""]
    secrets: [redis_password]
    networks: [data]
    mem_limit: 192m
    healthcheck:
      test: ["CMD-SHELL", "REDISCLI_AUTH=\"$(cat /run/secrets/redis_password)\" redis-cli ping | grep -q PONG"]
      interval: 10s
      timeout: 3s
      retries: 5
    logging: *default-logging

  mailpit:
    image: axllent/mailpit:v1.21.8 # pin exact ARM64 digest in Phase 0
    networks: [data]
    mem_limit: 128m
    logging: *default-logging

  workspace-runner:
    profiles: [workspace]
    build: { context: ., dockerfile: cmd/workspace-runner/Dockerfile }
    network_mode: "none"
    volumes:
      - eai-ipc:/run/eai-ipc
      - type: bind
        source: ${WORKSPACE_ROOT:?set WORKSPACE_ROOT in .env}
        target: ${WORKSPACE_ROOT}
    read_only: true
    tmpfs: ["/tmp:size=256m"]
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    mem_limit: 512m
    pids_limit: 256
    logging: *default-logging

  mcp-runner:
    profiles: [mcp]
    build: { context: ., dockerfile: cmd/mcp-runner/Dockerfile }
    secrets: [mcp_token]
    networks: [edge]
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    mem_limit: 384m
    pids_limit: 256
    logging: *default-logging

networks:
  edge: {}
  data: { internal: true }

volumes:
  eai-pgdata: {}
  eai-files: {}
  eai-ipc: {}

secrets:
  bridge_token: { file: ./secrets/bridge_token }
  mcp_token: { file: ./secrets/mcp_token }
  data_key: { file: ./secrets/data_key }
  pg_password: { file: ./secrets/pg_password }
  redis_password: { file: ./secrets/redis_password }
```

### LLD-14 API and event contract

| Target surface | Routes and migration |
|---|---|
| Health, models, engine lifecycle | `GET /api/health`, `GET /api/observability`, `GET /api/models`, `GET /api/models/search`, `POST /api/models/{warm,pull}`, `GET /api/engines`, `POST /api/engines/{name}/{start,stop}`. Retain aliases through the updated frontend adapter or a maintained compatibility handler. |
| Conversations and generations | `GET/POST /api/conversations`, `GET/PATCH/DELETE /api/conversations/{id}`, `POST /api/branches/{id}/{messages,fork}`, `POST /api/messages/{id}/regenerate`, `GET /api/generations/{id}/{events,snapshot}`, `POST /api/generations/{id}/cancel`, `PUT /api/messages/{id}/feedback`. Smart and manual routes share semantics. |
| Plans and agents | `POST /api/plan`, `POST /api/agent/runs`, `GET /api/agent/runs/{id}`, `GET /api/agent/runs/{id}/events`, `POST /api/agent/runs/{id}/{cancel,approvals/{stepId}}`. |
| Files, images and voice | `GET/POST /api/files`, `GET /api/files/{id}`, `POST /api/images`, `POST /api/transcribe`, `GET /api/whisper/health`, `POST /api/whisper/start`. Preserve authenticated legacy image references via imported ID mapping. |
| Auth and mail | `GET /api/auth/me`, `POST /api/auth/{register,login,logout,change-password,forgot-password,reset-password}`, admin-only `GET /api/mail/{status,messages}` and `GET /api/mail/messages/{id}`. |
| Connectors and settings | `GET/POST /api/connectors`, `PATCH/DELETE /api/connectors/{id}`, separate credential update, `GET/PATCH /api/settings`. Use revision preconditions for edits. |
| Jobs and CVs | Preserve legacy route shapes for source health, search/results, criteria GET/POST, Indeed ingestion/scripts and multipart CV endpoints through adapter or aliases. Canonical durable resource is `/api/jobs/runs/{id}` with a stable status and report reference. |

Start responses include a stable resource ID and event URL. SSE envelope carries version, type, resource ID, ordered sequence and event-specific data. Events include `queued`, `route`, `token`, `thinking`, `tool_step`, `approval_required`, `progress`, `snapshot`, `done`, `cancelled`, `error`. Keep routing, tool and infographic progress payloads from the React adapter's perspective. Use consistent HTTP status and machine-readable errors for invalid requests, stale revisions, overload and expired credentials. Existing browser/external route contract inventory appears in Section 6.

## 4. Numbered sequences

### SD-01 Warm streamed chat

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant PG as PostgreSQL
  participant Ollama
  UI->>Go: Start turn with branch revision and idempotency key
  Go->>PG: Commit user message and generation
  Go-->>UI: Accepted with generation ID
  UI->>Go: Subscribe to SSE
  Go->>PG: Read bounded branch and effective settings
  Go->>Ollama: Acquire lane and stream using resident model
  Ollama-->>Go: NDJSON answer deltas
  Go-->>UI: Replay ring then live deltas
  Go->>PG: Commit final answer and advance branch
  Go-->>UI: Done with revision and usage
```

### SD-02 Open, check readiness and warm

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant Native as Native adapter
  participant Ollama
  UI->>Go: Open UI and request engine status
  Go->>Native: Read managed engine health
  Native->>Ollama: Read loaded models and context
  Go-->>UI: Show ready, cold or setup required
  opt Warm enabled and lane idle
    Go->>Native: Warm default profile
    Native->>Ollama: Request empty warm-up and keep-alive
    Native-->>Go: Confirm model readiness
  end
```

### SD-03 Reconnect, stop and recover

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant PG as PostgreSQL
  participant Engine
  alt Subscriber reconnects
    UI->>Go: Subscribe with last event ID
    alt Ring contains a contiguous replay
      Go-->>UI: Replay after cursor then attach live
    else Cursor expired or gateway restarted
      Go->>PG: Read committed snapshot
      Go-->>UI: Replace partial and report current state
    end
  else User presses Stop
    UI->>Go: Cancel generation
    Go->>PG: Persist cancel request unless already terminal
    Go->>Engine: Cancel upstream
    Engine-->>Go: Confirm safe release or report unavailable
    Go->>PG: Save partial and terminal outcome
    Go-->>UI: Terminal snapshot
  end
```

### SD-04 Regenerate and fork

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant PG as PostgreSQL
  participant Ollama
  UI->>Go: Regenerate selected answer
  Go->>PG: Reserve branch and read the selected answer parent path
  Go->>Ollama: Stream replacement from that path
  Go->>PG: Commit sibling answer and update branch revision
  Go-->>UI: Replacement and navigable alternatives
  UI->>Go: Fork at selected immutable message
  Go->>PG: Create branch pointing at selected message
  Go-->>UI: New branch with shared history
```

### SD-05 Attach a file or image

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant Parser as Isolated parser
  participant PG as PostgreSQL and artifact volume
  participant Ollama
  UI->>Go: Upload approved file within size limits
  Go->>Parser: Validate and extract the text, up to 1 MB
  Parser-->>Go: Text with page marks
  Go->>PG: Publish owned artifact and metadata
  Go-->>UI: Attachment ID and preview state
  UI->>Go: Send turn with attachment IDs
  Go->>Go: Pick the passages that match the question, unless everything fits
  Go->>Ollama: Stream with whole files, passages or vision input
```

### SD-06 Plan and promote

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant Ollama
  participant PG as PostgreSQL
  UI->>Go: Request plan in Plan mode
  Go->>Ollama: Generate structured plan in model lane
  Go->>PG: Save validated plan revision
  Go-->>UI: Show editable plan
  UI->>Go: Submit reviewed revision for agent execution
  Go->>PG: Persist run bound to that revision
  Go-->>UI: Return run and event URL
```

### SD-07 Authorize and execute an agent step

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant PG as PostgreSQL
  participant Runner
  Go->>PG: Save proposed action and normalized scope
  alt Policy requires approval
    Go-->>UI: Ask for decision and release inference slot
    UI->>Go: Decide on the exact step
    Go->>PG: Consume valid decision once
  end
  alt Verified and allowed
    Go->>Runner: Dispatch scoped action with deadline
    Runner-->>Go: Bounded result
    Go->>PG: Persist outcome and next state
  else Denied, expired or changed
    Go->>PG: Record decision without dispatch
  end
```

### SD-08 Invoke an MCP connector

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant MCP as Isolated MCP adapter
  participant Target as Selected connector
  UI->>Go: Enable trusted connector and policy
  Go->>MCP: Initialize pinned connector and discover tools
  MCP->>Target: Negotiate approved transport
  Target-->>MCP: Capabilities
  MCP-->>Go: Validated tool schemas
  Go->>MCP: Forward approved scoped call
  MCP->>Target: Invoke with connector-specific authorization
  Target-->>Go: Return bounded result through adapter
```

### SD-09 Generate an infographic

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant Ollama
  participant Image as Native image adapter
  participant PG as PostgreSQL and artifact volume
  UI->>Go: Submit infographic brief and reference
  Go->>Ollama: Optionally analyze reference and format brief
  Go->>Ollama: Release model if memory policy requires it
  Go->>Image: Submit validated job in exclusive lane
  Image-->>Go: Progress and terminal result
  Go-->>UI: Show progress and preview when available
  Go->>PG: Commit completed image and owning message
  Go-->>UI: Gallery item and download link
```

### SD-10 Dictation and voice reply

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant Whisper
  participant Ollama
  participant TTS as Local speech voice
  UI->>Go: Upload completed microphone recording
  Go->>Whisper: Transcribe bounded audio
  Whisper-->>Go: Transcript
  Go-->>UI: Transcript for edit or voice send
  UI->>Go: Submit active conversation turn
  Go->>Ollama: Run normal chat
  Go-->>UI: Answer deltas
  UI->>TTS: Play answer or completed sentences when enabled
  opt Barge-in enabled
    UI->>TTS: Stop queued playback
    UI->>Go: Stop active generation
  end
```

### SD-11 Pull or switch models

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant Native as Native adapter
  participant Ollama
  UI->>Go: Select installed model or request explicit pull
  Go->>Native: Check capability, disk and memory admission
  opt Model download approved
    Native->>Ollama: Start registry pull
    Ollama-->>Go: Relay pull progress through adapter
  end
  Go-->>UI: Show installed catalog and expected switch cost
  UI->>Go: Start turn with selected profile
  Go->>Ollama: Switch in the model lane and report load
```

### SD-12 Account setup, sign-in and Mailpit reset

**As built, beyond the diagram:** an account can add a second step: authenticator codes (TOTP), passkeys and recovery codes. A correct password then returns `202` with a short-lived ticket instead of a session. A passkey can also sign in alone, because it always checks the fingerprint, face or PIN. Changing any of these needs a recent password. A password reset does not remove the second step.

```mermaid
sequenceDiagram
  autonumber
  participant UI
  participant Go
  participant PG as PostgreSQL
  participant Mailpit
  UI->>Go: Register first admin with setup credential
  Go->>PG: Consume setup credential and create user
  UI->>Go: Sign in
  Go->>PG: Verify password and issue expiring session
  Go-->>UI: Set session cookie
  UI->>Go: Submit password reset request
  Go->>PG: Save reset token verifier and outbox item
  Go-->>UI: Generic acknowledgement
  Go->>Mailpit: Deliver local reset message
  UI->>Go: Follow reset link and submit new password
  Go->>PG: Consume reset token and revoke sessions
```

### SD-13 Scheduled job search and digest

```mermaid
sequenceDiagram
  autonumber
  participant Tick as Scheduler
  participant PG as PostgreSQL
  participant Worker
  participant Sources as Configured job sources
  participant Notify as Optional notification channel
  Tick->>PG: Record unique eligible local occurrence
  Worker->>PG: Claim pending run with lease
  Worker->>Sources: Fetch through approved adapters
  Sources-->>Worker: Normalize with per-source status
  Worker->>PG: Commit report, results and delivery outbox
  Worker->>Notify: Deliver approved report
  Worker->>PG: Persist delivered, retry or unknown status
```

### SD-14 Import, verify and cut over

```mermaid
sequenceDiagram
  autonumber
  participant Operator
  participant Legacy as Legacy SQLite and files
  participant Import as Importer
  participant New as New app staging
  Operator->>Legacy: Quiesce writes and snapshot
  Operator->>Import: Reconcile dry-run report
  Import->>Legacy: Read stable snapshot and browser export
  Import->>New: Import IDs, ownership, branch mapping and file checksums
  Import-->>Operator: Report counts, gaps and verification failures
  Operator->>New: Verify smoke checks and switch origin
  Note over Operator,New: Rollback preserves new data separately if writes have started
```

### SD-15 Launch the Tauri desktop app

```mermaid
sequenceDiagram
  autonumber
  participant User
  participant Tauri
  participant Go as Loopback gateway
  User->>Tauri: Open EminentAI Desktop
  Tauri->>Go: Probe configured local readiness
  alt Gateway reachable
    Tauri->>Go: Load existing same-origin React UI
  else Gateway unavailable
    Tauri-->>User: Show local stack startup guidance and retry
  end
  User->>Tauri: Close window
  Tauri-->>User: Exit desktop shell
```

## 5. Technology, cost and maintenance

### 5.1 Stack and trade-offs

| Layer | Choice | Advantages | Disadvantages and alternatives |
|---|---|---|---|
| API/backend | Go 1.27, supported patch pinned at Phase 0, `net/http`, context, pgx/v5, sqlc, versioned SQL migrations | Simple long-lived streams, cancellation, small dependency surface and ordinary ARM64 builds. Conventional SQL and test tooling. | Go GC and blocking/lifetime discipline still matter. Rewrite of C# behavior has the largest migration risk. Rust with Axum/Tokio offers compiler-enforced ownership and fine-grained allocation control, with a steeper learning curve, more involved async state, and little expected influence on Ollama decode time. Keeping ASP.NET Core reduces rewrite risk and supplies the Phase 0 comparison and fallback. Native AOT would first need library/trimming validation. [Go release policy](https://go.dev/doc/devel/release) · [Go HTTP](https://pkg.go.dev/net/http) · [Axum SSE](https://docs.rs/axum/latest/axum/response/struct.Sse.html) |
| Agent framework and MCP | Eino candidate for Plan/Agent, official MCP Go SDK, app-owned Ollama adapter | Typed workflow and interrupt/checkpoint support could reduce orchestration code. The SDK handles transport negotiation. | Validate restart and approval semantics first. The app retains its state and policy model. See the [framework comparison](#55-go-agent-framework-and-mcp-sdk). |
| Database | PostgreSQL 17, pinned supported patch | Concurrency, transactions, durable leases, indexed search and flexible JSON settings. Fits a local install with bounded connections and memory. | Operate a server and backup/restore it. SQLite has the lowest ops overhead and remains the import source. PostgreSQL meets the requested deployment and queue semantics. [PostgreSQL versioning](https://www.postgresql.org/support/versioning/) |
| Messaging | Redis 8.x in Docker for transient use, PostgreSQL durable work queue | Simple TTL cache and rate limits with measured memory cap. App remains correct if Redis restarts. | Another service and a release-specific license choice. Redis Streams supports consumer groups but needs explicit retention, pending recovery and duplicate handling. Kafka adds a separate broker and KRaft/JVM operations and is useful for sustained, high-volume multi-consumer event retention. The local workload has no such requirement. [Redis licenses](https://redis.io/legal/licenses/) · [Redis Streams](https://redis.io/docs/latest/develop/data-types/streams/) · [Kafka quickstart](https://kafka.apache.org/quickstart/) |
| UI and desktop | Reuse React 19/Vite and Tauri 2 | Familiar UI and shared web/PWA/desktop contracts. A macOS webview avoids a second full browser runtime in desktop packaging. | Webview feature and microphone behavior differ from browsers. Validate the desktop separately. Electron would offer a more uniform Chromium surface with a larger distribution/runtime footprint. |
| Local mail | Mailpit SMTP and inbox in Docker | Preserves local password-reset viewing and development notifications. | Inbox holds sensitive reset links. Enforce access and retention. External SMTP delivers real mail but adds credentials and an external data boundary. [Mailpit configuration](https://mailpit.axllent.org/docs/configuration/) |
| Inference and media | Native Ollama, native whisper.cpp, benchmark a native image adapter | Metal access and explicit run placement. Native model data can survive Compose upgrades. | Additional lifecycle and adapter compatibility work. Docker CPU inference is useful for functional tests. Docker Model Runner could merit a later capability study. |
| Transport | HTTP JSON + SSE, multipart voice and files | Simple browser compatibility and HTTP fallback. WebSocket only where real bidirectional streaming is needed and supported. | SSE requires replay/slow-client handling. A WebSocket-only API would add custom recovery and session handling to one-way chat. |

### 5.2 M2 unified-memory planning envelope

All numbers here are **planning estimates**. Count the Docker VM once, including its containers. Use Activity Monitor memory pressure and swap deltas together with Docker stats and native engine residency. Measure cold and warm workloads with typical browser tabs open.

| Area | Initial envelope |
|---|---|
| macOS, browser and ordinary apps | ~4.5–6 GiB of observed working-set budget |
| Docker Desktop | Start at a 3 GiB VM cap and 3–4 vCPUs. Roll up gateway, PG, Redis, Mailpit, runner, VM overhead and filesystem cache. Run builds outside performance samples. |
| Native text or vision | Target ≤5 GiB incremental active footprint for the default context/profile, with GPU offload verified. Floor and peak depend on backend, context and attachment size. |
| Native images | Separate footprint test with chat model released. Allow only a measured peak that leaves the same headroom while Docker stays available. |
| Native speech | Lazy start and measure CPU/Metal mode. Serialize GPU-heavy transcription with model work when it materially affects latency or pressure. |
| Reserve | Aim for ~2 GiB planning headroom and green/stable pressure after a mixed workload. If the upper estimates collide, use a lower model/context or lighter operating profile. |

Never add the parked model file's disk size to RSS or infer decode throughput from advertised bandwidth alone. Track resident CPU+GPU memory with care to avoid double-counting shared pages. The default context might be insufficient for large agent jobs. Limit input, surface the constraint and choose a measured quality profile when needed.

### 5.3 Financial and disk cost

| Item | Planning estimate |
|---|---|
| Hosting and software | £0 additional hosting for the local stack. Core components can run locally without paid inference. Confirm package, model and connector terms for the selected artifacts. |
| Docker Desktop | £0 if eligible under Docker's personal or qualifying small-business terms. Small-business eligibility is fewer than 250 employees and less than US$10 million annual revenue. Paid tiers may apply to other commercial use or government use. Use current pricing and applicable taxes when budgeting. [Docker Desktop license](https://docs.docker.com/subscription-billing/desktop-license) · [Docker pricing](https://www.docker.com/pricing/) |
| Electricity | Illustrative £0.54/month at 35 W average incremental draw, 2 hours/day, 30 days and £0.26/kWh. Substitute a measured draw and your tariff. |
| Disk | Reserve 30–50 GiB free for model candidates, Docker layers/VM growth, audio and image artifacts, legacy snapshot and a second copy for restore testing. Budget backups separately when data grows. |
| Optional services | Search, external notifications, registries and broader signed desktop distribution can carry provider/account charges. Keep them disabled until explicitly configured. |

### 5.4 Maintenance and failure recovery

- Pin exact tested runtime, model and image artifacts. Apply compatible patches monthly, urgent security fixes as required, and benchmark before changing Ollama, models, context or Docker memory defaults.
- Automate a daily consistent PostgreSQL logical export and referenced-file manifest with checksums. Quiesce writes or use a coordinated snapshot. Retain seven daily and four weekly backups initially. Protect credentials separately, and test scratch restore quarterly. Draft local recovery objectives are 24 hours of data exposure and two hours to restore, subject to a measured drill.
- Run monthly dependency and container scans and quarterly quality regression against fixed fixtures. Track model license and artifact changes. Keep logs bounded and avoid logging source content or settings secrets.
- For slow TTFT compare queue wait, Ollama load and prefill, first upstream delta and client paint. For memory spikes compare swap delta and active engine state. For Redis errors verify degraded operation. For PG errors stop accepting state changes. For stalled image/voice recovery stop only a managed process and recheck lane ownership.
- Keep `doctor` checks for port collisions, native reachability, model residency, disk, migrations, Mailpit status and a timed local turn. Compose carries no at-start model downloads or updates.

| Symptom | Diagnostic Check | Likely Fix |
|---|---|---|
| Every turn has slow TTFT | `ollama ps`; compare queue wait vs. `load_duration` | Model reloading: verify `OLLAMA_KEEP_ALIVE` and confirm no per-request `num_ctx` override |
| TTFT degrades linearly on long chats | Inspect `prompt_eval_duration` across turns | Prefix cache invalidated: run Go byte-stability unit test on system preamble & tool order |
| Decode speed drops mid-answer | Activity Monitor memory pressure / swap delta | Stop unrelated containers; reduce `OLLAMA_CONTEXT_LENGTH` or switch to lighter profile |
| Gateway fails `/api/health` readiness | `docker compose ps` & `docker compose logs gateway` | Verify `postgres` healthcheck and `/run/secrets/*` files; Redis errors degrade rather than fail |
| Image generation fails or OOMs | Image adapter log & `ollama ps` | Confirm chat model released before exclusive image lane; test lower-footprint candidate |
| Agent cannot access workspace | `bash host/workspace.sh check`: was the folder moved, or does macOS refuse Docker? | `bash host/workspace.sh` to choose it again, then `./.start.sh`; allow Docker under Privacy & Security → Files and Folders |



### 5.5 Go agent framework and MCP SDK

| Option | Fit and cost |
|---|---|
| In-process Go state machine | Small dependency surface and direct mapping between durable run states and execution rights. Requires implementing transitions, resume and telemetry. Use for the Phase 4 reference slice. |
| CloudWeGo Eino | Preferred framework candidate for Plan/Agent. Typed graphs, callbacks and checkpoint/interrupt support can reduce orchestration code. Requires a versioned checkpoint adapter, stream/tool-call compatibility tests, and an upgrade strategy for in-flight runs. [Eino overview](https://github.com/cloudwego/cloudwego.github.io/blob/main/content/en/docs/eino/overview/_index.md) · [Eino graph options](https://github.com/cloudwego/eino/blob/main/compose/graph_call_options.go) |
| Google ADK for Go | Candidate if hierarchical agents, session tooling and evaluation become central. Assess native Ollama adapter behavior and checkpoint fit if those requirements appear. [Google ADK](https://github.com/google/adk-go) |
| Genkit Go or LangChainGo | Useful comparison for flows and provider abstractions. Each adds compatibility and lifecycle work for native Ollama; choose only after a measured reduction in the app's orchestration code. [Genkit](https://github.com/genkit-ai/genkit) · [LangChainGo](https://github.com/tmc/langchaingo) |
| Official MCP Go SDK | Use as protocol client for trusted stdio, Streamable HTTP and separately tested legacy SSE compatibility. App-owned policy and credential isolation apply above the transport. Pin the SDK and negotiated protocol compatibility. [MCP Go SDK transport guide](https://github.com/modelcontextprotocol/go-sdk/blob/main/docs/protocol.md) |

Ordinary chat stays on the direct Go-to-Ollama path. For Plan/Agent, run the Eino spike against the same app-owned Ollama adapter and state transitions. Adopt it when a PostgreSQL checkpoint and an approval interruption demonstrably survive a crash without replaying a committed mutation or holding a GPU slot. Verify preservation of tool calls, model options, event ordering, cancel, and versioned restore. Keep the Go reference state machine as the fallback. Callbacks may report progress and metrics, while the app's policy gate and runner enforce authority independently of the framework.

```mermaid
flowchart LR
  A["User goal and validated input"] --> C["Owned context and source references"]
  C --> M["Ollama adapter and admission"]
  M --> O["Validate output and tool payload"]
  O -->|"Answer"| V["Verify source references and publish"]
  O -->|"Proposed action"| P["Authorize and possibly pause for approval"]
  P -->|"Allowed exact action"| E["Dispatch to scoped runner"]
  E -->|"Bounded result"| C
```

### 5.6 AI output review, privacy and auditability

| Risk | Design and acceptance evidence |
|---|---|
| Untrusted model outputs or retrieved content | Use schema validation, size limits and typed actions. Keep tool output provenance. After external content enters an agent run, require a fresh user decision for a subsequent write, command or external send, even if a remembered rule would normally suffice. Prompt formatting and pattern detection are supporting signals. |
| Unsafe output and unsupported claims | Validate source IDs against retrieved evidence and link only known valid references. A valid citation ID proves provenance, while support for an individual claim needs evidence review. For actionable or sourced answers, distinguish streamed draft text from the terminal validated result. Use failure fixtures for missing files, conflicting evidence and unanswerable requests. |
| Planning errors and repeated tool calls | Use schema-constrained output where supported and a bounded validation/repair attempt. Prefer ordinary deterministic Go for CV scoring and settings lookups. Cap per-run steps, input/output tokens, wall time, repeat tool requests, queued work and output bytes. Keep the shipped 1–50 user-visible step range. |
| Model, dependency and parser trust | Pin model/engine/package artifacts and record source and license. Use scoped parsing containers and source checksums. Update after compatibility tests and dependency scans. |
| Audit and data lifecycle | Record redacted ownership, resource ID, model digest, prompt/policy revision, decision and outcome in PostgreSQL `audit_events`. Restrict runtime writes to append operations and define operator retention. Verify deletion for live rows, cache and unreferenced blobs, and document expiration of protected backup copies. |
| Failure to abstain | Evaluate tool calls and citations on frozen fixtures. Initial Phase 3–4 proposals are zero policy-violating dispatches and all cited IDs drawn from retrieved evidence on the fixture set, plus a ≥95% abstention target on a labelled unanswerable subset. Report sample size and observed failures. |

Use OWASP and NIST AI RMF as review inputs. Assess legal obligations separately for the deployment and role. Local deployment, data minimization and audit features provide evidence for that assessment. [OWASP LLM risk taxonomy](https://genai.owasp.org/llm-top-10/) · [NIST AI RMF](https://www.nist.gov/itl/ai-risk-management-framework) · [ICO right to erasure](https://ico.org.uk/for-organisations/uk-gdpr-guidance-and-resources/individual-rights/individual-rights/right-to-erasure/) · [EU AI Act scope and obligations](https://digital-strategy.ec.europa.eu/en/faqs/navigating-ai-act)

**OWASP LLM Top 10 (2025) & Agentic AI Security Mapping:**

| Risk ID | Threat Class | Programmatic Go Control |
|---|---|---|
| **LLM01 / ASI01** | Prompt Injection & Agent Goal Hijack | Delimited untrusted data blocks + **taint tracking** (external reads force fresh HITL approval on all subsequent write/shell/send tools, overriding remembered rules). |
| **LLM02 / ASI06** | Sensitive Data Disclosure & Memory Leakage | 12 RE2 PII/secret redaction rules (`internal/redact`) on logs and outbound calls; AES-256-GCM secrets at rest; zero secrets injected into prompts. |
| **LLM03 / LLM04** | Supply Chain & Parser Poisoning | Pinned ARM64 digests, model SHA-256 digests, `go.sum`, `govulncheck`, and isolated PDF/DOCX parsing in `doc-runner` (`network_mode: none`, no workspace mount, no secrets). |
| **LLM05** | Improper Output Handling | Treat LLM output as untrusted input: strict JSON Schema validation, zero shell string interpolation, sanitized Markdown/Mermaid rendering. |
| **LLM06 / ASI02** | Excessive Agency & Unsafe Tool Execution | `workspace-runner` with `network_mode: none`, read-only rootfs, `cap_drop: ALL`, symlink-resolved workspace containment, and exact `(run_id, step_id, action_digest, workspace_revision, expiry)` approvals. |
| **LLM09** | Misinformation & Hallucination | Deterministic retrieval first, JSON Schema constrained decoding (max 1 repair retry), `[src:...]` provenance verification, explicit abstention protocol, and frozen `eval_hallucination.jsonl` CI gate. |
| **LLM10 / ASI08** | Unbounded Consumption & Loops | Hard step budget (1–50), token budget, wall-clock cap, 3× identical-tool-call loop halt, bounded admission queue, and rate limits. |

## 6. Legacy feature and option audit

**Assessment.** The previous 49-row matrix covered the main application but was incomplete as a parity checklist. This audit uses the source at `a4aef6b` and distinguishes observed implementation from operational verification. **Implemented** means there is a code path. **Partial** means the path exists with material limitations. **Scaffold** identifies a UI, config or API contract without its advertised end-to-end behavior. **New** is planned target functionality. Phase numbers are release gates in Section 7.

### 6.1 Feature matrix

| ID | Legacy surface and options | Source status and target acceptance | Phase |
|---|---|---|---|
| F01 | Manual Chat and persisted stream | Implemented. Compare ordered deltas, historical turns, resume/reload and final persistence. | 1–2 |
| F02 | Stop, regenerate and navigate alternatives | Partial. Preserve Stop and alternative navigation, persist the interrupted partial, and prove the replaced sibling does not leak into new context. | 1–2 |
| F03 | Fork and select branches | Partial. Preserve selected branch and attachments through list, detail, reload and fork. | 2 |
| F04 | Create/select, auto-title, rename and delete threads | Implemented. Inspect default title, async rename race and deletion cascade. | 2 |
| F05 | Archive/unarchive and Library | Partial, archive IDs live in browser storage. Preserve active/archived views, title filter, today/week/month/three months/six months/year and individual year filters. | 2, 7 |
| F06 | Smart Auto enable/disable, route badges, General/Code/Architecture/Vision/Infographic | Partial. Preserve follow-up context, overrides and visible labels. Audit classification mistakes using real legacy prompt fixtures. | 3 |
| F07 | Local model picker, per-thread defaults, installed catalog, tier labels, refresh and capability filters | Implemented. Preserve capability-aware selection and the legacy model matrix as metadata. | 3, 6 |
| F08 | Thinking display and user control | New relative to the legacy silent reasoning path. Do not conflate reasoning, tool deltas and answer deltas. | 3 |
| F09 | Attachments, recent files, visual analysis/reference images | Partial. Preserve image/document input, removal, recent list, size/type feedback and authorized reuse. Extend PDF/DOCX extraction only with tested limits. | 3, 5 |
| F10 | Chat Markdown, Mermaid, KaTeX, tables, code, sources and syntax presentation | Implemented. Compare sample outputs and keyboard/accessible loading states. | 2, 4 |
| F11 | Copy, like/dislike, share and PDF/Markdown/DOCX/TXT export | Implemented client-side. Inspect native-share and fallback paths; durable feedback is new. | 2 |
| F12 | Plan mode, editable numbered titles, Markdown download and promotion | Implemented. Preserve goal, detail, edited titles, export and exact promoted revision. | 4 |
| F13 | Agent run step log, history/detail, errors, bounded step budget, cancel and approvals | Implemented. Preserve visible status transitions and terminal states. Test retries and stale/duplicate decisions. | 4 |
| F14 | Agent workspace picker, connector selection and remembered decisions | Partial. The folder picker and remembered folder permissions are built. Preserve explicit workspace and per-run connector picks. Validate remembered scope by action and connector. Use mounted-project access and document host-shell differences. | 4 |
| F15 | Built-in Filesystem | Implemented. Inventory includes `read_file`, `list_directory`, `list_tree`, `write_file`, `replace_in_file`, `create_directory`, `move_path`, `delete_path`, `create_zip`, `search_files`, `search_content`. Gate write operations and preserve approvals. | 4 |
| F16 | Built-in Shell, Web Search/Fetch and Image tool | Partial. Preserve approved local development commands, explicitly enabled search/fetch and image tools behind their adapters. | 4–5 |
| F17 | MCP custom connectors, register/list/delete, suggested catalog and enable/disable | Partial. Retain role filtering (all, developer, engineering manager, product manager), local stdio and status. Validate connector registration, edit, effective policy and missing prerequisites. | 4 |
| F18 | MCP stdio/SSE/HTTP and Read-only/Read + write/Blocked profiles | Partial. Source host is stdio-only; settings expose more transports. Document transport compatibility, hard-deny writes for Read-only, review write permissions, and keep Blocked a hard deny. | 4 |
| F19 | Infographic brief, progress panel, image preview/reference, gallery/download | Partial and runtime-dependent. Preserve preview and downloadable generated-image links, connect progress/cancel, prove auth and retention. | 5 |
| F20 | Microphone capture, Whisper start/health, transcription, voice mode/read-aloud | Implemented path. Test dictation, permission denial, no local voice, text fallback and temporary-audio cleanup. | 5 |
| F21 | SignalR streaming/audio-video route | Scaffold. Keep a tracked capability entry and document the legacy contract gap. Continuous voice/video is a separately gated feature; microphone and spoken reply are required parity. | 5 |
| F22 | Ollama running/stopped, refresh, installation guide, registry search and pull progress | Implemented path. Test native ownership and progress/cancel; show start/stop for app-managed engines and clear operator guidance for externally managed ones. | 6 |
| F23 | Observability and health | Partial. Preserve service, CPU, memory, GPU/model and source displays with sampled signals and correct unavailable state. Add queue and latency telemetry. | 6 |
| F24 | Job results, manual search, report copying, filters, matcher reasons/risks, rejects and source views | Implemented with in-memory recent runs. Preserve behaviors and persist history/report status in PostgreSQL. | 6 |
| F25 | Reed, Indeed direct ingest and two script actions | Partial. Reed's leading slash drops the configured `/api/` base path. Preserve adapter config, JSON shape and source status, test scoped credentials and use controlled scripts or approved feed import. | 6 |
| F26 | CV list, upload/delete and keyword matching | Partial. UI accepts PDF/DOCX/TXT/MD; the legacy matching loader extracts text/Markdown. Preserve formats and error UX and verify parsing before scoring PDF/DOCX. | 6 |
| F27 | Gmail alerts, Slack digest, run time and time zone | Scaffold or incomplete. Preserve visible options, configure only with consent, and gate actual delivery, scoped import and scheduling on contract plus retry tests. | 6 |
| F28 | Auth setup, admin register/login/logout/me, change password, forgot/reset | Implemented path with legacy token and setup limitations; cover logout and revocation through browser and CLI contexts. | 2 |
| F29 | Mailpit inbox, list/detail, link copy/view, status, start and SMTP reset | Implemented path. Retain in-app inbox and local reset readiness workflow, with a protected operator Mailpit UI profile for first sign-in and password recovery when the signed-in in-app inbox is inaccessible. | 2, 6 |
| F30 | General, Appearance, Plan & Usage, Agents, Tab, Models, Plugins, Rules & Skills, Network, Beta settings | Partial. Wire working controls and track advertised options in Section 6.2. | 2, 3, 4, 6 |
| F31 | Light/Dark/Navy/System, installed PWA, install prompt/dismiss, responsive layout | Implemented with cache review needed. Preserve theme and install preference, test offline/error behavior and keyboard operation. | 2 |
| F32 | PII redaction, optional API bearer, HTTP headers, rate limits, local model data residency | Implemented controls with review gaps. Preserve intent and explicit external opt-in; verify session, role, secret, upload and data boundaries. | 2–7 |
| F33 | Tauri 2 desktop with sidecar and readiness | Scaffold, explicitly unverified by source README. Reuse desktop UX around Docker-managed app, build and smoke-test on target Apple Silicon. | 7 |
| F34 | OpenCode sample, launcher script and Interview Vault | OpenCode points directly to native Ollama `/v1`. Port the sample and preserve a one-command launcher with health feedback. Interview Vault is a standalone HTML artifact without an app dependency; retain it as a standalone resource. | 7 |
| F35 | Local PostgreSQL and cutover tooling | New. Import SQLite/files/browser settings, document restore and scoped rollback, and test preservation by entity and content. | 7 |
| F36 | VS Code extension and its stateless app API | Excluded per scope. Source explicitly labels legacy `POST /api/chat` as extension-only. Native Ollama `/api/chat` remains the internal inference contract. | — |

### 6.2 Visible settings and catalog details

| Legacy settings surface | Migration disposition |
|---|---|
| General | Ollama URL is an admin/deployment-controlled local engine setting. Stream Responses controls browser display while transport continues to stream. Max History Messages becomes a bounded cap. Default Mode selects Chat/Plan/Agent. Context Lines maps to explicitly supplied file excerpts. Automatic active-editor context belongs to the excluded extension. |
| Appearance and Tab | Preserve four theme options, tips setting where shown, Enter or Cmd/Ctrl+Enter submission, shortcut reference and Escape Stop. Verify displayed shortcuts actually work. |
| Plan & Usage and Models | Preserve local status, conversation/message counters, model inventory and refresh. OpenAI, Anthropic, Google, Azure and AWS currently expose settings forms without an equivalent registered inference backend. Represent them as unavailable with the active local provider shown. Preserve field names in compatibility notes and skip browser-stored provider keys in import. |
| Agents | Preserve Queue Messages choices (defer a pending follow-up or queue multiple), step budget 1–50, web search toggle, contextual suggestions and mode-transition preference. Complete unfinished behaviors with explicit UX semantics. Mode-transition preference never authorizes tool actions. |
| Plugins and connectors | Keep suggested entries, setup information and availability indicators. Catalog verified in `ConnectorsView.tsx`: Filesystem, Git, GitHub, Fetch/HTTP, PostgreSQL, Brave Search, Slack, Linear, Notion, Google Drive, Memory, Sequential Thinking, Jira and Figma. |
| Rules & Skills | Apply custom rules to the prompt with deterministic versioning, test precedence, and retain the Skills entry as an advertised placeholder until there is a reusable-template implementation. |
| Network and Beta | Keep proxy opt-in as an admin-managed validated setting for supported external integrations, fixed legacy timeout information with new explicit budgets, and beta opt-in. Retain Multi-file Context and Agent Memory availability labels. They were marked coming soon in the source. |

### 6.3 API compatibility inventory

Source declares **47 HTTP routes and one SignalR hub**. Grouped below by migration disposition. Our frontend moves to the new shapes where appropriate. Keep external script contracts behind scoped authentication. Record any intentional API transition in Phase 0's contract manifest and require it to pass in Phase 7.

| Count | Legacy registered paths | Disposition |
|---:|---|---|
| 3 | GET `/api/health`, `/api/observability`, `/api/models` | Preserve. |
| 4 | POST `/api/ollama/start`, `/api/ollama/stop`, `/api/ollama/pull`; GET `/api/ollama/search` | Frontend adapter or compatibility aliases. Preserve lifecycle UX and pull progress. |
| 1 | POST `/api/mailpit/start` | Managed service status/start UX. Retain same-origin inbox workflow, with operator startup guidance. |
| 9 | GET/POST `/api/conversations`; GET/PATCH/DELETE `/api/conversations/{id}`; POST `/api/branches/{branchId}/messages`, `/api/messages/{messageId}/regenerate`, `/api/branches/{branchId}/fork`, `/api/chat/smart` | Preserve behavior and adapt initiation/replay. |
| 6 | GET `/api/auth/me`; POST `/api/auth/register`, `/api/auth/login`, `/api/auth/change-password`, `/api/auth/forgot-password`, `/api/auth/reset-password` | Preserve flows with cookie-based browser adaptation and server-side logout. |
| 5 | POST `/api/plan`, `/api/agent/runs`, `/api/agent/runs/{runId}/approvals/{stepId}`, `/api/agent/runs/{runId}/cancel`; GET `/api/agent/runs/{runId}` | Preserve behavior, event types and run lookup. |
| 8 | GET `/api/jobs/results`, `/api/jobs/search`, `/api/jobs/sources/health`; GET/POST `/api/jobs/settings`; POST `/api/jobs/ingest_indeed`, `/api/jobs/indeed/ingest-script`, `/api/jobs/indeed/pull-script` | Preserve script payloads/status. Use POST for canonical job initiation and make any GET compatibility route explicitly authenticated and protected against cross-origin triggers. |
| 3 | GET `/api/cvs`; POST `/api/cvs/upload`; DELETE `/api/cvs/{filename}` | Preserve via adapter and authorize by owner and file ID. |
| 3 | GET/POST `/api/connectors`; DELETE `/api/connectors/{id}` | Preserve and add validated edit and credential rotation. |
| 3 | GET `/api/whisper/health`; POST `/api/whisper/start`, `/api/transcribe` | Preserve as voice compatibility. |
| 1 | GET `/api/generated-images/{filename}` | Resolve imported links through an owner-checked identifier. |
| 1 | POST `/api/chat` | Legacy extension endpoint, excluded. |
| 1 hub | `/voice-hub` | Scaffold with no checked-in web caller. Track protocol disposition in Phase 5. |

Legacy sources: [registered endpoints](../EminentAiAgent/src/EminentAi.Api/Program.cs) · [web API adapter](../EminentAiAgent/web/src/lib/api.ts) · [browser state](../EminentAiAgent/web/src/state/store.ts) · [settings](../EminentAiAgent/web/src/components/SettingsView.tsx) · [connectors](../EminentAiAgent/web/src/components/ConnectorsView.tsx) · [jobs](../EminentAiAgent/src/EminentAi.Api/JobSearchService.cs) · [SignalR scaffold](../EminentAiAgent/src/EminentAi.Api/VoiceHub.cs) · [desktop scaffold](../EminentAiAgent/desktop/README.md) · [standalone vault](../EminentAiAgent/interview-vault.html).

## 7. Implementation and cutover plan

### 7.1 Milestones and acceptance

Estimate **11–18 engineer-weeks** for one developer covering implementation and verification, with limited overlap. This planning range excludes external account approvals and desktop signing lead time. Phase 0 recalibrates based on source fixtures, infrastructure compatibility, adapter effort and image-model selection.

```mermaid
flowchart LR
  P0["0 Baseline and reachability"] --> P1["1 Streaming slice"]
  P1 --> P2["2 Persisted chat, auth and Mailpit"]
  P2 --> P3["3 Model routing and attachments"]
  P3 --> P4["4 Plan, agent and MCP"]
  P3 --> P5["5 Images and voice"]
  P2 --> P6["6 Jobs, observability and settings"]
  P4 --> P7["7 Desktop, import, cutover"]
  P5 --> P7
  P6 --> P7
```

| Phase | Scope | Gate |
|---|---|---|
| 0 · 3–5 days | Freeze legacy route and UI contracts. Test ARM64 Docker stack connectivity, native Ollama, model fit, image shortlist and approved host engine topology. Measure direct vs legacy smart/manual and set fixture baselines. | Verified native reachability with zero unintended LAN listeners, actual 16 GiB memory results and baseline selection. Record unverified legacy flows and dependencies. |
| 1 · 1–2 weeks | Minimal Go gateway and Compose, native adapter, model admission, resource/event contracts, direct NDJSON and one React view. | N1–N3 baseline or investigated variance, stream progress before completion, bounded backpressure, replay and cancel tests. Compare same workload with old manual streaming. |
| 2 · 2–3 weeks | PostgreSQL persistence and migrations, branch/conversation/lib/archive, exports/PWA, login and reset, mail inbox and Redis degradation paths. | Durable branch and ownership tests, migration idempotency, slow-subscriber and restart tests, reset inbox E2E and backup/restore smoke test. |
| 3 · 1–2 weeks | Route/override/model capability parity, attachments, prompt limits, reasoning, source redaction and UX. | Routing corpus with ambiguous follow-ups and explicit intents, no side-effect promotions, correct missing-capability errors, ctx/RAM gate. |
| 4 · 2–3 weeks | Plan and agent, Eino checkpoint spike, workspace runner, approvals, connector catalog and official MCP SDK contracts. | Exact action requires effective permission, workspace containment, no unapproved retry after interruption, approved developer tasks reproduced within Linux limits. |
| 5 · 1–2 weeks | Infographic and generated files, Whisper transcription, speech playback and optional low-latency voice features. | Real target-machine memory/cancel check, image progress or explicit stage display, gallery download after sign-in, desktop/browser microphone permission checks and classification of SignalR scaffold. |
| 6 · 1–2 weeks | Job UI/adapters, scheduling/outbox, CV handling, model lifecycle, settings wiring, observability and local ops. | Retry/dedup/DST, offline catch-up and restart tests, approved adapters and masked settings, size/CPU budgets, only supported options marked operational. |
| 7 · 2–3 weeks | Tauri build, importer and drill, security/accessibility/performance acceptance, OpenCode/launcher/vault, staged cutover. | Every F row signed off or explicitly classified as scaffold, verified backup and rollback drill, no open launch-blocking review findings, Go race tests, SQL migration checks, browser contract suites and desktop smoke tests. |

Critical path is baseline → persisted chat → model/agent parity → cutover. Begin importer mapping and Tauri compatibility early to discover missing fixtures and host integration issues.

### 7.2 Import and side-by-side migration

**As built:** `host/import.sh` takes a consistent copy of the old SQLite file with `sqlite3`, and streams rows as JSON lines to `gateway import-legacy`, which runs in a container of its own. It writes nothing without `--apply`. The person names the account that gets the chats. `import_ledger` (migration 0010) holds the old id of each chat, so a second import brings only new ones. Branches, times, pictures and documents come along. Old system prompts, settings, passwords, connectors, agent runs and job runs do not. The steps below are the plan.

1. Locate configured SQLite path and its schema version, generated image storage, CV directory, settings rows and browser storage from the old origin. Generate inventory from a consistent read-only snapshot. Include a database backup rather than copying an active SQLite DB file while its side files are in use.
2. Map original IDs, timestamps, branch relationships, message owners, agent runs and steps, connector definitions, policy rules, image metadata and attachments. Legacy conversations are effectively single-instance data. Require an explicit owner mapping for records without users and quarantine ambiguous rows. Keep ordinal conversation ordering, represent actual fork behavior, and flag ambiguous regenerate lineage for review. Maintain an import ledger keyed by source fingerprint and legacy IDs.
3. Validate old attachment/base64 formats and artifact paths. Stage images/CVs/blobs with checksums, import job criteria and configured aliases, snapshot durable result artifacts if available, and report in-memory-only data as potentially unavailable. Connector names and mapped safe settings import disabled until prerequisites and secrets are supplied. Migrate the versioned legacy PBKDF2 password verifier if verified against known fixtures, rehash on first login using a supported library, and rotate session/reset/API credentials. A reset path is available where a legacy verifier cannot be verified.
4. Export allowed preferences from the old origin in a one-time browser flow, covering theme, archive IDs, model, mode, agent step budget, recent file references and relevant settings. Import by explicit selection, preserving unknown fields in the dry-run report without trusting credentials, filesystem paths, or browser session tokens.
5. Run side-by-side on `127.0.0.1:5310` before switching the stable UI origin. Keep competing model requests serialized during validation. Validate per-entity counts, primary/foreign keys, orphan counts, parent/branch ancestry, file digests, account flows, import repeatability, post-import search and representative UI comparisons.
6. Freeze legacy writes for the final snapshot. Keep the old data and launch manifest for rollback. If new writes have occurred, export them before switching back and reconcile explicitly. The new schema and artifact layout have no automatic reverse migration. Record the exact recoverable window and rehearse the procedure.

## 8. Review findings and release gates

| Review | Severity | Finding and acceptance condition |
|---|---|---|
| Scope and architecture | High | The old matrix mixed working, partial and proposed behaviors. Lock the audit and test each required non-extension parity item. Verify Tauri, external integrations and open source scaffolds as separate capabilities. |
| Performance and capacity | Critical | Previous TTFT, RSS, GPU-idle, model size and benchmark claims lacked reproducible evidence available to this review. Publish actual cold/warm distributions, model/quantization, Docker cap and mixed workload memory results. Keep the measured Fast profile within the target envelope before release. |
| Concurrency and lifecycle | Critical | The previous design combined cancel-on-disconnect with resume and released the inference slot on HTTP abort. Require race tests for disconnect, cancel vs complete, concurrent branch writes, restart and delayed GPU completion. |
| Data and durability | Critical | An evictable Redis queue and async-only replay can lose work or silently create gaps. Verify cache failure, duplicate requests, stale worker fencing, orphan cleanup, partial generations and a consistent PG/files restore. |
| Security and privacy | Critical | Loopback, declared internal networks and tool deny lists alone do not establish isolation. Verify LAN bind behavior, authenticated host bridge, runtime mount restrictions, role and owner boundaries, SSRF protection for enabled integrations, UI content sanitization, credential leakage and runner containment. Test safe local fixtures. |
| Release engineering and cost | High | Desktop scaffold, mixed image tags and local memory estimates need verification. Pin ARM64 artifacts and models, publish supported topology and tested resource envelope, and verify dependency licenses. |
| Functional/API compatibility | High | Existing scripts and frontend use route and event shapes that differ from the new API. Run the route/event contract manifest and include auth reset, image download, configured job/script endpoints and setup guide. |
| UX and accessibility | Medium | Continuous tokens, dialogs, offline states and a second webview can regress usability. Verify keyboard navigation, focus/announcements, cancel, reduced motion, theme contrast, responsive layouts and screen-reader handling of streamed increments. |
| Observability and supportability | High | Separate prompt time, decode, queue and browser paint. Verify meaningful status during Redis, Mailpit and native engine outage. Restore from a documented backup on a fresh volume. |
| Maintainability and handover | Medium | Keep a single Go app process by default, use adapters for engine/provider boundaries and maintain SQL migrations and fixed performance fixtures. Review supported versions, resource limits and compatibility aliases each release. |

**Document verification.** The inventory was cross-checked against 47 legacy HTTP routes and one SignalR hub. Contains 34 Mermaid diagrams (HLDs, LLDs, state machines, ER diagram, Eino guardrail pipeline, roadmap, and 15 automatically numbered sequence diagrams).

**Review verdict.** Ready for Phase 0. The repository audit is source-based. The Go stack, model runtime, memory limits, desktop build and integration flows require implementation and target-machine validation. The biggest schedule risks are image fit, Linux-versus-macOS workspace compatibility, external integration credentials, and reproducing historical branch data. A Phase 0 failure on the proposed host route or model profile changes the deployment/profile, with the same browser feature gates.

## 9. References

- Platform and inference: [Ollama FAQ](https://docs.ollama.com/faq), [Ollama API](https://docs.ollama.com/api/chat), [Ollama context length](https://docs.ollama.com/context-length), [Docker Desktop networking](https://docs.docker.com/desktop/features/networking/), [Docker model runner](https://docs.docker.com/ai/model-runner/).
- Storage and delivery: [PostgreSQL release support](https://www.postgresql.org/support/versioning/), [Redis licensing](https://redis.io/legal/licenses/), [Redis Streams](https://redis.io/docs/latest/develop/data-types/streams/), [Kafka quickstart](https://kafka.apache.org/quickstart/), [Mailpit configuration](https://mailpit.axllent.org/docs/configuration/).
- Legacy implementation and design inventory: [application README](../EminentAiAgent/README.md), [EF persistence model](../EminentAiAgent/src/EminentAi.Infrastructure/Persistence/EminentAiDbContext.cs), [agent-to-agent design](../EminentAiAgent/docs/AGENT_2_AGENT_ARCHITECTURE.md), [desktop design and scaffolding](../EminentAiAgent/AI_DESKTOP_APP_ARCHI.md), [startup tooling](../EminentAiAgent/start.sh), [OpenCode sample](../EminentAiAgent/opencode.json).
