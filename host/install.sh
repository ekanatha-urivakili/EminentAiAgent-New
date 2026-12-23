#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077 # secrets must never be readable by others, even briefly

# Generates local Docker secret files (256-bit random hex) if missing.
mkdir -p secrets
for name in bridge_token mcp_token data_key pg_password redis_password; do
  if [ ! -f "secrets/${name}" ]; then
    openssl rand -hex 32 > "secrets/${name}"
    chmod 600 "secrets/${name}"
    echo "Created secrets/${name}"
  else
    echo "Exists  secrets/${name}"
  fi
done

if [ ! -f ".env" ]; then
  # Copied line by line because a path may contain characters that are special to sed.
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      WORKSPACE_ROOT=*) printf 'WORKSPACE_ROOT=%s\n' "$(pwd)" ;;
      *) printf '%s\n' "$line" ;;
    esac
  done < .env.example > .env
  echo "Created .env. Agents can be allowed to use $(pwd). For your other projects, run: bash host/workspace.sh"
fi
