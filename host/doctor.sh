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

echo "6. Checking the project folder..."
bash host/workspace.sh check || true
if [ -n "$(docker compose --profile workspace ps --status running -q workspace-runner 2>/dev/null)" ]; then
  echo "  [OK] The folder service is running"
else
  echo "  [WARN] The folder service is not running, so agents cannot start. Run ./.start.sh"
fi

echo "7. Checking images and voice input..."
HOME_DIR="${ENGINE_HOME:-$HOME/Library/Application Support/EminentAI}"
if [ ! -x "$HOME_DIR/bin/host-bridge" ]; then
  echo "  [--] Not set up. To add them: bash host/engines.sh"
elif [ -f secrets/bridge_token ]; then
  # The token goes in through stdin, so that it does not show up in the process list.
  printf 'header = "Authorization: Bearer %s"\n' "$(cat secrets/bridge_token)" \
    | curl -fsS --max-time 2 -K - http://127.0.0.1:5211/v1/status || echo "  [WARN] Host bridge not reachable; run ./.start.sh"
fi
