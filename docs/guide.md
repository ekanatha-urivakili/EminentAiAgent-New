# EminentAI Web & PWA User Guide & FAQs

A complete feature-by-feature guide — with ready-to-run examples for **Ollama local models**, **OpenAI API keys**, and **Claude (Anthropic) API keys** — for the **app (`/app/`)**.

> **In-App Guide:** You can also search every feature, copy examples, and click **Try in Chat** or **Try in Agents** directly inside the app at **`/app/guide`** (or **More → Guide & FAQs**).

---

## Table of Contents

1. [Models & API Keys (Ollama, OpenAI, Claude, Gemini, OpenRouter, Custom)](#1-models--api-keys)
2. [Streaming Chat, Thinking, Branching & Model Comparison](#2-streaming-chat-thinking-branching--model-comparison)
3. [Document & Image Attachments (PDF, DOCX, Code, Photos)](#3-document--image-attachments)
4. [All 29 Text Slash Commands and Diagrams](#4-all-29-text-slash-commands-and-diagrams)
5. [All 12 Built-in AI Agents (App & CLI)](#5-all-12-built-in-ai-agents-app--cli)
6. [Create Studio: Images, Photo Edits, Styles, Remix, GIFs & Video](#6-create-studio-images-photo-edits-styles-remix-gifs--video)
7. [Instagram Carousel Studio (`/carousel`)](#7-instagram-carousel-studio-carousel)
8. [Post with Buffer (MCP OAuth)](#8-post-with-buffer-mcp-oauth)
9. [Space, Projects, Plugins, Dot Notifications, Voice & Search](#9-space-projects-plugins-dot-notifications-voice--search)
10. [Security, Two-Step Verification, PWA Install & Remote Access](#10-security-two-step-verification-pwa-install--remote-access)
11. [Frequently Asked Questions (FAQs)](#11-frequently-asked-questions-faqs)

---

## 1. Models & API Keys

EminentAI routes every model call through `internal/llm`:

- **Local Ollama models** have no provider prefix (e.g., `qwen3.5:4b`). Traffic stays strictly on your Mac.
- **Cloud API models** are named `provider/model` (e.g., `anthropic/claude-opus-5-6`, `openai/gpt-6.2-sol`, `gemini/...`, `openrouter/...`).
- **Privacy guarantee:** Setting an API key **never** moves local Ollama chats to the cloud. Both the PWA composer and Agents screen group models by provider and display a clear badge when a cloud provider will receive the prompt.

### Example: Run Ollama + OpenAI + Claude side by side

Add keys to `.env` (or pass `*_FILE` Docker secrets):

```dotenv
# Keep local Ollama running as default
OLLAMA_BASE_URL=http://host.docker.internal:11434
DEFAULT_MODEL=qwen3.5:4b

# Add OpenAI and/or Anthropic Claude API keys
OPENAI_API_KEY=sk-proj-...
ANTHROPIC_API_KEY=sk-ant-...

# Optional: Gemini, OpenRouter, or any OpenAI-compatible server (Groq, Mistral, DeepSeek, vLLM)
GEMINI_API_KEY=
OPENROUTER_API_KEY=
MODEL_API_BASE_URL=
MODEL_API_KEY=
MODEL_API_NAME=

# Optional cost controls
CLOUD_MODELS=anthropic/claude-opus-5-6,openai/gpt-6.2-sol
CLOUD_CONTEXT_TOKENS=64000
CLOUD_CONCURRENCY=8
```

Restart the gateway:

```bash
./.start.sh
```

### Example: Cloud-only mode (no Ollama / no GPU)

```dotenv
OLLAMA_BASE_URL=off
ANTHROPIC_API_KEY=sk-ant-...
DEFAULT_MODEL=anthropic/claude-opus-5-6
```

See [docs/railway.md](railway.md) for hosted Railway deployment steps.

---

## 2. Streaming Chat, Thinking, Branching & Model Comparison

- **Real-time SSE streaming**: Replies stream token-by-token and continue on the server even if you reload the page or switch tabs.
- **Think toggle**: Turns on reasoning traces when supported by the selected model (e.g., `qwen3.5:4b`, Claude adaptive thinking, OpenAI reasoning).
- **Compare models on the same turn**: Click **Answer again** (`↻`) on any reply and choose another model (e.g., compare local `qwen3.5:4b` against `anthropic/claude-opus-5-6` or `openai/gpt-6.2-sol`), then flip between versions with `< 1/2 >`.
- **Edit & branch**: Click **Edit** on any user message to create a new branch without losing the original replies.
- **Look back in a long chat**: Just ask, for example "what did I say about the staging server above?", or use `/recall`. When a chat no longer fits the model's context, the older messages are searched and the parts that match are given to the model. A note below the reply says how many messages were looked up or left out. Only the open chat is searched, and questions about order ("what did I ask before that?") are less reliable than questions about a topic.
- **Delete individual message**: Remove a single user or assistant turn cleanly (Anthropic role alternation is preserved automatically).
- **Share links**: Open the chat menu (`⋯`) → **Share** to freeze a read-only snapshot link you can revoke anytime.

### Example Use Case

1. Select `qwen3.5:4b` (Ollama), toggle **Think** on, and ask:
   > `Design a rate-limiter for a multi-tenant Go HTTP gateway. Compare token bucket vs sliding window in Redis and list failure modes.`
2. After it replies, click **Answer again → Use claude-opus-5-6** (or **gpt-6.2-sol**) to compare local vs cloud reasoning side by side.

---

## 3. Document & Image Attachments

Click **`+`**, drag-and-drop, or paste into the composer:

- **Documents** (up to 5 per message): PDF & `.docx` (up to 10 MB, parsed inside the network-less, read-only `doc-runner` container), plus plain text/code/Markdown/CSV/JSON/YAML (up to 1 MB).
- **Images** (up to 4 per message): PNG, JPEG, WebP, GIF (validated by magic-byte sniffing, never by file extension).
- **Transparent context fitting**: If files or history exceed the model context window, the reply explicitly reports which pages/excerpts were included — never silent truncation.

### Examples

- **PDF review**: Attach `architecture-rfc.pdf` and send:
  > `List every open risk, owner, and deadline mentioned in this RFC. If a deadline is missing, state that it is missing.`
- **Vision inspection**: Attach `ui-screenshot.png` (with a vision-capable model such as `qwen3.5:4b`, Claude, or OpenAI) and send:
  > `Identify accessibility issues in this screen: contrast, touch target sizing, and missing labels.`

---

## 4. All 29 Text Slash Commands and Diagrams

### Architecture and other diagrams

1. Type `/architecture` and describe the system. The reply starts with a diagram, drawn by the viewer of [draw.io](https://github.com/jgraph/drawio), and explains the parts, the main request, the decisions and the risks.
2. Ask for changes in plain words: `add a cache in front of the database`. You get the complete new diagram.
3. Click the picture to enlarge it. **Show text** shows the source. **draw.io** saves a `.drawio` file, which you can open and edit in draw.io.

`/diagram` draws other kinds, and any Mermaid block in a reply is drawn as well. Drawing happens on your machine: the text of a diagram is not sent to draw.io or anyone else. If a text cannot be drawn, you see the text and the reason.

### The commands

Type `/` in the chat box to pick a skill. Every skill adds its guidance to the newest message only (preserving Ollama KV-cache prefixes) and works with **Ollama**, **OpenAI**, and **Claude**.

| Command | Purpose | Ready-to-Use Example |
| --- | --- | --- |
| `/architecture` | Design a system: a diagram drawn with draw.io, then parts, request flow, decisions and risks | `/architecture a food delivery app with a web app, orders, payments and courier tracking` |
| `/diagram` | Flowchart, sequence, ER, state, class, Gantt chart or mind map | `/diagram a sequence of a login with a one-time code` |
| `/api-design` | Endpoints, bodies and errors | `/api-design a booking API for meeting rooms` |
| `/adr` | Write down a technical decision | `/adr use PostgreSQL or MongoDB for orders; two developers, reports matter` |
| `/threat-model` | What could go wrong, and the defense | `/threat-model a page where customers upload invoices as PDF` |
| `/sql` | Write or fix a query | `/sql orders(id, customer_id, total, created_at): the five best customers of each month` |
| `/regex` | Build or explain a pattern | `/regex match 2026-12-23 but not 2026-13-01` |
| `/commit-message` | Message from a diff | `/commit-message` *(followed by the diff)* |
| `/pull-request` | Title and description for reviewers | `/pull-request` *(followed by the diff or the commits)* |
| `/document-code` | Comments, or a README section | `/document-code` *(followed by the code)* |
| `/user-stories` | Stories with acceptance criteria | `/user-stories customers can save a cart and return to it later` |
| `/compare` | Weigh options and recommend one | `/compare Redis, NATS or PostgreSQL as a job queue; one server, 100 jobs a minute` |
| `/brainstorm` | Ideas that differ from each other | `/brainstorm names for a running club in Lisbon` |
| `/explain` | A topic in plain words | `/explain how a passkey works` |
| `/email` | Draft an email or a reply | `/email to a supplier: the delivery is two weeks late, ask for a date` |
| `/meeting-notes` | Decisions, tasks and open questions | `/meeting-notes` *(followed by notes or a transcript)* |
| `/proofread` | Fix mistakes, change nothing else | `/proofread Their are three thing we needs to discus.` |
| `/quiz` | Test yourself on a text or a topic | `/quiz the water cycle, 5 questions` |
| `/recall` | Look up what was said earlier in this chat | `/recall which port did we choose for staging?` |
| `/code-review` | Find correctness, concurrency & error bugs | `/code-review func getUser(db *sql.DB, id string) (*User, error) { row := db.QueryRow("SELECT name FROM users WHERE id = " + id); var u User; _ = row.Scan(&u.Name); return &u, nil }` |
| `/security-review` | Identify exploitable vulnerabilities (OWASP) | `/security-review app.get("/download", (req, res) => res.sendFile("/var/data/" + req.query.file));` |
| `/debug` | Trace error root cause + fix + verification | `/debug panic: assignment to entry in nil map` *(followed by code)* |
| `/write-tests` | Generate idiomatic unit & edge-case tests | `/write-tests func clamp(n, lo, hi int) int { if n < lo { return lo }; if n > hi { return hi }; return n }` |
| `/explain-code` | Step-by-step developer walkthrough | `/explain-code const debounced = (fn, ms) => { let t; return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); }; };` |
| `/refactor` | Behavior-preserving simplification | `/refactor if (role === "admin" || role === "owner") { return active === true; } return false;` |
| `/summarize` | Main point + up to 5 fact bullets + open items | `/summarize` *(attach `meeting-notes.pdf` or paste notes)* |
| `/rewrite` | Clearer, shorter prose keeping meaning & tone | `/rewrite In order to facilitate onboarding in a timely fashion, we will schedule a meeting next week.` |
| `/translate` | Accurate translation preserving formatting | `/translate Spanish: Your workspace edits always wait for your approval before modifying any file.` |
| `/plan` | Assumptions, numbered steps, risks & first step | `/plan Migrate a PostgreSQL service to zero-downtime schema migrations over 2 weeks.` |

---

## 5. All 12 Built-in AI Agents (App & CLI)

Open the **Agents** tab (`/app/agents`), or run `cmd/agent` from your terminal.

- **Allow a project folder first**: Agents see no files until you do.
  1. On the Mac, run `bash host/workspace.sh`, pick the folder that holds your projects, and run `./.start.sh`.
  2. In the app, open **Space → Project folders → Add folder**. Choose **Read only** for reviews, or **Read and change** for agents that write code.
  3. In **Agents**, choose the folder for the run. If a writing agent meets a read-only folder, the app asks for the permission before it starts.
- **Choose any model per run**: Pick a local **Ollama** model (`qwen3.5:4b`) OR a cloud model (**Anthropic Claude**, **OpenAI**, **Gemini**, **OpenRouter**, or custom) right from the model selector.
- **Hard security boundaries (enforced in Go)**:
  - Sandboxed `workspace-runner` (`network_mode: none`, mounts only `WORKSPACE_ROOT`, confined to the folder of the run, symlink-escape blocked, `.env`/`.ssh`/`.aws` denied).
  - Step budget, token budget (`60,000`), wall-clock budget (`10m`), and 3x identical-call loop detection.
  - **Human-in-the-Loop (HITL)**: Every `write_file` and `web.fetch` pauses for explicit **Approve / Reject** bound to `(step_id, action_digest)`, releasing the GPU lane immediately while waiting.
  - **Taint tracking**: Reading external web data marks the run **Tainted** and wraps content in `<untrusted_data>` delimiters.

| Agent ID | Tools | Approval | Ready-to-Use Example Goal |
| --- | --- | --- | --- |
| `engineer` | Read + `write_file` | Every write | `Add a helper validating non-empty config fields in internal/config and update its unit tests.` |
| `code-reviewer` | Read-only | None | `Review internal/policy for logic bugs, race conditions, and edge cases.` |
| `security-auditor` | Read-only | None | `Audit internal/httpapi for broken access control, SSRF, path traversal, and secret leaks.` |
| `debugger` | Read-only | None | `Trace how generation cancellation propagates from HTTP handler to the model stream.` |
| `test-writer` | Read + `write_file` | Every write | `Write focused unit tests covering boundary and error paths in internal/guardrails.` |
| `refactorer` | Read + `write_file` | Every write | `Simplify duplicated validation helpers in internal/httpapi without changing behavior.` |
| `architect` | Read-only | None | `Explain trust boundaries between gateway, doc-runner, workspace-runner, and host-bridge.` |
| `explorer` | Read-only | None | `Where are authentication sessions, MFA, and passkeys implemented? Cite exact file:line paths.` |
| `doc-writer` | Read + `write_file` | Every write | `Document all environment variables loaded by internal/config/config.go.` |
| `sql-reviewer` | Read-only | None | `Review migrations/ and internal/store for missing indexes, lock risks, and cascade behavior.` |
| `devops-reviewer` | Read-only | None | `Audit compose.yaml and Dockerfiles for container hardening, capabilities, and memory limits.` |
| `researcher` | Read + `web.fetch` | Every fetch | `Fetch https://ollama.com/library/qwen3.5 and summarize its context length and capabilities.` |

### CLI Examples (Ollama, Claude, and OpenAI)

```bash
# List all 12 built-in agents
go run ./cmd/agent -list

# Run with local Ollama
go run ./cmd/agent -agent code-reviewer -workspace . "review internal/policy for bugs"

# Run with Anthropic Claude API key
ANTHROPIC_API_KEY=sk-ant-... go run ./cmd/agent -agent security-auditor -model anthropic/claude-opus-5-6 -workspace . "audit internal/httpapi for SSRF or auth bypass"

# Run with OpenAI API key
OPENAI_API_KEY=sk-proj-... go run ./cmd/agent -agent architect -model openai/gpt-6.2-sol -workspace . "compare options for adding persistent agent checkpoints"
```

---

## 6. Create Studio: Images, Photo Edits, Styles, Remix, GIFs & Video

Set up native Apple Silicon engines once on your Mac:

```bash
bash host/engines.sh          # FLUX.2 Klein, Z-Image Turbo, Whisper (~9.7 GB)
bash host/engines.sh video    # Wan 2.1 GIFs & 5s videos (~6.5 GB)
./.start.sh
```

Everything here works in the app: pick a way to start in the **Create** tab, or type the command in any chat. A progress bar shows the work, **Stop** keeps what is done, and you can open other chats meanwhile. Keep the app itself open until the picture is ready.

| Use Case | Example Command |
| --- | --- |
| Single image | `/generate-image a calm alpine lake at dawn, warm watercolor, soft mist` |
| Image set (up to 6) | `/generate-image 4 images of Tokyo street corners at night in rain, 35mm film` |
| Edit an attached photo | *(attach photo)* `/generate-image make the background a sunlit Mediterranean courtyard` |
| Natural-language photo edit | *(attach photo)* `remove the sign in the background and brighten the sky` |
| Match style of 1–4 examples | *(attach 1–4 examples)* `/style-images 3 images of a mountain lighthouse` |
| Remix content into a new theme | *(attach 1–4 screenshots or paste link)* `/remix-images 4 images, vintage Swiss travel poster` |
| Looping GIFs (up to 3) | `/generate-gifs 2 GIFs of a red paper boat gently rocking on calm water, fixed camera, still background` |
| 5s portrait video (480×832) | `/generate-video warm steam rising slowly from a ceramic coffee cup by a rainy window` |

> **Tip:** `/style-images` and `/remix-images` use your chosen vision-capable chat model (Ollama `qwen3.5:4b`, OpenAI, or Claude) to analyze the examples, then render locally without copying faces or logos. See [docs/images.md](images.md).

---

## 7. Instagram Carousel Studio (`/carousel`)

Open **Create → Carousel Studio**, or visit `http://localhost:5210/carousel`.

- Draft 2–6 slides from:
  1. **My brief or source notes** — drafted with any selected **Ollama**, **OpenAI**, or **Claude** model.
  2. **Trending news (Google Trends)** — fetches regional RSS headlines (`CAROUSEL_NEWS_REGION`).
  3. **X trends** — fetches configured location trends (`CAROUSEL_X_WOEID` + `CAROUSEL_X_BEARER_TOKEN`).
- Customize **Editorial**, **Lined notebook**, **Midnight**, or **Minimal** themes and colors with zero extra model calls, then export numbered **1080 × 1350 PNG** slides. See [docs/carousel.md](carousel.md).

### Example Brief

```text
5 practical habits for safer Go microservices for backend engineers:
1. Context timeouts on every outbound call
2. Strict JSON decoding (DisallowUnknownFields)
3. Parameterized SQL queries
4. Race detector in CI
5. Least-privilege containers with cap_drop ALL
```

---

## 8. Post with Buffer (MCP OAuth)

1. Open **More → Plugins** → **Buffer** → **Connect** and sign in with OAuth. You return to **Plugins** in the app.
2. Open any image or GIF in a saved chat → **Post with Buffer**. The button is there once Buffer is connected.
3. Pick your social channel, write your caption, attach additional images from the message if desired, and choose **Save as a draft** or **Add to the queue**.

**Security boundary:** Only a human pressing the button in that dialog can publish. No LLM or agent can invoke Buffer. See [docs/buffer.md](buffer.md).

---

## 9. Space, Projects, Plugins, Dot Notifications, Voice & Search

- **Space** (`/app/space`): **Project folders** holds the permissions for agents. **Documents** holds reference files (specs, API contracts, style guides) for more than one chat: upload, search, and press **Use in chat**.
- **Projects**: Press **+** next to **Projects** in the chat list. The model gets a project's instructions with every message in its chats, after your personal ones. Move a chat with **⋯ → Move to project**. A project can have its own documents; a chat reads one after you press **Use in chat**.
- **Archive**: **⋯ → Archive** takes a chat out of the list. **Archived chats**, at the end of the list, opens or restores it.
- **Temporary chats**: In an empty new chat, press the ghost icon. The chat is not saved and is gone when you leave it. It can read pictures and documents, but not make pictures. A cloud model still receives the messages.
- **Plugins & Connectors**: Manage per-tool policies (`Read-only`, `Ask`, `Blocked`) and connect Buffer.
- **Dot** (**More → Dot**): Short notes to yourself, and from the app: new jobs that fit you, and agents that wait for your approval. Unread ones are counted on the **More** tab.
- **Voice**: Press the microphone in the message box, speak, and press it again. The text appears in the box for you to check. It needs `bash host/engines.sh voice` once, and an `https` address or `localhost`. The recording is turned into text on your Mac and not stored. The speaker below a reply reads it aloud with a voice of your device.
- **Full-Text Search**: Search across all saved chat messages from the Chats sidebar/list.
- **Logs**: Inspect recent app errors (admin view) and your own sign-ins, security events, and agent step audit trail.
- **Mail** (**More → Mail**): Mail that the app sent to your own address, such as password links and job digests. Opening one asks for your password or passkey if you signed in a while ago. Mail is kept until Mailpit restarts.

### Job search

**More → Jobs** finds jobs that fit you. It works with rules, not with a model.

1. Under **Your search**, enter job titles and skills. Place, pay, days since posting, kind of work and words to avoid are optional.
2. Under **Where it looks**, add a free key from [reed.co.uk/developers](https://www.reed.co.uk/developers/jobseeker), or import a JSON file with jobs. Your titles, skills and place are sent to Reed. A CV is optional and stays on your machine.
3. Press **Search now**. Each job shows its points out of 100, the reasons and the risks. **Report** saves the list as a Markdown file.
4. **Search every day** repeats this at a time you choose. New jobs that fit are noted in Dot, and by mail if you want.

A file for the import looks like this. Only `title` and `company` are required.

```json
[{ "title": "Go engineer", "company": "Example Ltd", "location": "Leeds", "url": "https://example.com/jobs/1", "description": "Go and PostgreSQL, hybrid" }]
```

### Chats from the earlier EminentAi app

```bash
bash host/import.sh path/to/eminentai.db you@example.com --images path/to/Generated_images          # only counts
bash host/import.sh path/to/eminentai.db you@example.com --images path/to/Generated_images --apply  # stores them
```

The app must be running and the account must exist. The old database is only read. You can run it again: a chat comes only once. Settings, passwords and agent runs of the old app are not imported.

---

## 10. Security, Two-Step Verification, PWA Install & Remote Access

- **Two-Step Verification (Settings → Security)**: Add a TOTP authenticator app and/or Passkeys (Touch ID, Face ID, or hardware security key) and store your 10 one-time recovery codes. Use `http://localhost:5210` (not `127.0.0.1`) or HTTPS for passkeys.
- **Install PWA on Mac Dock**: Visit `http://localhost:5210/app/` → Safari (**File → Add to Dock**) or Chrome (install icon in address bar).
- **Install PWA on iPhone**:
  - **At home (private Wi-Fi HTTPS)**: `bash host/https.sh && ./.start.sh --build`, AirDrop `secrets/tls/ca.crt` to your iPhone, enable trust in **Settings → General → About → Certificate Trust Settings**, then Safari **Share → Add to Home Screen**.
  - **Anywhere (Cloudflare Tunnel)**: Protect an address with Cloudflare Access, create a tunnel, then `bash host/tunnel.sh https://chat.example.com && ./.start.sh --build`.
  - Full walkthrough: [docs/phone.md](phone.md).

---

## 11. Frequently Asked Questions (FAQs)

### Do my local Ollama chats leave my Mac if I add an OpenAI or Claude API key?
No. Only requests explicitly using a `provider/model` name (e.g., `openai/gpt-6.2-sol`, `anthropic/claude-opus-5-6`) are sent to that cloud provider. Local models stay on `127.0.0.1:11434`.

### Can I mix Ollama, OpenAI, and Claude in the same chat or across different agent runs?
Yes. Switch models in the composer anytime, click **Answer again → Use <other model>** to compare replies side-by-side, and select any local or cloud model per run in **Agents** (`/app/agents`, or `cmd/agent -model ...`).

### Why does an agent pause for approval, and what does "Tainted" mean?
Read-only tools run inside a network-less sandbox without interruption. Every `write_file` and `web.fetch` requires explicit human approval bound to the exact arguments and action digest (and frees the GPU lane while waiting). If an agent reads external web data, it is marked **Tainted** to defend against indirect prompt injection by forcing strict approval on sensitive follow-up steps.

### Why does it say "Agents cannot reach your project folders"?
The folder service is not running, or macOS does not let it read. Most often the folder in `WORKSPACE_ROOT` was moved or renamed: run `bash host/workspace.sh`, pick it again, and run `./.start.sh`. If macOS refuses, allow Docker in **System Settings → Privacy & Security → Files and Folders**. `bash host/doctor.sh` names the problem. On cloud servers like Railway there are no project folders: use Chat slash commands (`/code-review`, `/security-review`, `/debug`, etc.) or run `go run ./cmd/agent` locally with your API key.

### What can an agent see, and how do I take a permission back?
Only the folder you picked for the run, and never `.env` files or keys in it. Remove the folder in **Space → Project folders**, or set it to **Read only**; that applies at once, also to a run that has started. Only the admin account can allow folders.

### How do I reach the app from my iPhone, away from home?
With a Cloudflare Tunnel. You need a Cloudflare account and a domain on it. [The steps, and what to do when it does not work](phone.md#anywhere-with-a-cloudflare-tunnel), are in the phone guide and in the app under **More → Guide & FAQs** (search for "tunnel").

### How do I cap OpenAI / Claude API costs?
Set `CLOUD_MODELS` to allow only specific models, lower `CLOUD_CONTEXT_TOKENS` (default `128000`), keep `SETUP_TOKEN` set on any network-exposed gateway, and configure a monthly spending cap in your provider dashboard.

### What is the classic page, and do I need it?
No. It is the earlier page of this app. Everything it does is in the app now, and the app never sends you there. Only links from password mails still open in it. Both use the same account and chats.

### Why is a diagram shown as text?
The text is not valid, or the kind is not supported; the reason is below it. Ask "fix the diagram", or use a larger model. If every diagram shows as text, the gateway was built without its Dockerfile: run `./.start.sh --build`.

### Can the model see everything I wrote earlier?
It sees as much of the chat as fits its context, and local models load with a small one. Older messages are searched for what you ask about. If something is not found, use its words, or `/recall` with a few of them. The note below the reply says what was left out.

### Does the PWA cache my private chats offline?
No. The service worker (`web/src/sw.ts`) caches only static build assets — never `/api/*`, messages, uploads, or files. Signing out deletes the app cache too.

### Why don't passkeys work on `http://127.0.0.1:5210`?
WebAuthn forbids passkeys on bare IP addresses. Use `http://localhost:5210` on your Mac or your `https://` address on iPhone.

### How do I view local password-reset emails?
If you are signed in on another device, open **More → Mail** there. Otherwise start with `./.start.sh --mailpit-ui` (or `compose.mailpit-ui.yaml`), open `http://127.0.0.1:18025`, then return to `docker compose up -d` when finished so Mailpit is closed again.

### How do I troubleshoot common errors?
- **`refused the API key` (401)**: Check the exact environment variable named in the message (`ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, etc.).
- **`does not offer this model` (404)**: Choose another model or verify `DEFAULT_MODEL`.
- **`out of credit or over its limit` (402/429)**: Add credit or check rate limits in your provider console.
- **`host not allowed` (421)**: Set `PUBLIC_URL` (or redeploy on Railway after changing your domain).
- **Run full health diagnostics**: `bash host/doctor.sh`.
