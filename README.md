<div align="center">

<img src="docs/assets/banner.png" alt="EminentAI Local Banner" width="100%" />

<br />

# EminentAI Local

**A local-first AI chat and multi-role agent platform built in Go, running in hardened Docker containers alongside native Ollama.**

<p>
  <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.26+" />
  <img src="https://img.shields.io/badge/Docker_Compose-Hardened-2496ED?style=for-the-badge&logo=docker&logoColor=white" alt="Docker Compose" />
  <img src="https://img.shields.io/badge/Ollama-Local_LLM-000000?style=for-the-badge&logo=ollama&logoColor=white" alt="Ollama" />
  <img src="https://img.shields.io/badge/PostgreSQL-17-4169E1?style=for-the-badge&logo=postgresql&logoColor=white" alt="PostgreSQL 17" />
  <img src="https://img.shields.io/badge/Redis-7-DC382D?style=for-the-badge&logo=redis&logoColor=white" alt="Redis 7" />
  <img src="https://img.shields.io/badge/License-MIT-22C55E?style=for-the-badge" alt="MIT License" />
</p>

<p>
  <a href="#-live-preview">Live Preview</a> •
  <a href="#-creation--architecture-examples">Examples</a> •
  <a href="#-features">Features</a> •
  <a href="#-high-level-design-hld">High-Level Design</a> •
  <a href="#-quick-start">Quick Start</a> •
  <a href="#-built-in-agents">Agents</a> •
  <a href="docs/guide.md">Guide &amp; FAQs</a> •
  <a href="#%EF%B8%8F-configuration">Configuration</a> •
  <a href="#-development--testing">Development</a>
</p>

</div>

---

## 🎬 Live Preview

### Desktop Web App (`/app/`)

<div align="center">
  <img src="docs/assets/demo.gif" alt="EminentAI Local Desktop Web UI — Chats, Slash Commands, Create Hub, Multi-Provider Agents, Space, More, and Guide & FAQs" width="95%" />
  <p><sub>Desktop Web App: Streaming Chat &amp; Slash Commands → Create Hub → Multi-Provider Agents → Space (Project Folders &amp; Documents) → More &amp; Appearance → Guide &amp; FAQs</sub></p>
</div>

### Mobile &amp; iPhone PWA (`/app/`)

<div align="center">
  <img src="docs/assets/demo-pwa.gif" alt="EminentAI Local Mobile PWA — Floating iOS TabBar, Chats, Create, Agents, Space, More, and Guide & FAQs" width="320" />
  <p><sub>Installable PWA for iPhone Home Screen &amp; macOS Dock: Floating Bottom TabBar → Chats → Create → Agents → Space → More → Guide &amp; FAQs</sub></p>
</div>

---

## 🎨 Creation &amp; Architecture Examples

Every creation workflow is available directly from the **Create** tab or by typing `/` in any chat, with live engine progress bars, inline viewers, and local-first execution.

### 🏗️ Architectural Designs with draw.io (`/architecture` &amp; `/diagram`)

Generate layered system architectures, sequence diagrams, ER models, state machines, and timelines rendered locally by the sandboxed [draw.io](https://github.com/jgraph/drawio) viewer (`/diagrams/`). Inspect the raw source with **Show text**, download an editable `.drawio` file with **draw.io**, click to zoom, or refine the design in plain English.

<div align="center">
  <img src="docs/assets/example-architecture-drawio.gif" alt="Architectural design created with /architecture and rendered live in the sandboxed draw.io viewer" width="92%" />
  <p><sub><code>/architecture a real-time food delivery platform with orders, payments, and courier tracking</code> → Live draw.io Render → Show Text Toggle → Full-Screen Lightbox &amp; <code>.drawio</code> Export</sub></p>
</div>

### 🖼️ Image Generation &amp; Photo Editing (`/generate-image`, `/style-images`, `/remix-images`)

Generate 1–6 images per turn using **FLUX.2 Klein 4B** or **Z-Image Turbo** (switchable under **More → Picture model**), edit attached photos with plain-language requests, match the style of 1–4 reference images (`/style-images`), or remix a themed set with post copy and captions (`/remix-images`).

<div align="center">
  <img src="docs/assets/example-image.gif" alt="Image generation with /generate-image showing live progress bar, inline image render, and lightbox zoom" width="92%" />
  <p><sub><strong>Create → Picture</strong> (<code>/generate-image a calm alpine lake at dawn, weathered wooden dock, golden mist, watercolor style</code>) → Real-Time Progress Bar → Inline Render → Lightbox Zoom</sub></p>
</div>

### 🎞️ Looping GIFs (`/generate-gifs`)

Create 1–3 seamless ~2-second looping GIFs locally (with optional reference images to match a visual style), automatically cross-faded for smooth looping and rendered inline in chat.

<div align="center">
  <img src="docs/assets/example-gif.gif" alt="Looping GIF generation with /generate-gifs showing live progress bar and animated GIF playback in chat" width="92%" />
  <p><sub><strong>Create → GIF</strong> (<code>/generate-gifs a paper boat rocking on gentle sunset waves</code>) → Real-Time Progress Bar → Seamless Looping GIF in Chat</sub></p>
</div>

### 🎬 Short Portrait Videos (`/generate-video`)

Generate 5-second portrait video clips (480×832 WebM) locally with **Wan 2.1 1.3B**, complete with real-time progress reporting and inline `<video>` playback.

<div align="center">
  <img src="docs/assets/example-video.gif" alt="Portrait video generation with /generate-video showing live progress bar and inline video playback" width="92%" />
  <p><sub><strong>Create → Video</strong> (<code>/generate-video lantern-lit Kyoto alley in soft rain at night, cinematic</code>) → Real-Time Progress Bar → Inline Portrait Video Player</sub></p>
</div>

---

## ✨ Features

| Category | Capabilities |
| --- | --- |
| 💬 **Streaming Chat & Trees** | Real-time SSE token streaming, collapsible model thinking blocks, conversation branching/forking, reply regeneration (including switching models), alternative version paging, feedback, message editing/deletion, full-text search, and public read-only share links. |
| 🏗️ **Architecture & Diagrams** | `/architecture` designs a system and renders it with [draw.io](https://github.com/jgraph/drawio) inside a zero-session, zero-network sandboxed frame; `/diagram` draws flows, sequences, ER models, state machines, mind maps, and timelines. Mermaid in any reply is rendered too. Toggle **Show text**, export `.drawio` files, or zoom inline. |
| 🎨 **Create Hub (Media & Carousels)** | Dedicated **Create** tab for **Picture** (`/generate-image`), **In the style of** (`/style-images`), **Remix a set** (`/remix-images`), **GIF** (`/generate-gifs`), **Video** (`/generate-video`), and **Carousel Studio** (1080×1350 Instagram slides with themes, Google Trends news, and configured X trends). Live progress bars and stop-keeping-completed support. |
| 🧾 **29 Text Slash Commands** | Code review, security review, debugging, tests, SQL, regex, commit messages, PR descriptions, ADRs, API design, threat models, emails, meeting notes, quizzes, and more. Type `/` in any chat to browse and insert them. |
| 🧠 **Recall in Long Chats** | Earlier messages that no longer fit the model's context are searched automatically (or via `/recall`), and matching parts are handed back to the model. The UI shows what was recalled and what was left out. |
| 📱 **Web &amp; Installable PWA App** | Modern React + Vite + TypeScript app at `/app/`, installable on iPhone Home Screen or macOS Dock with a floating iOS-style bottom TabBar, offline/unreachable auto-reconnect, and automatic update banner. Includes **Chats**, **Create**, **Agents**, **Space**, **More** (System/Light/Dark appearance, Enter sends, Show thinking, Picture model selector), and **Guide &amp; FAQs** (`/app/guide`) with a vertical second sidebar, accordions, search, and one-click chat handoff. [Use on iPhone](docs/phone.md) · [User Guide &amp; FAQs](docs/guide.md). |
| 🤖 **12 Built-in Multi-Provider Agents** | Specialized roles (`engineer`, `code-reviewer`, `security-auditor`, `debugger`, `test-writer`, `refactorer`, `architect`, `explorer`, `doc-writer`, `sql-reviewer`, `devops-reviewer`, `researcher`) supporting **Ollama**, **OpenAI**, **Claude (Anthropic)**, **Gemini**, **OpenRouter**, and OpenAI-compatible APIs, with least-privilege tool allow-lists and human-in-the-loop approvals. |
| 📁 **Space (Project Folders &amp; Docs)** | Admin-controlled **Project folders** (`Read only` or `Read and change`) scoped for agents, plus a searchable **Documents** library (PDF, Word `.docx`, text/code) with drag-and-drop upload and one-click **Use in chat**. |
| 🗂️ **Projects, Archive &amp; Temporary Chats** | Group chats into projects whose instructions the model follows, archive and restore chats, or use a temporary chat that is never saved. |
| 📄 **Isolated Document Parsing** | PDF and Word (`.docx`) attachments are extracted inside `doc-runner`, a network-less, read-only container with zero secrets or workspace mounts. |
| 🔌 **Plugins, Logs, Voice &amp; Settings** | Connect **Buffer** and set a policy for each tool, see problems and usage under **Logs**, dictate with Whisper on your Mac, hear replies read aloud, and secure the account with TOTP and Touch ID/Face ID passkeys. All in the app. |
| 💼 **Job Search &amp; Mail** | Finds jobs on Reed or in an imported file, scores them by your rules and CV, and repeats it every day with a digest in Dot or by mail. **Mail** shows what the app sent to your own address. |
| 🛡️ **Security by Default** | Host &amp; Origin allow-lists (DNS rebinding &amp; CSRF defense), prompt-injection untrusted-content wrapping (`guardrails`), strict JSON decoding for model outputs, per-user row isolation, `cap_drop: [ALL]`, and automatic log redaction. |
| ⚡ **Tuned for 16 GB macOS &amp; Cloud** | Strict container memory limits, single-model GPU lease admission control (`internal/admission`), prompt prefix-cache preservation, and optional cloud-only deployment on Railway (`OLLAMA_BASE_URL=off`). |

---

## 🏗️ High-Level Design (HLD)

EminentAI Local separates the browser-facing Go gateway, internal data services, untrusted file/workspace runners, and native macOS inference into strict trust boundaries:

```mermaid
flowchart TB
    subgraph Host["macOS Host (Loopback Only)"]
        Browser["🌐 The App\n(localhost:5210/app)"]
        Frame["📐 Diagram Frame\ndraw.io viewer · no session, no network"]
        CLI["💻 CLI Agent\n(cmd/agent)"]
        Ollama["🧠 Native Ollama\n(127.0.0.1:11434 · qwen3.5:4b)"]
        Bridge["🌉 host-bridge\n(127.0.0.1:5211 · token)"]
        SD["🎨 sd-server / 🎙️ whisper-server\n(on demand, stopped when idle)"]
    end

    Cloud["☁️ Cloud Model APIs\n(optional, with your key)"]

    subgraph EdgeNet["Docker Network: edge"]
        Gateway["⚡ Go Gateway\n(:8080 · Embedded app · SSE · Admission · Policy)"]
        MCPRunner["🔌 mcp-runner\n(profile: mcp · :8090)"]
    end

    subgraph DataNet["Docker Network: data (internal: true)"]
        Postgres[("🐘 PostgreSQL 17\nChats · Users · Projects · Audit")]
        Redis[("⚡ Redis 7\nSessions · Rate Limits")]
        Mailpit["✉️ Mailpit SMTP\nLocal Password Reset"]
    end

    subgraph Isolated["Network-Less Sandboxes (network_mode: none)"]
        DocRunner["📄 doc-runner\nPDF & DOCX Extractor\n(No secrets · No workspace)"]
        WsRunner["🛠️ workspace-runner\n(profile: workspace)\nMounted: WORKSPACE_ROOT"]
    end

    Browser -->|HTTP / SSE| Gateway
    Browser -->|Diagram text| Frame
    Frame -->|Picture| Browser
    CLI -->|Inference| Ollama
    Gateway -->|Admission Lease + Streaming| Ollama
    Gateway -.->|Only provider/model names| Cloud
    Gateway -.->|Images and voice input| Bridge
    Bridge -.->|Starts and stops| SD
    Gateway -->|pgx / SQL| Postgres
    Gateway -->|Transient State| Redis
    Gateway -->|SMTP :1025| Mailpit
    Gateway -->|Unix Socket /run/eai-docs| DocRunner
    Gateway -->|Unix Socket /run/eai-ipc| WsRunner
    Gateway -.->|Internal HTTP| MCPRunner
```

### Trust Boundaries & Isolation

1. **No Direct External Exposure**: `gateway` binds strictly to `127.0.0.1:${GATEWAY_PORT}` with Host and Origin allow-lists. `postgres`, `redis`, and `mailpit` live on an `internal: true` Docker network.
2. **Hostile File Isolation (`doc-runner`)**: Binary PDF/DOCX parsing runs in a `network_mode: none`, read-only container with `cap_drop: [ALL]`, `pids_limit: 64`, and no secrets or filesystem mounts.
3. **Human-Approved Workspace Edits (`workspace-runner`)**: Runs with `network_mode: none` and mounts only `WORKSPACE_ROOT`. Below it, an agent opens only the one folder that the admin account allowed for it, for reading or for changes; the permission is checked again on every call. Every `write_file` or `web_fetch` requires explicit user approval enforced in Go (`internal/policy`), and every tool decision is recorded in the append-only audit log.
4. **Prompt & Output Guardrails**: All untrusted text (files, web pages, tool outputs) passes through `guardrails.WrapUntrusted*`; model outputs are decoded with `guardrails.DecodeStrictJSON`.

5. **Diagrams Without a Session**: Diagram text comes from a model, so draw.io runs in a sandboxed frame (`/diagrams/`) that has no origin, no cookies and no network. The chat shows its result only as an `<img>`, where nothing can run.

### How a Chat Turn Is Built

```mermaid
flowchart TB
    Q["New message"] --> R["Router\nfixed rules, no model call"]
    R --> F{"Does the whole chat\nfit the context?"}
    F -->|Yes| P["Prompt\nfixed preamble, history, newest message"]
    F -->|No| K["Keep the newest messages"]
    K --> S["Search the older ones\nfor what the question asks"]
    S --> P
    P --> A["Admission lease\none model at a time"]
    A --> M["Ollama or a cloud API"]
    M -->|SSE| U["Reply, and a note about\nwhat was looked up or left out"]
```

### Services & Resource Budgets

| Service | Runtime / Image | Default Port | Profile | Mem Limit | Role |
| --- | --- | --- | --- | --- | --- |
| **Ollama** | Native macOS host | `127.0.0.1:11434` | Host | Shared | Local LLM inference (`qwen3.5:4b`) |
| **gateway** | `cmd/gateway/Dockerfile` | `127.0.0.1:5210` | Default | `256 MB` | Go HTTP/SSE API server & embedded Web UI |
| **postgres** | `postgres:17-alpine` | Internal (`5432`) | Default | `512 MB` | Persistent DB (auto-migrated on startup) |
| **redis** | `redis:7-alpine` | Internal (`6379`) | Default | `192 MB` | Transient cache & rate limiting |
| **mailpit** | `axllent/mailpit:v1.21.8` | Internal (`1025`), opt-in UI `18025` | Default | `128 MB` | Local mail for password resets and job digests, read under **More → Mail** |
| **doc-runner** | `cmd/doc-runner/Dockerfile` | Unix socket | Default | `256 MB` | Network-less PDF/DOCX extractor |
| **workspace-runner** | `cmd/workspace-runner/Dockerfile` | Unix socket | `workspace` | `512 MB` | Network-less workspace tool sandbox |
| **mcp-runner** | `cmd/mcp-runner/Dockerfile` | Internal (`8090`) | `mcp` | `384 MB` | MCP connector catalog & runner |

---

## 🚀 Quick Start

### Prerequisites

- **Docker Desktop** (with Docker Compose v2)
- **Ollama** installed natively on macOS ([ollama.com](https://ollama.com/))
- Pull the default model:
  ```bash
  ollama pull qwen3.5:4b
  ```

### One-Command Startup (`./.start.sh`)

```bash
./.start.sh
```

What `./.start.sh` automates:
1. **Docker check** — verifies Docker CLI, daemon, and Compose v2 are online; notifies you (terminal + macOS notification) if Docker is not running.
2. **Bootstrap** — runs `host/install.sh` automatically if `.env` or any file in `secrets/` is missing.
3. **Ollama check** — verifies Ollama is reachable on `127.0.0.1:11434` and checks whether `DEFAULT_MODEL` is pulled; opens the Ollama app if it is not running, and warns if it stays offline.
4. **Port cleanup** — cleanly stops conflicting containers or local processes holding `GATEWAY_PORT` (and `MAILPIT_UI_PORT` when enabled) without disrupting Docker Desktop.
5. **Host bridge** — starts it for images and voice input, if `host/engines.sh` has been run.
6. **Project folder** — if `WORKSPACE_ROOT` was moved or renamed, it asks you to choose the folder again, because agents cannot work without it.
7. **Starts all services** — brings up core services plus `workspace` and `mcp` profiles and waits for `/livez` readiness.

```bash
./.start.sh --build        # Rebuild the Docker images and the host bridge before starting
./.start.sh --mailpit-ui   # Also expose Mailpit web UI at http://127.0.0.1:18025
./.start.sh --no-profiles  # Start only core services (skip workspace-runner & mcp-runner)
./.start.sh --help         # Show usage options
```

Open **http://localhost:5210** in your browser; it leads to the app at `/app/`. `http://127.0.0.1:5210` also works, except for Touch ID and passkeys: browsers do not allow those on an IP address.

### On Your iPhone (optional)

`bash host/https.sh` gives the app an `https` address on your Wi-Fi with a certificate made on your Mac. `bash host/tunnel.sh https://chat.example.com` makes it reachable from anywhere through a Cloudflare Tunnel. [Use EminentAI on your iPhone](docs/phone.md) has the steps and says who can see what.

### Cloud Models and Railway (optional)

Set `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY`, `OPENROUTER_API_KEY`, or `MODEL_API_*` for any other OpenAI-compatible service, and its models appear in the model menu. Chats with them are sent to that provider. Ollama stays the default until you change `DEFAULT_MODEL`, or switch it off with `OLLAMA_BASE_URL=off`.

With a cloud model the gateway also runs on a server without a GPU. [Cloud models and Railway](docs/railway.md) has the steps, the cost controls and the features that need your Mac.

### Images and Voice Input (optional)

```bash
bash host/engines.sh          # everything, about 9.7 GB; or pick: flux, z-image, voice
bash host/engines.sh video    # GIFs and videos, about 6.5 GB
./.start.sh
```

Ollama removed image generation in v0.32.6, so image models that you pulled with Ollama cannot run there. This script sets up [stable-diffusion.cpp](https://github.com/leejet/stable-diffusion.cpp) and [whisper.cpp](https://github.com/ggml-org/whisper.cpp) instead, checks each download against a pinned SHA-256 and builds `cmd/host-bridge`. The bridge starts an engine only when it is needed and stops it when idle. The chat model is unloaded while an image is made, so the next reply takes a little longer to start.

### Slash Commands

Type `/` in the message box of the app.

`/architecture a food delivery app with orders, payments and courier tracking` designs the system and draws it with draw.io's own viewer. Ask for changes in plain words ("add a cache in front of the database") and you get the complete new diagram. On each diagram, **Show text** shows its source, **draw.io** saves a file that draw.io can open and edit, and a click enlarges the picture. `/diagram` draws other kinds. A small local model can place an arrow wrongly, so read a diagram before you rely on it.

`/recall which port did we choose?` looks through the earlier messages of the same chat. Plain questions such as "what did I say about the port above?" do the same. Other chats are not searched; use the search box for those.

`/generate-image` makes a picture with the model chosen under **More → Picture model**. Attach a photo and describe the change (`/generate-image make the background a beach`) to edit it instead; this uses FLUX.2 Klein. With a photo you can also leave the command out: "add a nose ring" edits the attached photo, or the one picture in the last exchange, while questions about a photo go to the chat model. Click any picture to zoom, save, copy, share or edit it. Every message has a delete button that removes just that message.

Ask for several pictures with a number: `/generate-image 4 images of city landmarks`. Up to 6 for each message.

`/style-images` draws something new in the look of 1 to 4 attached examples: `/style-images 3 images of a mountain village`. The chat model describes the style, and that text goes to the image model with your subject. The reply shows the description, so you can correct or reuse it.

`/generate-gifs a paper boat rocking on gentle waves` makes a looping GIF of about 2 seconds; `2 GIFs of …` makes more, up to 3. Attach examples to use their look. [Pictures and GIFs](docs/images.md) explains all commands, with tips for prompts.

`/remix-images` turns pictures you like into a new set: the same content in another theme, with a post text and a caption for each picture. Attach 1 to 4 pictures or screenshots, or paste a link, then name the theme and how many you want (1 to 6, otherwise 4): `/remix-images 5 images, retro travel poster`. The chat model reads the originals and writes a plan, and the pictures are drawn from that plan only, so faces, logos and watermarks are not copied. Its reply also lists the text of the original. The chat model must support vision.

Links work for pictures and for pages with a preview picture, when the site's `robots.txt` lets apps in. Instagram does not, so save the post or take a screenshot and drop it into the chat. For a post with several slides that is the better way anyway, because a link only leads to the first one. Check the rights before you publish something based on another person's work.

A progress bar shows the real state of the engine for pictures, sets and videos. Stop keeps the pictures of a set that are already done.

For Instagram carousels, open **Create → Carousel Studio**. [Carousel Studio](docs/carousel.md) drafts copy locally, lets you switch themes, and exports 1080 × 1350 slides. It also supports on-demand Google Trends news and configured X trends.

`/generate-video` makes a 5 second portrait clip (480×832, no sound) from a description, with Wan 2.1 1.3B. Set it up with `bash host/engines.sh video` (about 6.5 GB), then `./.start.sh --build`. A clip takes about 8 minutes on an M2 Pro with 16 GB, and the page has to stay open. A chat reply sent meanwhile waits for the clip, and fails if the two together pass 10 minutes. 

The other commands guide one chat reply:

| For | Commands |
| --- | --- |
| Design | `/architecture`, `/diagram`, `/api-design`, `/adr`, `/threat-model` |
| Code | `/code-review`, `/security-review`, `/debug`, `/write-tests`, `/explain-code`, `/refactor`, `/document-code`, `/sql`, `/regex`, `/commit-message`, `/pull-request` |
| Planning | `/plan`, `/user-stories`, `/compare`, `/brainstorm` |
| Writing | `/summarize`, `/rewrite`, `/translate`, `/proofread`, `/email`, `/meeting-notes` |
| Learning | `/explain`, `/quiz`, `/recall` |

The [guide](docs/guide.md) has an example for each.

### Post with Buffer

Open **More → Plugins**, press **Connect** next to Buffer and sign in. Then open a picture of a saved chat and press **Post with Buffer**: choose a channel, write the text, and save it as a draft or add it to the queue. [Post with Buffer](docs/buffer.md) has the details and limits.

### Logs

**More → Logs** lists app problems since the last start (the newest 500 entries, kept in memory) and your own sign-ins, security changes and agent steps. Only the admin account sees technical details. The full log is in `docker compose logs gateway`, and the host bridge writes to `~/Library/Application Support/EminentAI/bridge.log`.

### Two-Step Verification

**More → All settings → Security** adds an authenticator app (TOTP), or a passkey that uses Touch ID, Face ID or a security key. Macs have Touch ID; Face ID needs an iPhone or iPad. Keep the 10 recovery codes: each signs you in once. The authenticator secrets are encrypted with `secrets/data_key`, so back that file up together with the database.

If you lose your phone, your passkeys and your recovery codes, turn the second step off from this Mac:

```bash
docker compose exec -T postgres psql -U eai_app -d eminentai -v email=you@example.com <<'SQL'
BEGIN;
DELETE FROM user_mfa WHERE user_id = (SELECT id FROM users WHERE email = :'email');
DELETE FROM mfa_recovery_codes WHERE user_id = (SELECT id FROM users WHERE email = :'email');
DELETE FROM passkeys WHERE user_id = (SELECT id FROM users WHERE email = :'email');
COMMIT;
SQL
```

### Manual Setup & Diagnostics

```bash
# 1. Generate local secrets/ and .env
bash host/install.sh

# 2. Start services
docker compose up -d --build

# 3. Verify health of secrets, compose config, containers, gateway, Ollama, and WORKSPACE_ROOT
bash host/doctor.sh
```

> **Mailpit UI (Password Resets):** To view local password-reset links, run:
> ```bash
> docker compose -f compose.yaml -f compose.mailpit-ui.yaml up -d
> ```
> Mailpit has no login and holds live reset links—run `docker compose up -d` to close port `18025` again when done.

---

## 🤖 Built-in Agents

An agent works in one project folder, and only after you allowed it:

1. On the Mac, run `bash host/workspace.sh` and pick the folder that holds your projects, then `./.start.sh`. Docker sees nothing outside it.
2. In the app, open **Space → Project folders → Add folder** and allow a project: **Read only** for reviews, or **Read and change** for agents that write code. Only the admin account can do this.
3. Open **Agents**, pick the folder, a role and a model. You approve every change before it is written.

You can also run them from your terminal with `cmd/agent`:

```bash
# List all 12 built-in agent roles
go run ./cmd/agent -list

# Run an agent against a local directory
go run ./cmd/agent -agent code-reviewer -workspace . "review internal/policy for bugs"
```

| Role ID | Focus | Tools | Approval Required |
| --- | --- | --- | --- |
| `engineer` | Focused workspace edits | Read + `write_file` | Every write |
| `code-reviewer` | Correctness bugs, races & edge cases | Read-only | None |
| `security-auditor` | Injection, SSRF, auth & secret leaks | Read-only | None |
| `debugger` | Root-cause tracing with `path:line` evidence | Read-only | None |
| `test-writer` | Focused tests matching project conventions | Read + `write_file` | Every write |
| `refactorer` | Behavior-preserving simplification | Read + `write_file` | Every write |
| `architect` | Design trade-offs & recommendations | Read-only | None |
| `explorer` | Codebase Q&A with exact file citations | Read-only | None |
| `doc-writer` | Verified README, API & runbook docs | Read + `write_file` | Every write |
| `sql-reviewer` | Schema, index & migration safety review | Read-only | None |
| `devops-reviewer` | Dockerfiles, Compose & shell safety | Read-only | None |
| `researcher` | Public web page analysis | Read + `web_fetch` | Every fetch |

---

## ⚙️ Configuration

`host/install.sh` creates `.env` from `.env.example` and generates 256-bit random hex secret files in `secrets/` (`bridge_token`, `mcp_token`, `data_key`, `pg_password`, `redis_password`) with `0600` permissions. Both `.env` and `secrets/*` are git-ignored.

| Variable | Default | Description |
| --- | --- | --- |
| `TZ` | `Europe/London` | Container timezone |
| `GATEWAY_PORT` | `5210` | Loopback host port for the Web UI & API |
| `WORKSPACE_ROOT` | Repo root | The folder with your projects, mounted into `workspace-runner`. Change it with `host/workspace.sh` |
| `DEFAULT_MODEL` | `qwen3.5:4b` | Default model for chat and agents: an Ollama model, or `provider/model` |
| `CAROUSEL_NEWS_REGION` | `GB` | Region code for on-demand Google Trends news inside Carousel Studio |
| `CAROUSEL_X_WOEID`, `CAROUSEL_X_BEARER_TOKEN` | *(empty)* | Optional X (Twitter) location WOEID and bearer token for Carousel Studio trends |
| `OLLAMA_BASE_URL` | `http://host.docker.internal:11434` | Ollama API endpoint reachable from containers; `off` runs without Ollama |
| `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY`, `OPENROUTER_API_KEY`, `MODEL_API_*` | *(empty)* | Cloud models, see [docs/railway.md](docs/railway.md) |
| `CLOUD_MODELS`, `CLOUD_CONTEXT_TOKENS`, `CLOUD_CONCURRENCY` | all, `128000`, `8` | Limits for cloud models |
| `HOST_BRIDGE_URL` | `http://host.docker.internal:5211` | Native host bridge (`cmd/host-bridge`) for images and voice input |
| `SETUP_TOKEN` | *(empty)* | Optional token required to create the first admin account. With an address below, every new account needs it |
| `LAN_URL`, `HTTPS_PORT` | *(empty)*, `5443` | `https` address on your own network, written by `host/https.sh` |
| `TUNNEL_URL` | *(empty)* | Address of a Cloudflare Tunnel, written by `host/tunnel.sh` |
| `IMAGE_BACKEND_URL` | *(empty)* | Your own `stable-diffusion.cpp` `sd-server` for `/generate-image`, instead of the host bridge |
| `MAILPIT_UI_PORT` | `18025` | Loopback port for Mailpit UI when `compose.mailpit-ui.yaml` is active |

---

## 🧪 Development & Testing

### Preserving Your Live Chats

The default Compose stack (`eminentai-local` on port `5210`) holds your real conversations. **Never run `docker compose down -v`** on it.

Test changes in a completely isolated stack using `-p`:

```bash
# Start an isolated verification stack on port 5299
GATEWAY_PORT=5299 docker compose -p eai-verify up -d --build

# Tear down the verification stack cleanly when done
docker compose -p eai-verify down -v --rmi local
```

### Running Tests in Docker

```bash
docker network create eai-test
docker run -d --name eai-test-pg --network eai-test -e POSTGRES_PASSWORD=test --tmpfs /var/lib/postgresql/data postgres:17-alpine

docker run --rm --network eai-test -v "$PWD":/src -w /src -v eai-test-go:/go -e GOCACHE=/go/cache -e GOFLAGS=-buildvcs=false \
  -e TEST_POSTGRES_DSN='postgres://postgres:test@eai-test-pg:5432/postgres?sslmode=disable' \
  golang:1.27 sh -c 'gofmt -l . && go vet ./... && go test -race -p 2 ./...'

docker rm -f eai-test-pg && docker network rm eai-test
```

> **Note:** Database tests skip silently without `TEST_POSTGRES_DSN` and truncate `users` when run—always point them at the disposable container above.

### Testing the Web App

Node runs in Docker too. The browser tests start their own disposable stack with a fake model, and test WebKit and Chromium. They need `web/node_modules`, which the first command creates.

```bash
docker run --rm -v "$PWD/web":/web -w /web node:22-bookworm sh -c 'npm ci --ignore-scripts && npm test && npm run build && npm audit'
bash web/e2e/run.sh
```

Do not run the browser tests next to `go test -race`: on a busy Mac they reach their time limit.

### Database Migrations

Migrations in `migrations/` run automatically when `gateway` starts. Always add a new numbered `.up.sql` / `.down.sql` pair rather than editing existing migrations.

---

## 📂 Project Structure

```text
.
├── .start.sh                  # All-in-one startup script (Docker, Ollama, port cleanup, compose up)
├── compose.yaml               # Core & profiled Docker Compose services
├── compose.mailpit-ui.yaml    # Opt-in Mailpit web UI override
├── compose.https.yaml         # Opt-in https address on your own network
├── compose.tunnel.yaml        # Opt-in Cloudflare Tunnel
├── railway.json               # Railway build and health check settings
├── docs/assets/               # README hero banner, Web/PWA demos & creation example GIFs
├── cmd/
│   ├── gateway/               # Main HTTP/SSE server & embedded Web UI
│   ├── doc-runner/            # Network-less PDF/DOCX extraction service
│   ├── workspace-runner/      # Network-less sandboxed workspace tool runner
│   ├── mcp-runner/            # MCP connector runner
│   ├── host-bridge/           # Native macOS helper that runs the image and voice engines
│   └── agent/                 # Standalone CLI agent runner
├── host/
│   ├── install.sh             # Generates .env and local secrets/
│   ├── https.sh & tunnel.sh   # Set up the addresses for a phone
│   ├── workspace.sh           # Chooses the folder with your projects and checks that Docker may read it
│   ├── import.sh              # Brings chats from the earlier EminentAi app
│   ├── engines.sh             # Sets up the image and voice engines and builds the host bridge
│   └── doctor.sh              # Environment and health diagnostics
├── internal/
│   ├── admission/             # Single-model GPU/inference lease controller
│   ├── applog/                # Recent log entries for the Logs page
│   ├── agent/ & agents/       # Agent runtime, 12-role catalog, planner & toolbox
│   ├── auth/                  # Password hashing, sessions & authenticator codes
│   ├── buffer/                # Posts to social channels through Buffer's MCP server
│   ├── chat/                  # Streaming generation manager & event ring
│   ├── config/                # Env & Docker secret config loader
│   ├── diagrams/              # Sandboxed page that draws Mermaid and draw.io text
│   ├── docs/                  # PDF/DOCX parsers & doc-runner client
│   ├── guardrails/            # Untrusted-content wrapping & strict JSON decoding
│   ├── httpapi/               # HTTP/SSE handlers and embedded ui.html
│   ├── hostbridge/ & hostengine/ # Bridge client, and the engine supervisor inside the bridge
│   ├── image/                 # Image model catalog, sd-server adapter, GIF encoder & progress
│   ├── jobs/ & jobrunner/     # Job search: rules, sources, schedule and digests
│   ├── legacy/                # Reads the chats of the earlier app for the import
│   ├── llm/                   # Routes each model to Ollama or a cloud API (Anthropic, OpenAI, compatible)
│   ├── mail/                  # Sends mail, and reads Mailpit for the inbox
│   ├── mcp/                   # Small MCP client (Streamable HTTP) and its OAuth sign-in
│   ├── policy/                # Tool & human-approval policy engine
│   ├── prompt/                # Context-window budgeting, recall of earlier messages & prompt assembly
│   ├── qr/                    # QR codes for authenticator setup
│   ├── skills/                # Slash commands that guide one reply
│   ├── store/                 # PostgreSQL pgx data layer
│   ├── voice/                 # Voice input checks & whisper-server adapter
│   ├── webauthn/              # Passkey verification
│   ├── remix/                 # Plans a new set from references, and reads the style of examples
│   ├── webtools/              # Hardened web fetcher & picture import
│   ├── webui/                 # Serves the build of web/ at /app/
│   └── workspace/             # Sandboxed workspace client/server
├── web/                       # The new app: React, Vite, TypeScript, service worker, browser tests
└── migrations/                # Embedded PostgreSQL schema migrations
```

---

## 📚 Additional Docs & License

- [docs/guide.md](docs/guide.md) — Complete Web & PWA user guide with examples for every feature (Ollama, OpenAI & Claude) and FAQs.
- [CLAUDE.md](CLAUDE.md) — Engineering rules, model-call constraints, and trust boundaries.
- [docs/images.md](docs/images.md) — Pictures, styles and GIFs: commands, numbers and prompts.
- [docs/buffer.md](docs/buffer.md) — Connect Buffer and post.
- [docs/phone.md](docs/phone.md) — Use the app on an iPhone: local certificate and Cloudflare Tunnel.
- [docs/pwa-plan.md](docs/pwa-plan.md) — Plan and progress of the React, Vite and TypeScript PWA.
- [docs/railway.md](docs/railway.md) — Cloud models, and running the gateway on Railway.
- [ARCHITECTURE.md](ARCHITECTURE.md) — What is built, with diagrams, and the long-term design plan.
- Licensed under the [MIT License](LICENSE). The Docker build adds the viewer of [draw.io](https://github.com/jgraph/drawio), which is under the Apache License 2.0.
