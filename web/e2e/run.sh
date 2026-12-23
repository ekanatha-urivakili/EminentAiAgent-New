#!/usr/bin/env bash
# Builds the gateway and tests the web app in WebKit and Chromium. Everything here is disposable, and has
# nothing to do with the instance on port 5210. Arguments go to Playwright, for example: -g "two people"
# PROJECTS=phone runs one browser, and SKIP_BUILD=1 uses the image of the last run.
set -euo pipefail
cd "$(dirname "$0")/../.."
N=eai-e2e
clean() { docker rm -f $N-gateway $N-model $N-pg >/dev/null 2>&1 || true; docker network rm $N >/dev/null 2>&1 || true; }
trap clean EXIT
clean
[ -n "${SKIP_BUILD:-}" ] || docker build -q -f cmd/gateway/Dockerfile -t $N-gateway . >/dev/null
docker network create $N >/dev/null
docker run -d --name $N-pg --network $N -e POSTGRES_PASSWORD=test --tmpfs /var/lib/postgresql/data postgres:17-alpine >/dev/null
docker run -d --name $N-model --network $N -v "$PWD/web/e2e:/e2e:ro" node:22-alpine node /e2e/fake-ollama.mjs >/dev/null
for _ in $(seq 1 60); do docker exec $N-pg pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1 && break; sleep 0.5; done
docker run -d --name $N-gateway --network $N -e PUBLIC_URL=http://localhost:8080 -e CLIENT_IP_HEADER=X-Test-IP -e DEFAULT_MODEL=fake:1b -e OLLAMA_BASE_URL=http://$N-model:11434 \
  -e DATABASE_URL='postgres://postgres:test@'$N'-pg:5432/postgres?sslmode=disable' $N-gateway >/dev/null
for _ in $(seq 1 60); do docker exec $N-gateway /gateway healthcheck 2>/dev/null && break; sleep 0.5; done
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
