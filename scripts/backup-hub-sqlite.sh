#!/usr/bin/env bash
# Safe online backup for Baton Hub SQLite (WAL mode) + attachments (e.g. SSD -> HDD).
# Usage:
#   ./backup-hub-sqlite.sh <source_data_dir> <backup_dest_dir>
# Recommended cron (daily at 03:30):
#   30 3 * * * /path/to/baton/backup-hub-sqlite.sh /path/to/baton/data /path/to/hdd/backups/baton >> /tmp/baton-backup.log 2>&1
set -euo pipefail

SRC_DIR="${1:-./data}"
DST_DIR="${2:-./backups/baton}"
KEEP_DAYS="${KEEP_DAYS:-14}"

STAMP="$(date +%Y%m%d-%H%M%S)"
SNAP_DIR="$DST_DIR/db-snapshots"
mkdir -p "$SNAP_DIR" "$DST_DIR/attachments"

DB_SRC="$SRC_DIR/baton.sqlite3"
DB_OUT="$SNAP_DIR/baton-$STAMP.sqlite3"

if [[ -f "$DB_SRC" ]]; then
  if command -v sqlite3 >/dev/null 2>&1; then
    sqlite3 "$DB_SRC" "VACUUM INTO '$DB_OUT';"
  elif command -v python3 >/dev/null 2>&1; then
    python3 - "$DB_SRC" "$DB_OUT" <<'PY'
import sqlite3, sys
src = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True)
dst = sqlite3.connect(sys.argv[2])
with dst:
    src.backup(dst)
dst.close()
src.close()
PY
  else
    cp -a "$DB_SRC" "$DB_OUT"
  fi
  echo "[baton-backup] SQLite snapshot saved -> $DB_OUT"
fi

if [[ -d "$SRC_DIR/attachments" ]]; then
  if command -v rsync >/dev/null 2>&1; then
    rsync -a --delete "$SRC_DIR/attachments/" "$DST_DIR/attachments/"
  else
    cp -au "$SRC_DIR/attachments/." "$DST_DIR/attachments/"
  fi
  echo "[baton-backup] Attachments synced -> $DST_DIR/attachments"
fi

# Prune snapshots older than KEEP_DAYS
find "$SNAP_DIR" -name 'baton-*.sqlite3' -type f -mtime +"$KEEP_DAYS" -delete
echo "[baton-backup] Done at $(date -Iseconds)"
