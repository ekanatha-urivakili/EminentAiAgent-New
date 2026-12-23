#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_DIR"

# --- Options ---
BUILD_FLAG=""
ENABLE_MAILPIT_UI=0
ENABLE_PROFILES=1

usage() {
  cat <<'EOF'
Usage: ./.start.sh [options]

Starts all EminentAI Local services, verifies Docker and Ollama status,
and frees any conflicting host ports before starting.

Options:
  --build         Rebuild the Docker images and the host bridge before starting
  --mailpit-ui    Also expose the Mailpit web UI (compose.mailpit-ui.yaml)
  --no-profiles   Start only core services (skip workspace-runner and mcp-runner)
  -h, --help      Show this help message
EOF
}

for arg in "$@"; do
  case "$arg" in
    --build) BUILD_FLAG="--build" ;;
    --mailpit-ui) ENABLE_MAILPIT_UI=1 ;;
    --no-profiles) ENABLE_PROFILES=0 ;;
    -h|--help) usage; exit 0 ;;
    *)
      echo "[ERROR] Unknown option: $arg" >&2
      usage >&2
      exit 1
      ;;
  esac
done

# --- Helpers ---
notify() {
  local title="$1"
  local message="$2"
  if [[ "$(uname -s)" == "Darwin" ]] && command -v osascript >/dev/null 2>&1; then
    osascript -e "display notification \"${message//\"/\\\"}\" with title \"${title//\"/\\\"}\"" >/dev/null 2>&1 || true
  fi
}

read_env_var() {
  local key="$1"
  local default_val="$2"
  local val=""
  if [[ -f ".env" ]]; then
    val="$(sed -n "s/^${key}=//p" .env | tail -n 1 | sed 's/[[:space:]]*#.*$//' | tr -d '\r')"
  fi
  if [[ -n "$val" ]]; then
    printf '%s' "$val"
  else
    printf '%s' "$default_val"
  fi
}

free_port() {
  local port="$1"
  local label="$2"

  # 1. Stop any Docker containers publishing this host port (never kill Docker Desktop itself).
  local container_ids
  container_ids="$(docker ps --filter "publish=${port}" --format '{{.ID}}' 2>/dev/null || true)"
  if [[ -n "$container_ids" ]]; then
    echo "  [PORT ${port}] Stopping Docker container(s) currently bound to ${label} port ${port}..."
    while IFS= read -r cid; do
      [[ -z "$cid" ]] && continue
      local cname
      cname="$(docker ps --filter "id=${cid}" --format '{{.Names}}' 2>/dev/null || echo "$cid")"
      echo "    -> docker stop ${cname} (${cid})"
      docker stop "$cid" >/dev/null
    done <<< "$container_ids"
  fi

  # 2. Terminate any remaining non-Docker local processes listening on this port.
  local pids=""
  if command -v lsof >/dev/null 2>&1; then
    pids="$(lsof -nP -iTCP:"${port}" -sTCP:LISTEN -t 2>/dev/null | sort -u || true)"
  fi

  if [[ -z "$pids" ]]; then
    echo "  [OK] Port ${port} (${label}) is free."
    return 0
  fi

  for pid in $pids; do
    local comm
    comm="$(ps -p "$pid" -o comm= 2>/dev/null || true)"
    case "$comm" in
      *Docker*|*docker*|*vpnkit*|*com.docker*)
        echo "  [WARN] Port ${port} is held by Docker process (${comm}, PID ${pid}); skipping kill."
        continue
        ;;
    esac

    echo "  [PORT ${port}] Killing process ${comm:-unknown} (PID ${pid}) using port ${port}..."
    kill -TERM "$pid" 2>/dev/null || true
    for _ in 1 2 3 4 5 6; do
      if ! kill -0 "$pid" 2>/dev/null; then
        break
      fi
      sleep 0.5
    done
    if kill -0 "$pid" 2>/dev/null; then
      echo "    -> Process ${pid} still alive, sending SIGKILL..."
      kill -KILL "$pid" 2>/dev/null || true
    fi
  done
}

echo "=== EminentAI Local Startup ==="

# --- 1. Verify Docker is installed, online, and running ---
echo "1. Checking Docker..."
if ! command -v docker >/dev/null 2>&1; then
  msg="Docker CLI is not installed. Please install Docker Desktop and try again."
  echo "  [ERROR] ${msg}" >&2
  notify "EminentAI Local" "$msg"
  exit 1
fi

if ! docker info >/dev/null 2>&1; then
  msg="Docker is not online or running. Please start Docker Desktop and re-run ./.start.sh."
  echo "  [ERROR] ${msg}" >&2
  notify "EminentAI Local" "$msg"
  exit 1
fi

if ! docker compose version >/dev/null 2>&1; then
  msg="Docker Compose v2 plugin is not available. Please update Docker Desktop."
  echo "  [ERROR] ${msg}" >&2
  notify "EminentAI Local" "$msg"
  exit 1
fi
echo "  [OK] Docker daemon is online and running."

# --- 2. Ensure .env and secrets exist ---
echo "2. Checking local configuration and secrets..."
missing_secret=0
for name in bridge_token mcp_token data_key pg_password redis_password; do
  if [[ ! -f "secrets/${name}" ]]; then
    missing_secret=1
    break
  fi
done

if [[ ! -f ".env" || "$missing_secret" -eq 1 ]]; then
  echo "  [SETUP] Missing .env or secrets; running host/install.sh..."
  bash host/install.sh
else
  echo "  [OK] .env and secrets are present."
fi

GATEWAY_PORT="$(read_env_var GATEWAY_PORT 5210)"
MAILPIT_UI_PORT="$(read_env_var MAILPIT_UI_PORT 18025)"
DEFAULT_MODEL="$(read_env_var DEFAULT_MODEL qwen3.5:4b)"
OLLAMA_BASE_URL="$(read_env_var OLLAMA_BASE_URL http://host.docker.internal:11434)"
WORKSPACE_ROOT="$(read_env_var WORKSPACE_ROOT "$ROOT_DIR")"
LAN_URL="$(read_env_var LAN_URL "")"
HTTPS_PORT="$(read_env_var HTTPS_PORT 5443)"
TUNNEL_URL="$(read_env_var TUNNEL_URL "")"

# Translate host.docker.internal to 127.0.0.1 for host-side verification.
OLLAMA_HOST_URL="${OLLAMA_BASE_URL/host.docker.internal/127.0.0.1}"

# --- 3. Verify Ollama status ---
echo "3. Checking Ollama (${OLLAMA_HOST_URL})..."
OLLAMA_STATUS="offline"
if [[ "$OLLAMA_BASE_URL" == "off" ]]; then
  OLLAMA_STATUS="off"
  echo "  [SKIP] Ollama is switched off in .env; chats use a cloud model."
elif [[ "$OLLAMA_HOST_URL" == "http://127.0.0.1:11434" && -d /Applications/Ollama.app ]] && ! curl -fsS --max-time 3 "${OLLAMA_HOST_URL}/api/version" >/dev/null 2>&1; then
  echo "  [START] Ollama is not running; opening the Ollama app..."
  open -g -a Ollama || true
  for _ in $(seq 1 20); do
    curl -fsS --max-time 1 "${OLLAMA_HOST_URL}/api/version" >/dev/null 2>&1 && break
    sleep 1
  done
fi
if [[ "$OLLAMA_STATUS" == "off" ]]; then
  :
elif curl -fsS --max-time 3 "${OLLAMA_HOST_URL}/api/version" >/tmp/eai_ollama_ver.json 2>/dev/null; then
  OLLAMA_VER="$(sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' /tmp/eai_ollama_ver.json || true)"
  rm -f /tmp/eai_ollama_ver.json
  OLLAMA_STATUS="online"
  echo "  [OK] Ollama is running${OLLAMA_VER:+ (version ${OLLAMA_VER})}."
  if [[ "$DEFAULT_MODEL" == anthropic/* || "$DEFAULT_MODEL" == openai/* || "$DEFAULT_MODEL" == gemini/* || "$DEFAULT_MODEL" == openrouter/* ]]; then
    echo "  [OK] Default model '${DEFAULT_MODEL}' is a cloud model."
  elif curl -fsS --max-time 3 "${OLLAMA_HOST_URL}/api/tags" 2>/dev/null | grep -q "\"${DEFAULT_MODEL}\""; then
    echo "  [OK] Default model '${DEFAULT_MODEL}' is available."
  else
    echo "  [WARN] Default model '${DEFAULT_MODEL}' was not found in Ollama."
    echo "         Pull it with: ollama pull ${DEFAULT_MODEL}"
  fi
else
  rm -f /tmp/eai_ollama_ver.json
  msg="Ollama is NOT running at ${OLLAMA_HOST_URL}. Start it with 'ollama serve' or open the Ollama app."
  echo "  [WARN] ${msg}" >&2
  notify "EminentAI Local — Ollama Offline" "$msg"
fi

# --- 4. Free ports if currently in use ---
echo "4. Checking required ports..."
free_port "$GATEWAY_PORT" "gateway"
if [[ "$ENABLE_MAILPIT_UI" -eq 1 ]]; then
  free_port "$MAILPIT_UI_PORT" "mailpit-ui"
fi
if [[ -n "$LAN_URL" ]]; then
  bash host/https.sh renew
  free_port "$HTTPS_PORT" "https"
fi

# --- 5. Start the host bridge (images and voice input) ---
# It runs natively because the engines need the GPU. It starts an engine on demand and stops it when idle.
echo "5. Starting the host bridge..."
ENGINE_DIR="${ENGINE_HOME:-$HOME/Library/Application Support/EminentAI}"
BRIDGE_BIN="$ENGINE_DIR/bin/host-bridge"
BRIDGE_PID_FILE="$ENGINE_DIR/bridge.pid"
BRIDGE_STATUS="not set up"
if [[ -x "$BRIDGE_BIN" ]]; then
  if [[ -n "$BUILD_FLAG" ]]; then bash host/engines.sh bridge; fi
  old_pid="$(cat "$BRIDGE_PID_FILE" 2>/dev/null || true)"
  # A process id can be reused, so stop it only if it still is our bridge.
  if [[ -n "$old_pid" && "$(ps -p "$old_pid" -o comm= 2>/dev/null || true)" == "$BRIDGE_BIN" ]]; then
    kill -TERM "$old_pid" 2>/dev/null || true
    for _ in $(seq 1 20); do kill -0 "$old_pid" 2>/dev/null || break; sleep 0.5; done
  fi
  nohup "$BRIDGE_BIN" >"$ENGINE_DIR/bridge.log" 2>&1 </dev/null &
  echo $! >"$BRIDGE_PID_FILE"
  sleep 1
  if kill -0 "$(cat "$BRIDGE_PID_FILE")" 2>/dev/null; then
    BRIDGE_STATUS="online"
    echo "  [OK] Host bridge is running."
  else
    BRIDGE_STATUS="offline"
    echo "  [WARN] The host bridge did not start. See: ${ENGINE_DIR}/bridge.log" >&2
  fi
else
  echo "  [SKIP] Images and voice input are not set up. To add them: bash host/engines.sh"
fi

# --- 6. Start all Docker Compose services ---
echo "6. Starting Docker Compose services..."
COMPOSE_ARGS=(-f compose.yaml)
if [[ "$ENABLE_MAILPIT_UI" -eq 1 ]]; then
  COMPOSE_ARGS+=(-f compose.mailpit-ui.yaml)
fi
if [[ -n "$LAN_URL" ]]; then
  COMPOSE_ARGS+=(-f compose.https.yaml)
  TLS_CERT_ID="$(shasum -a 256 secrets/tls/server.crt | cut -c1-12)"
  export TLS_CERT_ID
fi
if [[ -n "$TUNNEL_URL" ]]; then
  if [[ -s secrets/tunnel_token ]]; then
    COMPOSE_ARGS+=(-f compose.tunnel.yaml)
    TUNNEL_TOKEN_ID="$(shasum -a 256 secrets/tunnel_token | cut -c1-12)"
    export TUNNEL_TOKEN_ID
  else
    echo "  [WARN] TUNNEL_URL is set, but secrets/tunnel_token is missing. Run: bash host/tunnel.sh ${TUNNEL_URL}" >&2
  fi
fi

FOLDER_STATUS="off"
if [[ "$ENABLE_PROFILES" -eq 1 ]]; then
  # The folder may have been moved or renamed, for example when iCloud took over Documents.
  if [[ ! -d "$WORKSPACE_ROOT" ]]; then
    echo "  [WARN] The project folder does not exist any more: ${WORKSPACE_ROOT}" >&2
    if [[ -t 0 ]]; then
      echo "         Choose it again. Without it, agents cannot open your projects."
      bash host/workspace.sh || true
      WORKSPACE_ROOT="$(read_env_var WORKSPACE_ROOT "$ROOT_DIR")"
    fi
  fi
  if [[ -d "$WORKSPACE_ROOT" ]]; then
    COMPOSE_ARGS+=(--profile workspace)
    FOLDER_STATUS="on"
  else
    FOLDER_STATUS="missing"
    notify "EminentAI Local" "Agents cannot open your projects. Run: bash host/workspace.sh"
    # A runner of an earlier start would restart forever on a folder that is gone.
    docker compose --profile workspace rm -sf workspace-runner >/dev/null 2>&1 || true
  fi
  COMPOSE_ARGS+=(--profile mcp)
fi

UP_ARGS=(up -d)
if [[ -n "$BUILD_FLAG" ]]; then
  UP_ARGS+=("$BUILD_FLAG")
fi

docker compose "${COMPOSE_ARGS[@]}" "${UP_ARGS[@]}"

# --- 7. Wait for Gateway readiness ---
echo "7. Waiting for Gateway on http://127.0.0.1:${GATEWAY_PORT}..."
gateway_ready=0
for _ in $(seq 1 30); do
  if curl -fsS --max-time 2 "http://127.0.0.1:${GATEWAY_PORT}/livez" >/dev/null 2>&1; then
    gateway_ready=1
    break
  fi
  sleep 1
done

echo ""
echo "=== Startup Summary ==="
docker compose "${COMPOSE_ARGS[@]}" ps
echo ""
if [[ "$gateway_ready" -eq 1 ]]; then
  echo "  [OK] Gateway UI:   http://localhost:${GATEWAY_PORT}   (not 127.0.0.1, where passkeys do not work)"
else
  echo "  [WARN] Gateway did not respond on /livez within 30s. Check logs with: docker compose logs -f gateway" >&2
fi

if [[ -n "$LAN_URL" ]]; then
  echo "  [OK] On this Wi-Fi: ${LAN_URL}/app/"
fi
if [[ -n "$TUNNEL_URL" ]]; then
  echo "  [OK] Anywhere:     ${TUNNEL_URL}/app/"
fi

if [[ "$ENABLE_MAILPIT_UI" -eq 1 ]]; then
  echo "  [OK] Mailpit UI:   http://127.0.0.1:${MAILPIT_UI_PORT}"
fi

case "$FOLDER_STATUS" in
  on)
    if [[ "$(docker compose --profile workspace ps --status running -q workspace-runner 2>/dev/null)" ]]; then
      echo "  [OK] Projects:     ${WORKSPACE_ROOT} (allow folders in the app: Space, Project folders)"
    else
      echo "  [WARN] Projects:   the folder service did not start. See: docker compose --profile workspace logs workspace-runner"
    fi ;;
  missing) echo "  [WARN] Projects:   NO FOLDER, agents cannot run. Fix it with: bash host/workspace.sh" ;;
  *) echo "  [--] Projects:     switched off (--no-profiles), agents cannot run" ;;
esac

case "$BRIDGE_STATUS" in
  online) echo "  [OK] Images/voice: host bridge online" ;;
  offline) echo "  [WARN] Images/voice: host bridge OFFLINE" ;;
  *) echo "  [--] Images/voice: not set up (bash host/engines.sh)" ;;
esac

if [[ "$OLLAMA_STATUS" == "off" ]]; then
  echo "  [--] Ollama:       switched off (cloud models only)"
elif [[ "$OLLAMA_STATUS" == "online" ]]; then
  echo "  [OK] Ollama:       online (${OLLAMA_HOST_URL})"
else
  echo "  [WARN] Ollama:     OFFLINE — chats will not generate until Ollama is started ('ollama serve' or open Ollama app)"
fi
