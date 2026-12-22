#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
PORT="$(sed -n 's/^GATEWAY_PORT=//p' .env 2>/dev/null || true)"
PORT="${PORT:-5210}"

echo "=== EminentAI Local Doctor ==="
echo "1. Checking secret files..."
for name in bridge_token mcp_token data_key pg_password redis_password; do
  if [ -f "secrets/${name}" ]; then
    echo "  [OK] secrets/${name}"
  else
    echo "  [MISSING] secrets/${name} (run: bash host/install.sh)"
  fi
done

echo "2. Checking Docker Compose config..."
if docker compose config --quiet; then echo "  [OK] compose.yaml valid"; else echo "  [WARN] compose.yaml invalid"; fi

echo "3. Checking running containers..."
docker compose ps || echo "  [WARN] Docker is not reachable"

echo "4. Checking Gateway health..."
curl -fsS --max-time 3 "http://127.0.0.1:${PORT}/api/health" && echo "" || echo "  [WARN] Gateway not reachable on 127.0.0.1:${PORT}"

echo "5. Checking Native Ollama (127.0.0.1:11434)..."
curl -fsS --max-time 2 http://127.0.0.1:11434/api/version && echo "" || echo "  [WARN] Native Ollama not reachable on 127.0.0.1:11434"

echo "6. Checking WORKSPACE_ROOT..."
ROOT="$(sed -n 's/^WORKSPACE_ROOT=//p' .env 2>/dev/null || true)"
if [ -d "${ROOT:-.}" ]; then echo "  [OK] ${ROOT:-.}"; else echo "  [WARN] ${ROOT} does not exist; agents cannot start"; fi
