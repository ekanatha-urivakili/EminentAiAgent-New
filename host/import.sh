#!/usr/bin/env bash
# Brings the chats of the earlier EminentAi app into an account of this one. The old database is only read, from a
# copy. Without --apply this counts what it would do and stores nothing. It can be repeated: a chat comes only once.
#
#   bash host/import.sh path/to/eminentai.db you@example.com [--images path/to/Generated_images] [--apply]
set -euo pipefail

usage() { sed -n '5s/^# *//p' "$0" >&2; exit 2; }
[ $# -ge 2 ] || usage
DB="$1"; EMAIL="$2"; shift 2
IMAGES="" APPLY=()
while [ $# -gt 0 ]; do
  case "$1" in
    --images) [ $# -ge 2 ] || usage; IMAGES="$2"; shift 2 ;;
    --apply) APPLY=(-apply); shift ;;
    *) usage ;;
  esac
done
[ -f "$DB" ] || { echo "There is no file $DB" >&2; exit 1; }
[ -z "$IMAGES" ] || [ -d "$IMAGES" ] || { echo "There is no folder $IMAGES" >&2; exit 1; }
command -v sqlite3 >/dev/null || { echo "sqlite3 is needed; macOS has it" >&2; exit 1; }
DB="$(cd "$(dirname "$DB")" && pwd)/$(basename "$DB")"
[ -z "$IMAGES" ] || IMAGES="$(cd "$IMAGES" && pwd)"
cd "$(dirname "$0")/.."

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
chmod 700 "$WORK"
COPY="$WORK/old.db"
# .backup also takes changes that a running app has not merged into its file yet, which a plain copy would miss.
sqlite3 -readonly "$DB" ".timeout 5000" ".backup '$COPY'"
[ "$(sqlite3 "$COPY" "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name IN ('Conversations','Branches','Messages','MessageAttachments')")" = 4 ] \
  || { echo "This is not a database of the earlier app." >&2; exit 1; }

rows() {
  sqlite3 "$COPY" <<'SQL'
.mode list
SELECT json_object('t','conversation','id',Id,'title',Title,'created',CreatedAt) FROM Conversations ORDER BY CreatedAt, rowid;
SELECT json_object('t','branch','id',Id,'conversation',ConversationId,'created',CreatedAt) FROM Branches ORDER BY CreatedAt, rowid;
SELECT json_object('t','message','id',Id,'branch',BranchId,'parent',ifnull(ParentMessageId,''),'role',Role,'content',Content,'model',ifnull(Model,''),
  'tokens',TokensOut,'latency',LatencyMs,'created',CreatedAt) FROM Messages ORDER BY CreatedAt, rowid;
SELECT json_object('t','attachment','id',Id,'message',MessageId,'name',Name,'data',DataBase64) FROM MessageAttachments ORDER BY CreatedAt, rowid;
SQL
  if [ -n "$IMAGES" ]; then
    find "$IMAGES" -maxdepth 1 -type f -size -20480k | while IFS= read -r file; do
      name="$(basename "$file")"
      case "$name" in *[!A-Za-z0-9._-]*) continue ;; esac
      printf '{"t":"picture","name":"%s","data":"' "$name"
      base64 < "$file" | tr -d '\n'
      printf '"}\n'
    done
  fi
  echo '{"t":"end"}'
}

# A container of its own, so that a large database cannot take memory from the app.
rows | docker compose run --rm --no-deps -T gateway import-legacy -email "$EMAIL" ${APPLY[@]+"${APPLY[@]}"}
[ ${#APPLY[@]} -gt 0 ] || echo "Nothing was stored. To store it, run this again with --apply."
