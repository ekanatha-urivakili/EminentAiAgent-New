export type GuideCategory = 'models' | 'chat' | 'skills' | 'agents' | 'create' | 'tools' | 'security';

export interface GuideExample {
  label: string;
  text: string;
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
    where: 'Chats tab (/app/) & Classic (/)',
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
      { label: 'Analyze an attached PDF or contract', kind: 'chat', text: 'Attach report.pdf, then ask: List all action items, owners, and deadlines mentioned in this document. If any deadline is missing, say so.' },
      { label: 'Inspect an attached UI screenshot or architecture diagram', kind: 'chat', text: 'Attach screenshot.png, then ask: Explain every component shown in this diagram and highlight potential single points of failure.' },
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
      'In the classic page top bar, click the ghost icon for a Temporary chat that is never saved to history.',
    ],
    examples: [
      { label: 'Search past technical decisions', kind: 'chat', text: 'In the Chats search bar, type: postgres migration OR passkey' },
    ],
  },
  {
    id: 'skills-code',
    category: 'skills',
    title: 'Code slash commands (/code-review, /security-review, /debug, /write-tests, /explain-code, /refactor)',
    summary: 'Type / in Chat to apply strict, grounded engineering prompts that never alter the cached system prefix.',
    where: 'Chat composer (PWA & Classic)',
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
      { label: '/refactor example', kind: 'chat', text: '/refactor if (role === "admin" || role === "owner") { if (active === true) { return true; } else { return false; } } else { return false; }' },
    ],
  },
  {
    id: 'skills-writing',
    category: 'skills',
    title: 'Writing & planning slash commands (/summarize, /rewrite, /translate, /plan)',
    summary: 'Fast, structured single-turn workflows for documents, clear prose, translations, and step-by-step plans.',
    where: 'Chat composer (PWA & Classic)',
    steps: [
      'Type /summarize, /rewrite, /translate, or /plan followed by your text (or attach a PDF/DOCX/TXT file for /summarize).',
      'Works identically with local Ollama models and OpenAI / Claude API keys.',
    ],
    examples: [
      { label: '/summarize example', kind: 'chat', text: '/summarize Attach meeting-notes.pdf or paste notes to extract the main takeaway, up to 5 key bullets, and open questions.' },
      { label: '/rewrite example', kind: 'chat', text: '/rewrite In order to facilitate the onboarding of new team members in a timely fashion, we are going to be scheduling a meeting next week.' },
      { label: '/translate example', kind: 'chat', text: '/translate Spanish: Your workspace edits always wait for your explicit approval before touching any file.' },
      { label: '/plan example', kind: 'chat', text: '/plan Migrate a single-region PostgreSQL app to zero-downtime schema migrations over 2 weeks.' },
    ],
  },
  {
    id: 'agents-read',
    category: 'agents',
    title: 'Read-only AI Agents (code-reviewer, security-auditor, debugger, architect, explorer, sql-reviewer, devops-reviewer)',
    summary: 'Multi-step agents that explore your mounted workspace via sandboxed read-only tools (list_directory, read_file, search_files, search_content) with Ollama, OpenAI, or Claude.',
    where: 'Agents tab (/app/agents), Classic Agents, or CLI (cmd/agent)',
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
    where: 'Agents tab (/app/agents), Classic Agents, or CLI (cmd/agent)',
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
    where: 'Create tab → Classic Chat (requires bash host/engines.sh)',
    steps: [
      'Set up local engines once on your Mac: bash host/engines.sh (and bash host/engines.sh video for GIFs/video), then run ./.start.sh.',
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
    summary: 'Publish pictures via Buffer OAuth, store reusable Space docs, organize chats into Projects with scoped instructions, track alerts in Dot, and dictate with Whisper.',
    where: 'More tab → Classic sections (Plugins, Space, Projects, Dot, Logs)',
    steps: [
      'Buffer: Open Plugins → Buffer → Connect (OAuth), then click any picture in a saved chat → Post to save as Draft or add to Queue. Models and agents can never post on your behalf.',
      'Space: Upload documents you reuse across multiple chats (specs, style guides, reference tables).',
      'Projects: Group related chats with project-specific instructions and Space files.',
      'Voice: With Whisper installed (host/engines.sh voice), click the microphone in the classic composer to transcribe locally, or use Read Aloud on replies.',
    ],
    examples: [
      { label: 'Buffer posting workflow', kind: 'config', text: '1. Plugins → Buffer → Connect\n2. Generate or attach images in a saved chat\n3. Click an image → Post → pick channel → Save as draft or Add to queue' },
      { label: 'Custom instructions example (Settings → Personalization)', kind: 'config', text: 'About me: Senior Go & TypeScript engineer building local-first web apps.\nHow to respond: Lead with direct answers and concrete code. Flag edge cases and assumptions concisely.' },
    ],
  },
  {
    id: 'security-pwa-deploy',
    category: 'security',
    title: 'Two-Step Verification, PWA install (iPhone & Mac), HTTPS, Tunnel & Railway',
    summary: 'Protect your account with TOTP or Touch ID / Face ID passkeys, install the PWA on your Home Screen or Dock, reach your Mac remotely, or deploy cloud-only to Railway.',
    where: 'More → Install this app · Classic Settings → Security · host/ scripts',
    steps: [
      'Security: Enable TOTP authenticator app and/or Passkeys (Touch ID / Face ID / security key) in Settings → Security, and save your 10 one-time recovery codes.',
      'Mac Dock install: Open http://localhost:5210/app/ in Safari (File → Add to Dock) or Chrome (install icon in address bar).',
      'iPhone at home (private LAN HTTPS): run bash host/https.sh && ./.start.sh --build, AirDrop secrets/tls/ca.crt to iPhone, trust it in Certificate Trust Settings, then Share → Add to Home Screen.',
      'iPhone anywhere: configure a Cloudflare Tunnel + Cloudflare Access policy, then run bash host/tunnel.sh https://chat.example.com && ./.start.sh --build.',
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
    a: 'Yes. In the PWA Agents tab (/app/agents), the Classic Agents view, and the CLI (cmd/agent -model anthropic/... or -model openai/...), you can pick any configured Ollama, Anthropic, OpenAI, Gemini, OpenRouter, or custom OpenAI-compatible model per run.',
    tags: ['agents', 'openai', 'claude', 'ollama', 'cli'],
  },
  {
    id: 'agent-approval',
    q: 'Why does an agent pause and ask for my approval?',
    a: 'By design, read-only workspace tools run automatically inside a network-less sandbox, while every file write (write_file) and external web request (web.fetch) requires your explicit confirmation bound to the exact tool arguments and step digest. While paused, the GPU lane is released immediately so other chats stay fast.',
    tags: ['agents', 'approval', 'security', 'hitl'],
  },
  {
    id: 'what-is-tainted',
    q: 'What does the "Tainted" badge mean on an agent run?',
    a: 'Once an agent reads untrusted external data (for example a fetched web page), the runtime marks the run as tainted and wraps external data in <untrusted_data> fences. This defends against indirect prompt injection by forcing human approval on every sensitive follow-up action.',
    tags: ['tainted', 'security', 'prompt injection', 'agents'],
  },
  {
    id: 'agents-not-enabled',
    q: 'Why do I see "Workspace runner is not active" on the Agents screen?',
    a: 'Workspace agents run inside the isolated workspace-runner container (profile: workspace). On your Mac, start with ./.start.sh (without --no-profiles). On hosted cloud servers like Railway, there is no mounted local repo, so use Chat slash commands (/code-review, /security-review, etc.) or run go run ./cmd/agent locally with your API key.',
    tags: ['agents', 'workspace-runner', 'railway', 'error'],
  },
  {
    id: 'cost-controls',
    q: 'How do I control spending when using OpenAI or Claude API keys?',
    a: 'Set CLOUD_MODELS to restrict which cloud models users can select, lower CLOUD_CONTEXT_TOKENS (default 128000) to cap history sent per turn, require SETUP_TOKEN on public deployments, and set a hard monthly spending limit in your OpenAI or Anthropic console.',
    tags: ['cost', 'billing', 'openai', 'claude', 'cloud_models'],
  },
  {
    id: 'pwa-vs-classic',
    q: 'What is the difference between /app/ (the PWA) and / (the Classic page)?',
    a: 'Both share the same account, chats, models, and Go backend. /app/ is the installable React/TypeScript PWA built for iPhone Home Screen and Mac Dock with native Chat, Streaming, Attachments, Search, Sharing, Agents, and this Guide. Create (images/GIFs/video), Space, Projects, Plugins/Buffer, Dot, Voice, and full Settings open smoothly in the Classic page with a one-tap "Back to the app" button.',
    tags: ['pwa', 'classic', 'app', 'iphone'],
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
    q: 'Why did a reply say only part of my file or older messages were included?',
    a: 'EminentAI never silently truncates prompts. When attached files or long chat history exceed the active model context window (or CLOUD_CONTEXT_TOKENS), prompt.Fit selects the most relevant passages and tells you exactly what was omitted.',
    tags: ['context', 'files', 'pdf', 'truncation'],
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
    a: 'Locally, reset emails go to Mailpit instead of the public internet. Run ./.start.sh --mailpit-ui (or compose.mailpit-ui.yaml) and open http://127.0.0.1:18025 to view the reset link, then close the Mailpit UI when finished.',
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
