# Shared by the setup scripts. Reads and writes .env without printing it.
env_get() { [ -f .env ] || return 0; sed -n "s/^$1=//p" .env | tail -n 1 | sed 's/[[:space:]]*#.*$//' | tr -d '\r'; }
env_set() { # only for values without line breaks
  local tmp; tmp="$(mktemp .env.XXXXXX)"
  { [ ! -f .env ] || grep -v "^$1=" .env || true; } > "$tmp"
  [ ! -s "$tmp" ] || [ -z "$(tail -c 1 "$tmp")" ] || echo >> "$tmp"
  printf '%s=%s\n' "$1" "$2" >> "$tmp"
  chmod 600 "$tmp"
  mv "$tmp" .env
}
# Others can now reach the sign-in page, so a new account needs this token. Accounts that exist are not affected.
need_setup_token() {
  [ -n "$(env_get SETUP_TOKEN)" ] || { env_set SETUP_TOKEN "$(openssl rand -hex 16)"; echo "Created SETUP_TOKEN in .env. Every new account needs it from now on."; }
}
