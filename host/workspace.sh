#!/usr/bin/env bash
# Chooses the folder with your projects, the only one that Docker shows to the agents. Which folders below it
# they may use, and whether they may propose changes there, you decide in the app: Space, Project folders.
#   bash host/workspace.sh             opens the folder dialog of macOS
#   bash host/workspace.sh ~/Projects  uses this folder
#   bash host/workspace.sh check       tests the current folder and changes nothing
set -euo pipefail
cd "$(dirname "$0")/.."
. host/lib.sh

fail() { echo "  [ERROR] $1" >&2; exit 1; }

# Can the folder service read it? It runs as another user inside Docker, and macOS has a permission of its own
# for Documents, Desktop, Downloads and iCloud. The first access is what makes macOS ask for it.
docker_reads() {
  local seen
  seen="$(docker run --rm --network none --read-only --cap-drop ALL --user 65532:65532 \
    --mount "type=bind,\"source=$1\",target=/w,readonly" --entrypoint ls "$PROBE_IMAGE" -A /w 2>&1)" || { echo "$seen" >&2; return 1; }
  # A folder that Docker does not share can also just look empty.
  [ -n "$seen" ] || [ -z "$(ls -A "$1")" ]
}
PROBE_IMAGE=redis:7-alpine # small, and part of the app anyway

check_access() {
  if ! docker info >/dev/null 2>&1; then
    echo "  [WARN] Docker is not running, so its access was not tested."
    return 0
  fi
  if docker_reads "$1"; then
    echo "  [OK] Docker can read $1"
    return 0
  fi
  cat >&2 <<TEXT
  [ERROR] Docker cannot read $1
     1. System Settings → Privacy & Security → Files and Folders → Docker: turn on the folder, for example Documents.
        If Docker is not in the list, turn it on under Full Disk Access instead.
     2. Docker Desktop → Settings → Resources → File sharing: the folder, or one above it, has to be listed.
     3. Quit Docker Desktop, open it again, and run: bash host/workspace.sh check
TEXT
  if [ -t 0 ] && [ "$(uname -s)" = Darwin ]; then
    open "x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders" >/dev/null 2>&1 || true
  fi
  return 1
}

current="$(env_get WORKSPACE_ROOT)"
choice="${1:-}"

if [ "$choice" = check ]; then
  if [ -z "$current" ]; then current="$PWD"; fi
  if [ ! -d "$current" ]; then fail "This folder does not exist: $current. Choose another with: bash host/workspace.sh"; fi
  check_access "$current"
  exit
fi

if [ -z "$choice" ]; then
  start="$current"
  [ -d "$start" ] || start="$(dirname "$PWD")"
  if [ "$(uname -s)" = Darwin ]; then
    # The path goes in as an argument, not as part of the script, so that no character in it is special.
    choice="$(osascript - "$start" 2>/dev/null <<'SCRIPT'
on run argv
  activate
  set picked to choose folder with prompt "Choose the folder with your projects. Agents can only use folders inside it that you allow in the app." default location (POSIX file (item 1 of argv))
  return POSIX path of picked
end run
SCRIPT
)" || { echo "No folder was chosen. Nothing changed." >&2; exit 1; }
  else
    printf 'Folder with your projects: ' >&2
    IFS= read -r choice
  fi
fi

[ -d "$choice" ] || fail "This folder does not exist: $choice"
choice="$(cd "$choice" && pwd -P)"
# -ef compares the folders and not their names, because macOS ignores upper and lower case in a path.
inside() { # inside FOLDER OUTER: is FOLDER the same as OUTER, or below it?
  local dir="$1"
  while :; do
    [ "$dir" -ef "$2" ] && return 0
    [ "$dir" != / ] || return 1
    dir="$(dirname "$dir")"
  done
}
if inside "$HOME" "$choice"; then
  fail "$choice is too much: it holds your whole home folder. Choose the folder with your projects."
fi
if inside "$choice" "$HOME/Library" && ! inside "$choice" "$HOME/Library/Mobile Documents"; then
  fail "$choice holds settings of your Mac. Choose the folder with your projects."
fi
for private in "$HOME"/.[a-zA-Z]*; do
  if [ -d "$private" ] && inside "$choice" "$private"; then fail "$choice is a hidden folder of your account. Choose the folder with your projects."; fi
done
# .env has no safe way to write these.
if printf '%s' "$choice" | LC_ALL=C grep -q "[[:cntrl:]\"\$\`\\\\#]" || [ "${choice#\'}" != "$choice" ] || [ "$(printf '%s' "$choice" | wc -l)" -ne 0 ]; then
  fail "The path has a character that .env cannot hold (\" \$ \` \\ # or a line break). Rename the folder, or choose the one above it."
fi

check_access "$choice" || exit 1
env_set WORKSPACE_ROOT "$choice"
cat <<TEXT
Saved. Agents still have no access to anything in it.
  1. Run ./.start.sh
  2. In the app, open Space → Project folders → Add folder, and choose what agents may do there.
TEXT
