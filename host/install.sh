#!/usr/bin/env bash
set -euo pipefail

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
  cp .env.example .env
  echo "Created .env from .env.example — review WORKSPACE_ROOT before starting."
fi
