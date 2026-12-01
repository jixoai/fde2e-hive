#!/usr/bin/env bash
# Daily backup for the Hive work-mail stack.
# Installed as /opt/fde2e/hive/bin/mail-backup.sh and run by
# /etc/cron.d/fde2e-hive-mail (03:17 local). Retention: 14 days.
#
# The Stalwart container is stopped for the tar window so RocksDB files are
# not captured mid-write. Inbound SMTP retries; the window is seconds.
set -euo pipefail

ROOT=/opt/fde2e/hive
DEST=$ROOT/backup/mail
STAMP=$(date +%Y%m%d-%H%M%S)
ARCHIVE=$DEST/stalwart-$STAMP.tgz
DUMP=$DEST/hive-$STAMP.sql.gz
install -d -m 700 "$DEST"

restore_stalwart() {
  docker start fde2e-hive-stalwart >/dev/null 2>&1 || true
}
trap restore_stalwart EXIT

docker stop --time 20 fde2e-hive-stalwart >/dev/null
tar -C "$ROOT/mail" -czf "$ARCHIVE" stalwart stalwart-etc secrets
chmod 600 "$ARCHIVE"
docker start fde2e-hive-stalwart >/dev/null
trap - EXIT

docker exec fde2e-hive-pg pg_dump -U hive -d hive | gzip -1 > "$DUMP"
chmod 600 "$DUMP"

# Read-back checks: a backup that cannot be listed is not a backup.
tar -tzf "$ARCHIVE" >/dev/null
gzip -t "$DUMP"

find "$DEST" -type f -mtime +14 -delete
echo "mail backup complete: $STAMP"
du -sh "$DEST"
