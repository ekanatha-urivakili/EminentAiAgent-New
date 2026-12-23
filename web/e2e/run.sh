#!/usr/bin/env bash
# Builds the gateway and the workspace runner, and tests the web app in WebKit and Chromium. Everything here
# is disposable, and has nothing to do with the instance on port 5210. Arguments go to Playwright, for example: -g "two people"
# PROJECTS=phone runs one browser, and SKIP_BUILD=1 uses the image of the last run.
set -euo pipefail
cd "$(dirname "$0")/../.."
N="${E2E_NAME:-eai-e2e}" # a second checkout needs its own name, or each run removes the containers of the other
projects="$(mktemp -d)" # what WORKSPACE_ROOT is in the real app
clean() { docker rm -f $N-gateway $N-runner $N-model $N-pg $N-mail >/dev/null 2>&1 || true; docker network rm $N >/dev/null 2>&1 || true; docker volume rm $N-ipc >/dev/null 2>&1 || true; }
trap 'clean; rm -rf "$projects"' EXIT
clean
if [ -z "${SKIP_BUILD:-}" ]; then
  docker build -q -f cmd/workspace-runner/Dockerfile -t $N-runner . >/dev/null &
  docker build -q -f cmd/gateway/Dockerfile -t $N-gateway . >/dev/null
  wait $!
fi
for project in phone phone-chromium desktop; do # one folder for each browser
  mkdir -p "$projects/demo-$project/src" "$projects/classic-$project"
  echo 'The demo code is 4711.' | tee "$projects/demo-$project/notes.txt" > "$projects/classic-$project/notes.txt"
done
chmod -R a+rwX "$projects" # the runner is another user
docker network create $N >/dev/null
docker run -d --name $N-pg --network $N -e POSTGRES_PASSWORD=test --tmpfs /var/lib/postgresql/data postgres:17-alpine >/dev/null
docker run -d --name $N-mail --network $N axllent/mailpit:v1.21.8 >/dev/null
docker run -d --name $N-model --network $N -v "$PWD/web/e2e:/e2e:ro" node:22-alpine node /e2e/fake-ollama.mjs >/dev/null
for _ in $(seq 1 60); do docker exec $N-pg pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1 && break; sleep 0.5; done
docker run -d --name $N-runner --network none --read-only -v $N-ipc:/run/eai-ipc -v "$projects:/workspace" -e RUNNER_SOCKET=/run/eai-ipc/runner.sock -e WORKSPACE_ROOT=/workspace $N-runner >/dev/null
docker run -d --name $N-gateway --network $N -v $N-ipc:/run/eai-ipc -e WORKSPACE_RUNNER_SOCK=/run/eai-ipc/runner.sock -e WORKSPACE_HOST_ROOT=/Users/me/Projects -e PUBLIC_URL=http://localhost:8080 -e CLIENT_IP_HEADER=X-Test-IP -e SMTP_HOST=$N-mail -e MAILPIT_URL=http://$N-mail:8025 -e DATA_KEY=only-for-these-tests-0123456789abcdef -e DEFAULT_MODEL=fake:1b -e OLLAMA_BASE_URL=http://$N-model:11434 -e IMAGE_BACKEND_URL=http://$N-model:11434 \
  -e DATABASE_URL='postgres://postgres:test@'$N'-pg:5432/postgres?sslmode=disable' $N-gateway >/dev/null
for _ in $(seq 1 60); do docker exec $N-gateway /gateway healthcheck 2>/dev/null && break; sleep 0.5; done
# Only an admin may open folders. Each browser has its own, because an account can run only a few agents at once.
docker run --rm --network container:$N-gateway node:22-alpine node -e "Promise.all(['phone', 'phone-chromium', 'desktop'].map((name) => fetch('http://localhost:8080/api/auth/register', { method: 'POST', headers: { 'Content-Type': 'application/json', Origin: 'http://localhost:8080' }, body: JSON.stringify({ email: 'admin-' + name + '@example.com', password: 'password1' }) }))).then((all) => process.exit(all.every((r) => r.ok) ? 0 : 1))"
docker exec $N-pg psql -qU postgres -c "UPDATE users SET is_admin = true WHERE email LIKE 'admin-%'"
version="$(sed -n 's/.*"@playwright\/test": "\(.*\)".*/\1/p' web/package.json)"
# One container for each browser, side by side. They share the gateway, but no account.
logs="$(mktemp -d)"
pids=()
for project in ${PROJECTS:-phone phone-chromium desktop}; do
  docker run --rm --ipc=host --network container:$N-gateway -v "$PWD/web:/web" -w /web "mcr.microsoft.com/playwright:v$version-noble" \
    npx playwright test --project="$project" --output="test-results/$project" "$@" >"$logs/$project" 2>&1 &
  pids+=($!)
done
failed=0
for pid in "${pids[@]}"; do wait "$pid" || failed=1; done
cat "$logs"/*
rm -rf "$logs"
exit $failed
