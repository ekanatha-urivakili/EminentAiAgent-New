export type GuideCategory = 'models' | 'chat' | 'skills' | 'agents' | 'create' | 'tools' | 'security';

export interface GuideExample {
  label: string;
  text: string;
  /** Optional ready-to-send prompt text when `text` includes extra instructions (e.g. "Attach file, then ask: ..."). */
  prompt?: string;
  kind: 'chat' | 'agent' | 'shell' | 'config';
  agent?: string;
}

export interface GuideItem {
  id: string;
  category: GuideCategory;
  title: string;
  summary: string;
  where: string;
  steps: string[];
  examples: GuideExample[];
  note?: string;
}

export interface FAQItem {
  id: string;
  q: string;
  a: string;
  /** Shown as a numbered list below the answer. */
  steps?: string[];
  /** Commands for the Mac, with a button to copy them. */
  code?: string;
  tags: string[];
}

export const AGENT_EXAMPLES: Record<string, string> = {
  engineer: 'Add a helper function to validate non-empty configuration fields and update its unit tests.',
  'code-reviewer': 'Review internal/policy for logic bugs, race conditions, or missed edge cases.',
  'security-auditor': 'Audit internal/httpapi for broken access control, path traversal, SSRF, or secret leaks.',
  debugger: 'Trace why a cancelled chat generation could leave a branch busy and identify the exact root cause.',
  'test-writer': 'Write focused unit tests covering boundary and error paths in internal/guardrails.',
  refactorer: 'Simplify duplicated request validation helpers in internal/httpapi without changing behavior.',
  architect: 'Explain how EminentAI routes between local Ollama models and cloud APIs and weigh trade-offs.',
  explorer: 'Where are authentication sessions, MFA, and passkeys implemented? Cite exact file:line paths.',
  'doc-writer': 'Summarize every HTTP API endpoint exposed by internal/httpapi/server.go into a clean reference.',
  'sql-reviewer': 'Review migrations/ for missing indexes, unsafe locks, or cascading delete issues.',
  'devops-reviewer': 'Review compose.yaml and cmd/gateway/Dockerfile for container hardening and memory limits.',
  researcher: 'Fetch https://ollama.com/library/qwen3.5 and summarize its context length and capabilities.',
};

export const CATEGORIES: { id: 'all' | GuideCategory | 'faq'; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'models', label: 'Ollama & API Keys' },
  { id: 'chat', label: 'Chat & Files' },
  { id: 'skills', label: 'Slash Skills' },
  { id: 'agents', label: '12 AI Agents' },
  { id: 'create', label: 'Create & Carousel' },
  { id: 'tools', label: 'Buffer, Space & More' },
  { id: 'security', label: 'Security & PWA' },
  { id: 'faq', label: 'FAQs' },
];

export const GUIDE_ITEMS: GuideItem[] = [
  {
    id: 'local-ollama',
    category: 'models',
    title: 'Local models with Ollama (100% private)',
    summary: 'Run chats, document analysis, vision, and all 12 agents completely offline on your Mac with zero API cost.',
    where: 'Model menu in Chat & Agents · Default on Mac',
    steps: [
      'Install Ollama natively on macOS and pull a model (for example qwen3.5:4b, which supports chat, vision, and thinking).',
      'Start the full stack with ./.start.sh and open http://localhost:5210/app/.',
      'Pick any model without a provider prefix in the model menu — your prompts and files never leave your Mac.',
    ],
    examples: [
      { label: 'Pull default model & start locally', kind: 'shell', text: 'ollama pull qwen3.5:4b\n./.start.sh' },
      { label: 'Test local chat', kind: 'chat', text: 'Summarize the trade-offs between PostgreSQL JSONB and normalized columns in 5 bullets.' },
    ],
  },
  {
    id: 'cloud-keys',
    category: 'models',
    title: 'OpenAI, Claude (Anthropic), Gemini & OpenRouter API keys',
    summary: 'Use frontier cloud models alongside Ollama — or run without Ollama at all — in Chat, Slash Skills, Agents, Remix, and Carousel Studio.',
    where: '.env or Docker secret files · Model menu groups by provider',
    steps: [
      'Add ANTHROPIC_API_KEY, OPENAI_API_KEY, GEMINI_API_KEY, OPENROUTER_API_KEY, or MODEL_API_BASE_URL + MODEL_API_KEY + MODEL_API_NAME to .env.',
      'Restart the gateway (docker compose up -d). Ollama stays the default so local chats never silently move to the cloud.',
      'Select anthropic/... or openai/... from the model picker in Chat, Agents, or Carousel Studio. The UI clearly shows which provider receives the request.',
      'Optional cost controls: set CLOUD_MODELS to an allow-list, CLOUD_CONTEXT_TOKENS (default 128000), or OLLAMA_BASE_URL=off for cloud-only mode.',
    ],
    examples: [
      {
        label: '.env with Ollama + OpenAI + Claude',
        kind: 'config',
        text: 'ANTHROPIC_API_KEY=sk-ant-...\nOPENAI_API_KEY=sk-proj-...\nCLOUD_CONTEXT_TOKENS=64000\n# Optional allow-list:\n# CLOUD_MODELS=anthropic/claude-opus-5-6,openai/gpt-6.2-sol',
      },
      {
        label: 'Run CLI agent with Claude or OpenAI',
        kind: 'shell',
        text: 'ANTHROPIC_API_KEY=sk-ant-... go run ./cmd/agent -agent code-reviewer -model anthropic/claude-opus-5-6 "review internal/policy"\nOPENAI_API_KEY=sk-proj-... go run ./cmd/agent -agent architect -model openai/gpt-6.2-sol "explain how routing works"',
      },
    ],
    note: 'A configured API key never switches local Ollama chats to the cloud. Every provider/model request shows its provider badge before you send.',
  },
  {
    id: 'chat-streaming',
    category: 'chat',
    title: 'Streaming chat, Thinking mode, branching & model comparison',
    summary: 'Real-time SSE streaming that survives page reloads, optional reasoning trace (Think), message editing, version switching, and model-to-model regeneration.',
    where: 'Chats tab',
    steps: [
      'Pick an Ollama, OpenAI, or Claude model in the composer and toggle Think when the model supports reasoning.',
      'Send your prompt. You can press Stop at any time, reload the page mid-stream, or switch tabs without losing the reply.',
      'Click Answer again on any assistant message to try another model (for example compare local qwen3.5:4b vs anthropic/claude-opus-5-6) and flip between versions with < 1/2 >.',
      'Edit any earlier user message to branch the conversation without deleting previous replies, or delete a single message cleanly.',
    ],
    examples: [
      { label: 'Reasoning prompt with Think enabled', kind: 'chat', text: 'Design a rate-limiter for a multi-tenant Go HTTP gateway. Compare token bucket vs sliding window in Redis and list failure modes.' },
    ],
  },
  {
    id: 'attachments-vision',
    category: 'chat',
    title: 'PDF, Word (.docx), code & image attachments',
    summary: 'Attach up to 5 documents (PDF, DOCX, TXT, MD, CSV, JSON, code) and up to 4 images per message. Binary docs are extracted inside a network-less sandbox (doc-runner).',
    where: 'Plus (+) button, drag-and-drop, or paste in Chat',
    steps: [
      'Click + (or drag/paste) to attach PDFs (up to 10 MB), Word files, plain text/code (up to 1 MB), or PNG/JPEG/WebP photos.',
      'If a long document or chat exceeds the model context window, the gateway reports exactly which pages or excerpts were included rather than cutting silently.',
      'For images, pick a vision-capable model (such as local qwen3.5:4b, Claude, or OpenAI).',
    ],
    examples: [
      {
        label: 'Analyze an attached PDF or contract',
        kind: 'chat',
        text: 'Attach report.pdf, then ask: List all action items, owners, and deadlines mentioned in this document. If any deadline is missing, say so.',
        prompt: 'List all action items, owners, and deadlines mentioned in this document. If any deadline is missing, say so.',
      },
      {
        label: 'Inspect an attached UI screenshot or architecture diagram',
        kind: 'chat',
        text: 'Attach screenshot.png, then ask: Explain every component shown in this diagram and highlight potential single points of failure.',
        prompt: 'Explain every component shown in this diagram and highlight potential single points of failure.',
      },
    ],
  },
  {
    id: 'search-share-temp',
    category: 'chat',
    title: 'Full-text search, pin, archive, temporary chats & share links',
    summary: 'Find past answers across all chats, pin key threads, run off-the-record temporary chats, or freeze a read-only public share link.',
    where: 'Chats list & Chat options menu (⋯)',
    steps: [
      'Use the Search box in Chats to run PostgreSQL full-text search across every saved message.',
      'Open the chat menu (⋯) to Rename, Pin to top, Archive, Delete, or Share a frozen read-only snapshot link (revokable any time).',
      'Archived chats are at the end of the chat list. Open one to read it, or press Restore.',
      'In an empty new chat, press the ghost icon for a Temporary chat. It is not saved, and it is gone when you leave it. A cloud model still receives the messages.',
    ],
    examples: [
      { label: 'Search past technical decisions', kind: 'config', text: 'In the Chats search bar, type: postgres migration OR passkey' },
    ],
  },
  {
    id: 'diagrams',
    category: 'skills',
    title: 'Architecture designs and diagrams (/architecture, /diagram)',
    summary: 'Describe a system and get a draw.io diagram in the chat, with the parts, the main request, decisions and risks. Mermaid in any reply is drawn too.',
    where: 'Chat composer',
    steps: [
      'Type /architecture and describe the system: who uses it, and what it has to do.',
      'Ask for changes in plain words, such as "add a cache in front of the database". You get the complete new diagram.',
      'Click the picture to enlarge it. Show text shows the source, and draw.io saves a file that draw.io can open and edit.',
      'Use /diagram for a flowchart, sequence, data model, states, classes, Gantt chart or mind map.',
    ],
    examples: [
      { label: 'Design a system', kind: 'chat', text: '/architecture a food delivery app with a web app, orders, payments and courier tracking' },
      { label: 'Draw a sequence', kind: 'chat', text: '/diagram a sequence of a login with a one-time code' },
      { label: 'Draw a data model', kind: 'chat', text: '/diagram an ER diagram for a library with books, members and loans' },
      { label: '/api-design example', kind: 'chat', text: '/api-design a booking API for meeting rooms' },
      { label: '/adr example', kind: 'chat', text: '/adr use PostgreSQL or MongoDB for orders; two developers, reports matter' },
      { label: '/threat-model example', kind: 'chat', text: '/threat-model a page where customers upload invoices as PDF' },
    ],
    note: 'Diagrams are drawn on your own machine, by the open source viewer of draw.io. A small local model can place an arrow wrongly, so read a diagram before you rely on it.',
  },
  {
    id: 'recall',
    category: 'chat',
    title: 'Look up earlier messages in a long chat (/recall)',
    summary: 'When a chat no longer fits the context of the model, the older messages are searched, and the parts that match your question are given to it again.',
    where: 'Any saved or temporary chat',
    steps: [
      'Just ask, for example: what did I say about the staging server above?',
      'Or type /recall and a few words of what you look for.',
      'The note below a reply says how many earlier messages were looked up, and how many were left out.',
    ],
    examples: [{ label: '/recall example', kind: 'chat', text: '/recall which port did we choose for the staging server?' }],
    note: 'Only the open chat is searched. For other chats, use the search box in Chats.',
  },
  {
    id: 'skills-code',
    category: 'skills',
    title: 'Code slash commands (/code-review, /debug, /sql, /commit-message and more)',
    summary: 'Type / in Chat to apply strict, grounded engineering prompts that never alter the cached system prefix.',
    where: 'The message box of a chat',
    steps: [
      'Type / in the message box and pick a skill with arrow keys or tap.',
      'Paste code, a diff, an error traceback, or attach a source file right after the command.',
      'Every skill instructs the model to cite exact lines and state clearly when required context is missing.',
    ],
    examples: [
      { label: '/code-review example', kind: 'chat', text: '/code-review func getUser(db *sql.DB, id string) (*User, error) { row := db.QueryRow("SELECT name FROM users WHERE id = " + id); var u User; _ = row.Scan(&u.Name); return &u, nil }' },
      { label: '/security-review example', kind: 'chat', text: '/security-review app.get("/download", (req, res) => res.sendFile("/var/data/" + req.query.file));' },
      { label: '/debug example', kind: 'chat', text: '/debug panic: assignment to entry in nil map\n\nvar cache map[string]string\nfunc put(k, v string) { cache[k] = v }' },
      { label: '/write-tests example', kind: 'chat', text: '/write-tests func clamp(n, lo, hi int) int { if n < lo { return lo }; if n > hi { return hi }; return n }' },
      { label: '/explain-code example', kind: 'chat', text: '/explain-code const debounced = (fn, ms) => { let t; return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); }; };' },
      { label: '/sql example', kind: 'chat', text: '/sql orders(id, customer_id, total, created_at): the five best customers of each month' },
      { label: '/regex example', kind: 'chat', text: '/regex match 2026-12-23 but not 2026-13-01' },
      { label: '/commit-message example', kind: 'chat', text: '/commit-message\n-  timeout: 5000\n+  timeout: 10000 // slow networks' },
      { label: '/pull-request example', kind: 'chat', text: '/pull-request Adds a retry with backoff to the payment client and a test for it.' },
      { label: '/document-code example', kind: 'chat', text: '/document-code func clamp(n, lo, hi int) int { return max(lo, min(n, hi)) }' },
      { label: '/refactor example', kind: 'chat', text: '/refactor if (role === "admin" || role === "owner") { if (active === true) { return true; } else { return false; } } else { return false; }' },
    ],
  },
  {
    id: 'skills-writing',
    category: 'skills',
    title: 'Writing, planning & learning slash commands (/summarize, /email, /compare, /quiz and more)',
    summary: 'Fast, structured single-turn workflows for documents, clear prose, translations, and step-by-step plans.',
    where: 'The message box of a chat',
    steps: [
      'Type / and pick a command, then add your text, or attach a file for /summarize.',
      'Works identically with local Ollama models and OpenAI / Claude API keys.',
    ],
    examples: [
      { label: '/summarize example', kind: 'chat', text: '/summarize Attach meeting-notes.pdf or paste notes to extract the main takeaway, up to 5 key bullets, and open questions.' },
      { label: '/rewrite example', kind: 'chat', text: '/rewrite In order to facilitate the onboarding of new team members in a timely fashion, we are going to be scheduling a meeting next week.' },
      { label: '/translate example', kind: 'chat', text: '/translate Spanish: Your workspace edits always wait for your explicit approval before touching any file.' },
      { label: '/plan example', kind: 'chat', text: '/plan Migrate a single-region PostgreSQL app to zero-downtime schema migrations over 2 weeks.' },
      { label: '/user-stories example', kind: 'chat', text: '/user-stories customers can save a cart and return to it later' },
      { label: '/compare example', kind: 'chat', text: '/compare Redis, NATS or PostgreSQL as a job queue; one server, 100 jobs a minute' },
      { label: '/brainstorm example', kind: 'chat', text: '/brainstorm names for a running club in Lisbon' },
      { label: '/email example', kind: 'chat', text: '/email to a supplier: the delivery is two weeks late, ask for a date' },
      { label: '/meeting-notes example', kind: 'chat', text: '/meeting-notes Ana: we ship on Friday. Ben: I test the export until Thursday. Who tells support? Open.' },
      { label: '/proofread example', kind: 'chat', text: '/proofread Their are three thing we needs to discus.' },
      { label: '/explain example', kind: 'chat', text: '/explain how a passkey works' },
      { label: '/quiz example', kind: 'chat', text: '/quiz the water cycle, 5 questions' },
    ],
  },
  {
    id: 'agents-read',
    category: 'agents',
    title: 'Read-only AI Agents (code-reviewer, security-auditor, debugger, architect, explorer, sql-reviewer, devops-reviewer)',
    summary: 'Multi-step agents that explore a project folder you allow, via sandboxed read-only tools (list_directory, read_file, search_files, search_content) with Ollama, OpenAI, or Claude.',
    where: 'Agents tab (/app/agents), or CLI (cmd/agent)',
    steps: [
      'Open the Agents tab, select a read-only role, and choose Ollama (local) or an OpenAI / Claude model.',
      'Describe your goal or click Use example, then click Run agent.',
      'Watch each tool step live. Read-only tools run automatically inside the network-less workspace-runner container and cannot modify files.',
    ],
    examples: [
      { label: 'Code Reviewer', kind: 'agent', agent: 'code-reviewer', text: 'Review internal/policy for correctness bugs, race conditions, and edge cases.' },
      { label: 'Security Auditor', kind: 'agent', agent: 'security-auditor', text: 'Audit internal/httpapi for injection, SSRF, path traversal, and access control flaws.' },
      { label: 'Debugger', kind: 'agent', agent: 'debugger', text: 'Trace how generation cancellation propagates from HTTP handler to Ollama/cloud stream.' },
      { label: 'Software Architect', kind: 'agent', agent: 'architect', text: 'Explain the trust boundaries between gateway, doc-runner, workspace-runner, and host-bridge.' },
      { label: 'Codebase Explorer', kind: 'agent', agent: 'explorer', text: 'Where are cloud API keys loaded and routed to Anthropic and OpenAI? Cite file:line.' },
      { label: 'Database Reviewer', kind: 'agent', agent: 'sql-reviewer', text: 'Review migrations/ and internal/store for missing indexes and lock safety.' },
      { label: 'DevOps Reviewer', kind: 'agent', agent: 'devops-reviewer', text: 'Audit compose.yaml and Dockerfiles for privilege drops, memory budgets, and secret handling.' },
    ],
  },
  {
    id: 'agents-write-web',
    category: 'agents',
    title: 'Write & Web AI Agents with Human Approval (engineer, test-writer, refactorer, doc-writer, researcher)',
    summary: 'Agents that propose file edits or public web fetches — every write_file and web.fetch pauses for your explicit Approve/Reject with exact payload preview.',
    where: 'Agents tab (/app/agents), or CLI (cmd/agent)',
    steps: [
      'Pick engineer, test-writer, refactorer, doc-writer, or researcher and choose Ollama, OpenAI, or Claude.',
      'When the agent proposes write_file or web.fetch, the run pauses (releasing the GPU lane immediately) and shows the exact arguments and policy reason.',
      'Review the diff/content or URL and click Approve or Reject. If external web data is read, the run is marked Tainted and enforces strict approval for every subsequent sensitive action.',
    ],
    examples: [
      { label: 'Software Engineer', kind: 'agent', agent: 'engineer', text: 'Add a concise comment documenting maxPageBytes in internal/agents/toolbox.go.' },
      { label: 'Test Writer', kind: 'agent', agent: 'test-writer', text: 'Write edge-case unit tests for cleanFileName in internal/httpapi.' },
      { label: 'Refactorer', kind: 'agent', agent: 'refactorer', text: 'Simplify repetitive error switches in internal/httpapi/agent_handlers.go while keeping behavior identical.' },
      { label: 'Documentation Writer', kind: 'agent', agent: 'doc-writer', text: 'Document all environment variables read in internal/config/config.go.' },
      { label: 'Web Researcher', kind: 'agent', agent: 'researcher', text: 'Fetch https://ollama.com/library/qwen3.5 and summarize its supported modalities and sizes.' },
    ],
    note: 'Agent tool allow-lists, 3x loop detection, step/token/time budgets, symlink containment, and secret-path denies (.env, .ssh, .aws) are enforced in Go — never just in prompts.',
  },
  {
    id: 'create-images',
    category: 'create',
    title: 'Generate images, photo edits, style matching & remix sets',
    summary: 'Local FLUX.2 Klein & Z-Image Turbo image creation on your Mac, with natural-language photo editing, /style-images, /remix-images, and text cards.',
    where: 'Create tab, or any chat (requires bash host/engines.sh)',
    steps: [
      'Set up local engines once on your Mac: bash host/engines.sh (and bash host/engines.sh video for GIFs/video), then run ./.start.sh.',
      'Start in the Create tab, or type the command in any chat. Stop keeps what is done. You can open other chats meanwhile, but keep the app open.',
      'Generate 1 to 6 pictures with /generate-image, or attach a photo and type plain instructions like "make the background a sunny beach".',
      'Attach 1–4 style examples and use /style-images to draw a new subject in that visual aesthetic without copying faces or logos.',
      'Attach 1–4 screenshots (or paste a public link) and use /remix-images to turn the content into a fresh themed set with captions.',
    ],
    examples: [
      { label: 'Generate a single picture', kind: 'chat', text: '/generate-image a calm alpine lake at dawn, warm watercolor, soft mist' },
      { label: 'Generate a 4-image batch', kind: 'chat', text: '/generate-image 4 images of Tokyo street corners at night in rain, cinematic 35mm' },
      { label: 'Edit an attached photo', kind: 'chat', text: '/generate-image make the background a sunlit Mediterranean courtyard' },
      { label: 'Match style of attached examples', kind: 'chat', text: '/style-images 3 images of a lighthouse on a rocky cliff' },
      { label: 'Remix screenshots into a new theme', kind: 'chat', text: '/remix-images 4 images, vintage Swiss travel poster' },
    ],
  },
  {
    id: 'create-gifs-video-carousel',
    category: 'create',
    title: 'Looping GIFs, short videos & Instagram Carousel Studio',
    summary: 'Create 2-second looping GIFs (/generate-gifs), 5-second portrait videos (/generate-video), and 1080×1350 Instagram carousels (/carousel).',
    where: 'Create tab & /carousel',
    steps: [
      'Run bash host/engines.sh video once on your Mac for GIFs and 5s Wan 2.1 portrait videos.',
      'For GIFs, name one subject and one repeating motion (up to 3 GIFs per message; optional attached style examples).',
      'Open Carousel Studio (/carousel) to draft 2–6 slides from your brief, Google Trends news, or configured X trends using Ollama, OpenAI, or Claude, switch themes, and export 1080×1350 PNGs.',
    ],
    examples: [
      { label: 'Looping GIF prompt', kind: 'chat', text: '/generate-gifs 2 GIFs of a red paper boat gently rocking on calm water, fixed camera, still background' },
      { label: 'Short portrait video prompt', kind: 'chat', text: '/generate-video warm steam rising slowly from a ceramic coffee cup on a wooden table by a rainy window' },
      { label: 'Carousel Studio brief', kind: 'config', text: 'Open /carousel → Source: My brief → 5 slides → Brief:\n"5 practical habits for safer Go microservices for backend engineers: context timeouts, strict JSON decoding, parameterized SQL, race detector in CI, and least-privilege containers."' },
    ],
  },
  {
    id: 'buffer-space-projects',
    category: 'tools',
    title: 'Post with Buffer, Space files, Projects, Plugins, Dot & Voice',
    summary: 'Publish pictures via Buffer OAuth, store reusable Space docs, organize chats into Projects with scoped instructions, keep notes in Dot, and dictate with Whisper.',
    where: 'Space tab · Chat list → Projects · More tab → Dot, Plugins, Logs',
    steps: [
      'Buffer: Open More → Plugins → Buffer → Connect (OAuth). Then open any picture of a saved chat → Post with Buffer, and save it as a draft or add it to the queue. Models and agents can never post on your behalf.',
      'Space → Project folders: allow the folders that agents may read or change.',
      'Space → Documents: upload what you reuse across chats (specs, style guides, reference tables), then press Use in chat.',
      'Projects: Press + next to Projects in the chat list. The model gets the instructions of a project with every message in its chats. Move a chat with ⋯ → Move to project. Documents of a project are read when you press Use in chat.',
      'Dot (More → Dot): short notes to yourself, and from the app about new jobs and agents that wait for you. Unread ones are counted on the More tab.',
      'Voice: press the microphone in the message box, speak, and press it again. It needs host/engines.sh voice once, and https or localhost. The speaker below a reply reads it aloud.',
    ],
    examples: [
      { label: 'Buffer posting workflow', kind: 'config', text: '1. Plugins → Buffer → Connect\n2. Generate or attach images in a saved chat\n3. Open a picture → Post with Buffer → pick channel → Save as draft or Add to queue' },
      { label: 'Custom instructions example (Settings → Personalization)', kind: 'config', text: 'About me: Senior Go & TypeScript engineer building local-first web apps.\nHow to respond: Lead with direct answers and concrete code. Flag edge cases and assumptions concisely.' },
    ],
  },
  {
    id: 'jobs-mail-import',
    category: 'tools',
    title: 'Job search, Mail, and chats from the earlier app',
    summary: 'Find jobs that fit you, by hand or every day, read the mail that the app sent you, and bring your chats from the earlier EminentAi app.',
    where: 'More tab → Jobs, Mail · host/import.sh',
    steps: [
      'Jobs → Your search: enter job titles and skills. Place, pay, days since posting and words to avoid are optional. Matching uses rules, not a model.',
      'Where it looks: add a free Reed key, or import a JSON file with jobs. Your titles, skills and place are sent to Reed. A CV is optional and stays on your machine.',
      'Search now: each job shows its points out of 100, the reasons and the risks. Report saves the list as a Markdown file.',
      'Search every day: new jobs that fit are noted in Dot, and by mail if you want.',
      'Mail: password links and job digests that the app sent to your own address. Nobody else sees them, not even the admin.',
      'Earlier app: run host/import.sh on the Mac. It only counts until you add --apply, and a chat comes only once.',
    ],
    examples: [
      { label: 'A file for “Import jobs”', kind: 'config', text: '[{ "title": "Go engineer", "company": "Example Ltd", "location": "Leeds",\n   "url": "https://example.com/jobs/1", "description": "Go and PostgreSQL, hybrid" }]' },
      { label: 'Count what an import would bring', kind: 'shell', text: 'bash host/import.sh path/to/eminentai.db you@example.com --images path/to/Generated_images' },
      { label: 'Import the chats', kind: 'shell', text: 'bash host/import.sh path/to/eminentai.db you@example.com --images path/to/Generated_images --apply' },
    ],
  },
  {
    id: 'security-pwa-deploy',
    category: 'security',
    title: 'Two-Step Verification, PWA install (iPhone & Mac), HTTPS, Tunnel & Railway',
    summary: 'Protect your account with TOTP or Touch ID / Face ID passkeys, install the PWA on your Home Screen or Dock, reach your Mac remotely, or deploy cloud-only to Railway.',
    where: 'More → Install this app · More → Settings → Security · host/ scripts',
    steps: [
      'Security: Enable TOTP authenticator app and/or Passkeys (Touch ID / Face ID / security key) in Settings → Security, and save your 10 one-time recovery codes.',
      'Mac Dock install: Open http://localhost:5210/app/ in Safari (File → Add to Dock) or Chrome (install icon in address bar).',
      'iPhone at home (private LAN HTTPS): run bash host/https.sh && ./.start.sh --build, AirDrop secrets/tls/ca.crt to iPhone, trust it in Certificate Trust Settings, then Share → Add to Home Screen.',
      'iPhone anywhere: protect an address with Cloudflare Access, make a Cloudflare Tunnel, then run host/tunnel.sh. The FAQ “How do I reach the app from my iPhone anywhere” below has every step.',
      'Railway (no GPU): deploy with DATABASE_URL, REDIS_URL, ANTHROPIC_API_KEY or OPENAI_API_KEY, SETUP_TOKEN, and DATA_KEY.',
    ],
    examples: [
      { label: 'Enable local HTTPS for iPhone on home Wi-Fi', kind: 'shell', text: 'bash host/https.sh\n./.start.sh --build' },
      { label: 'Enable Cloudflare Tunnel for remote access', kind: 'shell', text: 'bash host/tunnel.sh https://chat.example.com\n./.start.sh --build' },
      { label: 'Check system health & diagnostics', kind: 'shell', text: 'bash host/doctor.sh' },
    ],
    note: 'Never share secrets/tls/ca.key or secrets/data_key. Keep SETUP_TOKEN configured whenever your gateway is reachable on Wi-Fi or the internet.',
  },
];

export const FAQ_ITEMS: FAQItem[] = [
  {
    id: 'ollama-vs-cloud',
    q: 'If I add an OpenAI or Claude API key, do my local Ollama chats go to the cloud?',
    a: 'No. Adding ANTHROPIC_API_KEY or OPENAI_API_KEY never changes local Ollama chats. Only models with a provider prefix (such as anthropic/claude-opus-5-6 or openai/gpt-6.2-sol) leave your Mac, and the composer and Agents screen always show the active provider before you send.',
    tags: ['privacy', 'ollama', 'openai', 'claude', 'api key'],
  },
  {
    id: 'switch-models-mid-chat',
    q: 'Can I switch between Ollama, OpenAI, and Claude inside the same conversation?',
    a: 'Yes! Pick another model from the model menu at any time, or click Answer again on an assistant reply to regenerate that exact turn with a different model and compare versions side by side.',
    tags: ['models', 'ollama', 'openai', 'claude', 'compare'],
  },
  {
    id: 'agents-cloud-models',
    q: 'Can the 12 built-in AI agents use OpenAI or Claude API keys instead of Ollama?',
    a: 'Yes. In the Agents tab (/app/agents) and the CLI (cmd/agent -model anthropic/... or -model openai/...), you can pick any configured Ollama, Anthropic, OpenAI, Gemini, OpenRouter, or custom OpenAI-compatible model per run.',
    tags: ['agents', 'openai', 'claude', 'ollama', 'cli'],
  },
  {
    id: 'agent-approval',
    q: 'Why does an agent pause and ask for my approval?',
    a: 'Reading inside a folder that you allowed needs no further question. Every change to a file and every web request does: you see the exact file and its new content, or the address, and nothing happens until you press Approve. While it waits, your other chats can use the model.',
    tags: ['agents', 'approval', 'permission', 'security', 'hitl'],
  },
  {
    id: 'what-is-tainted',
    q: 'What does the "Tainted" badge mean on an agent run?',
    a: 'Once an agent reads untrusted external data (for example a fetched web page), the runtime marks the run as tainted and wraps external data in <untrusted_data> fences. This defends against indirect prompt injection by forcing human approval on every sensitive follow-up action.',
    tags: ['tainted', 'security', 'prompt injection', 'agents'],
  },
  {
    id: 'agents-folder',
    q: 'How do I let agents review or change code in my existing projects?',
    a: 'Permission has two steps. On the Mac you choose the folder that holds your projects; the app cannot see anything outside it. In the app you then allow single project folders, for reading or for changes.',
    steps: [
      'On the Mac, open Terminal in the EminentAI folder and run the commands below. A folder window opens: pick the folder with your projects, for example Documents/GitHub.',
      'If macOS asks whether Docker may access the folder, allow it.',
      'In the app, open Space → Project folders → Add folder, and open the project.',
      'Choose Read only for reviews and questions, or Read and change for writing code, and press Allow.',
      'Open Agents, pick the project folder and a role such as code-reviewer or engineer, and describe the goal.',
    ],
    code: 'bash host/workspace.sh\n./.start.sh',
    tags: ['agents', 'space', 'folder', 'directory', 'permission', 'access', 'code review', 'workspace', 'project'],
  },
  {
    id: 'agents-not-enabled',
    q: 'Why does it say “Agents cannot reach your project folders”?',
    a: 'The folder service on the Mac is not running, or macOS does not let it read. Most often the folder with your projects was moved or renamed, so the app still looks in the old place. Choose it again and restart. host/doctor.sh names the problem if that does not help. On a server such as Railway there are no project folders: use /code-review in a chat instead.',
    code: 'bash host/workspace.sh\n./.start.sh\nbash host/doctor.sh',
    tags: ['agents', 'workspace-runner', 'folder', 'offline', 'railway', 'error'],
  },
  {
    id: 'folder-macos-permission',
    q: 'macOS does not let the app read my folder. Where is that setting?',
    a: 'Documents, Desktop, Downloads and iCloud Drive are protected by macOS, and Docker needs permission for them.',
    steps: [
      'Open System Settings → Privacy & Security → Files and Folders.',
      'Find Docker and turn on the folder that holds your projects.',
      'Restart Docker Desktop, then run ./.start.sh again.',
      'If a file is only in iCloud, right-click the project in Finder and choose Keep Downloaded.',
    ],
    code: 'bash host/workspace.sh check',
    tags: ['macos', 'privacy', 'permission', 'docker', 'icloud', 'documents', 'folder', 'access'],
  },
  {
    id: 'folder-safety',
    q: 'What can an agent see, and how do I take a permission back?',
    a: 'Only the folder that you picked for the run. Agents never open files with passwords and keys, such as .env, and they cannot run commands or use the network from there. Remove a folder in Space → Project folders, or set it to Read only, and it applies at once, also to an agent that is running. Only the admin account, normally the first one, can allow folders, because the files belong to the owner of the Mac. With a cloud model, the parts that an agent reads are sent to that provider.',
    tags: ['agents', 'folder', 'permission', 'remove', 'revoke', 'admin', 'security', 'privacy'],
  },
  {
    id: 'cost-controls',
    q: 'How do I control spending when using OpenAI or Claude API keys?',
    a: 'Set CLOUD_MODELS to restrict which cloud models users can select, lower CLOUD_CONTEXT_TOKENS (default 128000) to cap history sent per turn, require SETUP_TOKEN on public deployments, and set a hard monthly spending limit in your OpenAI or Anthropic console.',
    tags: ['cost', 'billing', 'openai', 'claude', 'cloud_models'],
  },
  {
    id: 'pwa-vs-classic',
    q: 'What is the classic page, and do I need it?',
    a: 'No. It is the earlier page of this app. Everything it does is in the app now, and the app never sends you there. Only links from password mails still open in it. Both use the same account and chats.',
    tags: ['pwa', 'classic', 'app', 'iphone'],
  },
  {
    id: 'diagram-text',
    q: 'Why is a diagram shown as text?',
    a: 'Its text is not valid, or the kind is not supported; the reason is below it. Ask the model to fix the diagram, or answer again with a larger model. If no diagram is ever drawn, build the app again with ./.start.sh --build.',
    tags: ['diagram', 'mermaid', 'draw.io', 'architecture', 'error'],
  },
  {
    id: 'iphone-options',
    q: 'How can I use the app on my iPhone?',
    a: 'There are two ways, and you can use both. At home, host/https.sh gives the app a private address on your Wi-Fi, and only your devices can read the traffic. Anywhere else, a Cloudflare Tunnel gives it an address on the internet; that needs a Cloudflare account and a domain. The Mac has to be awake and running the app in both cases, because the models, chats and files stay on it.',
    tags: ['iphone', 'phone', 'mobile', 'tunnel', 'cloudflare', 'wifi', 'https', 'remote'],
  },
  {
    id: 'tunnel-setup',
    q: 'How do I reach the app from my iPhone anywhere, with a Cloudflare Tunnel?',
    a: 'You need a Cloudflare account and a domain that Cloudflare manages. Replace chat.example.com with your own address. Do the steps in this order, so that the sign-in page is never open to strangers.',
    steps: [
      'In the Cloudflare dashboard, open Zero Trust → Access controls → Applications → Create new application → Self-hosted and private. Add the public hostname chat.example.com and an Allow policy that includes only your own email address.',
      'Go to Networking → Tunnels → Create Tunnel and give it a name. Cloudflare shows an install command. Copy it, but do not run it: the app brings its own connector.',
      'On the Mac, open Terminal in the EminentAI folder and run the commands below. Paste the install command when the script asks. It keeps only the token, and does not show it.',
      'Back in Cloudflare, continue when the tunnel is connected. Then open the tunnel → Routes → Add route → Published application. Enter chat.example.com and the service URL http://gateway:8080. Add nothing else to this tunnel.',
      'On the iPhone, open https://chat.example.com/app/ in Safari, pass the Cloudflare check and sign in with your EminentAI account.',
      'Tap Share → Add to Home Screen, keep Open as Web App on, and tap Add.',
      'Turn on two-step verification in Settings → Security, because this address is on the internet.',
    ],
    code: 'bash host/tunnel.sh https://chat.example.com\n./.start.sh --build',
    tags: ['iphone', 'phone', 'tunnel', 'cloudflare', 'remote', 'internet', 'domain', 'access', 'zero trust', 'home screen'],
  },
  {
    id: 'tunnel-domain',
    q: 'Do I need my own domain for the tunnel? Can I use a free trycloudflare.com address?',
    a: 'You need a domain on Cloudflare, bought there or moved to its name servers. Quick tunnels on trycloudflare.com do not work here: they do not carry Server-Sent Events, which deliver a reply while it is written, and Cloudflare means them for testing only. Use one level below the domain, such as chat.example.com. An address like chat.home.example.com needs an extra certificate. Without a domain, use the address on your own Wi-Fi.',
    tags: ['tunnel', 'cloudflare', 'domain', 'quick tunnel', 'trycloudflare', 'free'],
  },
  {
    id: 'tunnel-safety',
    q: 'Is the tunnel safe, and can Cloudflare read my chats?',
    a: 'No port is opened on your router, and with an Access policy only your own email address gets as far as the sign-in page. New accounts also need the SETUP_TOKEN from .env on the Mac. But Cloudflare decrypts the traffic on the way, so it could read your chats, and the project files that an agent shows you. If that must not happen, use the address on your own Wi-Fi only. Anyone with the tunnel token can connect in place of your Mac, so never share it.',
    tags: ['tunnel', 'cloudflare', 'security', 'privacy', 'access', 'token', 'setup_token'],
  },
  {
    id: 'tunnel-code',
    q: 'Cloudflare asks for a code or a login, but no email arrives. What now?',
    a: 'Cloudflare says that a code was sent even when the address is not allowed, so first compare it with the Allow policy, letter by letter. New Cloudflare accounts may also not offer codes by email until you add that way to sign in. A code works for 10 minutes.',
    steps: [
      'In Zero Trust, open Access controls → Applications, and check the email address in the Allow policy.',
      'Open Integrations → Identity providers → Add new identity provider → One-time PIN.',
      'Ask for a new code and look in the spam folder.',
    ],
    tags: ['tunnel', 'cloudflare', 'access', 'pin', 'code', 'email', 'login'],
  },
  {
    id: 'tunnel-errors',
    q: 'What do error 1033, error 502 or “host not allowed” mean on my tunnel address?',
    a: 'Error 1033: the Mac is not connected. Wake it, start the app with ./.start.sh and look at the status under Networking → Tunnels; some networks block the outgoing port 7844. Error 502: the tunnel works but does not find the app, so the service URL must be exactly http://gateway:8080. “Host not allowed”: the address in Cloudflare and the one you gave to host/tunnel.sh differ; run the script again with the right one. The log of the connector says more, for example when the token is not valid.',
    code: 'docker compose -f compose.yaml -f compose.tunnel.yaml logs cloudflared',
    tags: ['tunnel', 'cloudflare', 'error', '1033', '502', '7844', 'host not allowed', 'troubleshooting'],
  },
  {
    id: 'tunnel-session',
    q: 'The app on my iPhone suddenly says that the Mac cannot be reached. Why?',
    a: 'Either the Mac sleeps, or your Cloudflare Access session has ended; it lasts 24 hours unless you change it. Close the app, open it again and pass the check. To be asked less often, choose a longer Session Duration in the Access application, up to one month. To keep the Mac awake while it is plugged in, open System Settings → Battery → Options and prevent automatic sleeping when the display is off.',
    tags: ['tunnel', 'iphone', 'offline', 'sleep', 'session', 'access', 'cloudflare'],
  },
  {
    id: 'tunnel-passkey',
    q: 'Do my account, passkey and agents work through the tunnel?',
    a: 'Your account, chats and allowed project folders are the same everywhere, and you can approve an agent’s changes from the phone. You sign in once for each address, and a passkey works only on the address where you made it, so add another one on the phone. Links in password reset emails lead to localhost: open them on the Mac.',
    tags: ['tunnel', 'iphone', 'passkey', 'agents', 'account', 'sign in'],
  },
  {
    id: 'tunnel-off',
    q: 'How do I turn the tunnel off again?',
    a: 'Run the command below. It stops the connector and deletes the token from the Mac. Then delete the tunnel in the Cloudflare dashboard, which makes the token worthless. Your chats are not affected.',
    code: 'bash host/tunnel.sh off',
    tags: ['tunnel', 'cloudflare', 'stop', 'disable', 'remove'],
  },
  {
    id: 'pwa-offline',
    q: 'Does the PWA work offline, and does it cache my private chats?',
    a: 'For privacy, the service worker caches ONLY the app shell assets — never /api/*, messages, files, or pictures. When offline or when your Mac is asleep, the app opens cleanly and shows a status message without exposing cached chat data.',
    tags: ['pwa', 'offline', 'service worker', 'privacy'],
  },
  {
    id: 'passkey-localhost',
    q: 'Why do Touch ID / Face ID passkeys work on localhost but not on 127.0.0.1?',
    a: 'Browsers enforce the WebAuthn specification, which forbids passkeys on bare IP addresses. Always open http://localhost:5210 (or your https:// address from host/https.sh or host/tunnel.sh) to register and use passkeys.',
    tags: ['passkeys', 'touch id', 'face id', 'localhost', 'mfa'],
  },
  {
    id: 'images-voice-mac',
    q: 'Why do image generation, GIFs, video, and voice input need a Mac?',
    a: 'Those features run native local engines (stable-diffusion.cpp and whisper.cpp) via cmd/host-bridge on your Mac host so they can use Apple Silicon memory and shut down cleanly when idle. Run bash host/engines.sh (and bash host/engines.sh video) once to install them.',
    tags: ['images', 'gifs', 'video', 'voice', 'host-bridge'],
  },
  {
    id: 'context-notice',
    q: 'Why does a note say that only part of my file, or not all earlier messages, were included?',
    a: 'A model reads only as much as fits its context, and local models load with a small one. The newest messages always go first. Files and older messages are searched for what you ask about, and the note says what was looked up, shortened or left out. If something was not found, ask again with the words you used then, or use /recall. A new chat for a new topic keeps answers better.',
    tags: ['context', 'files', 'pdf', 'truncation', 'memory', 'recall', 'history', 'forgot'],
  },
  {
    id: 'buffer-safety',
    q: 'Can an AI model or agent post to my social media via Buffer by itself?',
    a: 'Never. Buffer is strictly human-initiated from the picture viewer Post dialog. No chat model, skill, or agent has access to Buffer tools, and disabling or setting the Buffer plugin to Read-only blocks posting on the server.',
    tags: ['buffer', 'social', 'security', 'mcp'],
  },
  {
    id: 'password-reset',
    q: 'How do local password reset emails work?',
    a: 'Locally, reset emails go to Mailpit instead of the public internet. If you are signed in on another device, open More → Mail there. Otherwise run ./.start.sh --mailpit-ui (or compose.mailpit-ui.yaml) and open http://127.0.0.1:18025 to view the reset link, then close the Mailpit UI when finished.',
    tags: ['password', 'reset', 'mailpit', 'auth'],
  },
  {
    id: 'cloud-errors',
    q: 'What do cloud API errors like "refused the API key" or "host not allowed" mean?',
    a: '"Refused the API key" (401) means the env var named in the error has an invalid or revoked key. "Does not offer this model" (404) means your provider account cannot access that model ID. "Host not allowed" means your domain changed after startup — set PUBLIC_URL or redeploy.',
    tags: ['errors', 'troubleshooting', '401', '404', 'railway'],
  },
  {
    id: 'data-backup-preserve',
    q: 'How do I keep my chats safe while updating or testing?',
    a: 'Never run docker compose down -v on the default eminentai-local stack (port 5210) — that deletes your PostgreSQL volume. Always back up secrets/data_key together with your database (it encrypts TOTP secrets and Buffer OAuth tokens). For testing changes, use a separate project: GATEWAY_PORT=5299 docker compose -p eai-verify up -d --build.',
    tags: ['backup', 'docker', 'data_key', 'testing'],
  },
];
