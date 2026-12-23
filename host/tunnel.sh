#!/usr/bin/env bash
# Makes the app reachable away from home through a Cloudflare Tunnel. The steps are in docs/phone.md.
#   bash host/tunnel.sh https://chat.example.com    asks for the token of the tunnel
#   bash host/tunnel.sh off                         stop using it
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
. host/lib.sh

url="${1:-}"
if [ "$url" = off ]; then
  env_set TUNNEL_URL ""
  rm -f secrets/tunnel_token
  docker compose -f compose.yaml -f compose.tunnel.yaml rm -sf cloudflared >/dev/null 2>&1 || true
  echo "The tunnel is off. Delete it in the Cloudflare dashboard too, then its token is worthless."
  exit 0
fi
url="$(printf '%s' "${url%/}" | tr '[:upper:]' '[:lower:]')"
if ! [[ "$url" =~ ^https://[a-z0-9]([a-z0-9.-]*[a-z0-9])?\.[a-z]{2,}$ ]]; then
  sed -n '2,4p' "$0" >&2
  exit 1
fi
case "$url" in *.trycloudflare.com)
  echo "Quick tunnels do not carry the live stream of a reply (Server-Sent Events). Create a named tunnel." >&2
  exit 1 ;;
esac

# Read without showing it, and never as an argument, where other programs could see it.
printf 'Paste the token of the tunnel, or the whole install command: ' >&2
IFS= read -rs answer; echo >&2
token="$(printf '%s' "$answer" | grep -oE 'eyJ[A-Za-z0-9_=-]{40,}' | head -n 1 || true)"
if [ -z "$token" ]; then echo "That does not contain a tunnel token. It starts with eyJ." >&2; exit 1; fi

mkdir -p secrets
printf '%s' "$token" > secrets/tunnel_token
env_set TUNNEL_URL "$url"
need_setup_token
cat <<TEXT
Saved. Before you start it, check in the Cloudflare dashboard:
  - Published application: ${url#https://} → http://gateway:8080, and nothing else on this tunnel.
  - Access: an application for ${url#https://} that lets only your own email address in.
Then run ./.start.sh --build and open $url/app/
TEXT
