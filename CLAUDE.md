# EminentAI Local

Local-first AI chat and agent app: a Go gateway in Docker, with Ollama running natively on macOS. It runs on one
16 GB Mac, so memory and model reloads are the scarcest resources. With an API key it can use cloud models instead, and
then also runs on Railway: see `docs/railway.md`.

## Docs that describe the target, not the code

- `ARCHITECTURE.md` section 0 is what is built; the rest is the plan. Not built: Eino, the MCP SDK, Tauri, `golang-migrate`.
  Check `go.mod` and the code before relying on it. When you depart from it on purpose, update it in the same change.
- `sqlc.yaml` exists, but nothing is generated. Queries are hand-written pgx in `internal/store`.
- `.agents/skills/go-ai-agent-architect/SKILL.md` holds the security and grounding standards. Read it before work on
  agents, tools or prompts. Its framework advice (Eino, sqlc) and its eval gate are not in use here;
  `bench/eval_hallucination.jsonl` has no runner.

## Commands

Go is not installed on the host, so run it in Docker. Database tests **skip silently** without `TEST_POSTGRES_DSN`,
and they **truncate `users`**, so only ever point it at this disposable database:

```bash
docker network create eai-test
docker run -d --name eai-test-pg --network eai-test -e POSTGRES_PASSWORD=test --tmpfs /var/lib/postgresql/data postgres:17-alpine

docker run --rm --network eai-test -v "$PWD":/src -w /src -v eai-test-go:/go -e GOCACHE=/go/cache -e GOFLAGS=-buildvcs=false \
  -e TEST_POSTGRES_DSN='postgres://postgres:test@eai-test-pg:5432/postgres?sslmode=disable' \
  golang:1.27 sh -c 'gofmt -l . && go vet ./... && go test -race -p 2 ./...'

docker rm -f eai-test-pg && docker network rm eai-test
```

`golang:1.27-alpine` is smaller, but cannot run `-race`.

## The running app holds real chats

- `docker compose up` in this folder is the user's own instance, on port 5210. Never run `down -v` on it, and never
  test against it.
- Try changes in a separate stack: `GATEWAY_PORT=5299 docker compose -p eai-verify up -d --build`, and afterwards
  `docker compose -p eai-verify down -v --rmi local`. The `-p` is what keeps the two apart.
- Migrations run when the gateway starts. Add a new numbered `.up.sql` and `.down.sql` pair; never edit an existing one.

## Rules for model calls

- Never send `num_ctx`: it makes Ollama reload the model. Size prompts with `ContextLength` instead.
- Keep `StaticSystemPreamble` free of dates, names and anything else that varies, and do not change earlier messages
  between turns. Ollama reuses its cache only up to the first changed byte. Per-turn content goes with the newest message.
- All model calls go through the router in `internal/llm`, in Ollama's types. `provider/model` goes to a cloud API, any
  other name stays local, and a key alone must never move local chats to a cloud.
- The cloud adapters drop `Options`, which are tuned for small local models. Schemas need `additionalProperties: false`
  and every property in `required`, or OpenAI and Anthropic refuse them.
- `llm.Error.Error()` is safe to log. `UserMessage()` can quote the provider, so show it only to the person who asked.
- Every use of the model or GPU takes a lease from `internal/admission`. Never hold a database transaction during one.
- Older messages that do not fit are searched by `internal/prompt/recall.go`. Like everything for one turn, they go with the newest message.
- Do not add a second resident model, such as one for embeddings, without asking. It evicts the chat model.
- When something does not fit in the context, report it through `prompt.Fit` so the page can say so. Never cut silently.

## Trust boundaries

- Buffer (`internal/buffer`) posts only what the user confirms in the page. Never give a model or an agent a way to reach it.
  Keep its addresses fixed in code. Test with `internal/buffer/buffertest`, never with a real account.
- Text from files, the web or tools reaches a prompt only through `guardrails.WrapUntrusted*`.
- Model output is untrusted too: decode it with `guardrails.DecodeStrictJSON`, and never build a shell command from it.
- The gateway can have an address on the network (`host/https.sh`) or the internet (`host/tunnel.sh`). Never put the key of the
  certificate authority or the tunnel token in a log, an argument or another container, and run neither script for the user.
- Diagrams are drawn only in the frame at `/diagrams/` (`internal/diagrams`): keep it sandboxed, without `allow-same-origin` or `connect-src`, and show
  its result only as an `<img>`. draw.io comes from one commit, named with checksums in `cmd/gateway/Dockerfile`; after changing it, run `web/e2e/run.sh`.
- Parse uploaded binary formats only in `doc-runner`, which has no network, secrets or mounts. Not in the gateway, and not
  in `workspace-runner`, which can write to the user's project.
- Agents reach only folders that the admin allowed (`workspace_folders`), below `WORKSPACE_ROOT`. Check the permission on every tool
  call (`grantedFolder` in `internal/httpapi`), not only when a run starts.
- Agent tool limits are enforced in Go (`internal/agents/toolbox.go`, `internal/policy`), never only in a prompt.
- Every query for user data filters by `user_id`. Another user's row is a 404, not a 403.
- Never log prompts, replies, file contents or secrets, including inside wrapped errors.

## Web pages

There are two until `docs/pwa-plan.md` step 6. New features go into the new app; the classic page gets fixes. `/` leads to the app, and `/?from=app` opens
the classic page. The app never asks the user to switch: build what is missing, or say that it is not there. Addresses with `#share=` and `#reset=` and
`/connect/buffer` must keep leading to the classic page: it reads them, and passes shared chats and the Buffer sign-in on to the app.

A new slash command goes into `internal/skills`, and also into `guideData.ts` and `docs/guide.md`. Try it with the real model.

`web/` is the new app at `/app/`: React, Vite, TypeScript. `internal/webui` serves it with a policy without inline scripts or
styles. Ask before adding an npm package, and pin exact versions. The service worker (`src/sw.ts`) caches only the files of the
build, never `/api/*`. `src/api/samples.json` holds real replies that both a Go test and a TypeScript test check; after an API
change, record it again with `UPDATE_SAMPLES=1` and the Go test `TestWebApp`. Node is not installed on the host either:

```bash
docker run --rm -v "$PWD/web":/web -w /web node:22-bookworm sh -c 'npm ci --ignore-scripts && npm test && npm run build'
bash web/e2e/run.sh   # disposable stack, fake model, WebKit and Chromium; not next to `go test -race`
```

`internal/httpapi/ui.html` is the classic page: no build step and no packages, embedded in the gateway, so rebuild to
see a change. Keep exactly one inline `<script>` and no `onclick=` attributes; the content security policy blocks others.
Insert model or user text with `textContent` or the existing `h()` and `renderMarkdown()`, never `innerHTML`.

## Done means

- The Go command above passes, and the two web commands if `web/` or the API changed, with a regression test for each bug fixed.
- A change to prompts or documents was also tried with the real model (`qwen3.5:4b`) in the separate stack. The fake
  model in the tests cannot show a wrong answer.
- Prefer the standard library. There are four direct dependencies; ask before adding a fifth.
