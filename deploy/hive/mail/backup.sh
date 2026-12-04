#!/usr/bin/env bash
# Daily cold backup for the Hive work-mail stack.
# Installed as /opt/fde2e/hive/bin/mail-backup.sh and run by
# /etc/cron.d/fde2e-hive-mail (03:17 local). Retention: 14 days.
#
# One encrypted ZIP per run:
#   /opt/fde2e/hive/backup/mail/hive-mail-<stamp>.zip
#     stalwart-<stamp>.tar.gz   RocksDB + config + secrets + TLS
#     hive-<stamp>.env          /opt/fde2e/hive/.env minus this backup password
#     hive-<stamp>.sql.gz       control-plane PostgreSQL dump
#
# The password is read from MAIL_BACKUP_ZIP_PASSWORD in $ROOT/.env and is never
# printed. If it is missing, empty, or too short the script exits BEFORE
# stopping Stalwart: no plaintext fallback is ever produced.
#
# Encryption: 7z AES-256 zip when 7z/7zz/7za is installed; otherwise Info-ZIP
# zip -P (legacy ZipCrypto). Both are password-protected zips; prefer p7zip.
#
# The Stalwart container is stopped for the tar window so RocksDB files are not
# captured mid-write. Inbound SMTP retries; the window is seconds.
#
# Test-only overrides (never set in production cron):
#   HIVE_MAIL_ROOT, HIVE_MAIL_BACKUP_DEST, HIVE_MAIL_ENV_FILE,
#   HIVE_MAIL_STALWART_CONTAINER, HIVE_MAIL_PG_CONTAINER,
#   HIVE_MAIL_BACKUP_SKIP_DOCKER=1 (do not stop/start Stalwart),
#   HIVE_MAIL_BACKUP_SKIP_DB=1 (do not pg_dump).
# HIVE_MAIL_BACKUP_ZIP_TOOL=auto|7z|zip forces the archive tool (default auto).
set -euo pipefail
umask 077

ROOT=${HIVE_MAIL_ROOT:-/opt/fde2e/hive}
DEST=${HIVE_MAIL_BACKUP_DEST:-$ROOT/backup/mail}
ENV_FILE=${HIVE_MAIL_ENV_FILE:-$ROOT/.env}
STALWART_CONTAINER=${HIVE_MAIL_STALWART_CONTAINER:-fde2e-hive-stalwart}
PG_CONTAINER=${HIVE_MAIL_PG_CONTAINER:-fde2e-hive-pg}
SKIP_DOCKER=${HIVE_MAIL_BACKUP_SKIP_DOCKER:-0}
SKIP_DB=${HIVE_MAIL_BACKUP_SKIP_DB:-0}
ZIP_TOOL=${HIVE_MAIL_BACKUP_ZIP_TOOL:-auto}
RETENTION_DAYS=${HIVE_MAIL_BACKUP_RETENTION_DAYS:-14}

STAMP=$(date +%Y%m%d-%H%M%S)
ARCHIVE=$DEST/hive-mail-$STAMP.zip
if [ -e "$ARCHIVE" ]; then
  ARCHIVE=$DEST/hive-mail-$STAMP-$$.zip
fi
STAGING=$(mktemp -d "${TMPDIR:-/tmp}/hive-mail-backup.XXXXXX")
TAR_NAME=stalwart-$STAMP.tar.gz
ENV_NAME=hive-$STAMP.env
DUMP_NAME=hive-$STAMP.sql.gz
ARCHIVE_CREATED=0
ARCHIVE_OK=0
STOPPED=0

log() { printf '%s\n' "$*"; }
die() {
  printf 'mail-backup: %s\n' "$*" >&2
  exit 1
}

cleanup() {
  local rc=$?
  trap - EXIT INT TERM
  if [ "$STOPPED" = 1 ]; then
    docker start "$STALWART_CONTAINER" >/dev/null 2>&1 || true
    STOPPED=0
  fi
  if [ "$ARCHIVE_CREATED" = 1 ] && [ "$ARCHIVE_OK" != 1 ]; then
    rm -f -- "$ARCHIVE" 2>/dev/null || true
  fi
  rm -rf -- "$STAGING" 2>/dev/null || true
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

read_env_value() {
  local file=$1 key=$2 line value
  line=$(grep -E "^[[:space:]]*${key}=" "$file" | tail -n 1 || true)
  [ -n "$line" ] || return 1
  value=${line#*=}
  value=${value%$'\r'}
  case "$value" in
    \"*\") value=${value#\"}; value=${value%\"} ;;
    \'*\') value=${value#\'}; value=${value%\'} ;;
  esac
  printf '%s' "$value"
}

# ---- preflight: password and tooling, before touching Stalwart -------------

[ -f "$ENV_FILE" ] || die "env file not found: $ENV_FILE"
PASSWORD=$(read_env_value "$ENV_FILE" MAIL_BACKUP_ZIP_PASSWORD) \
  || die "MAIL_BACKUP_ZIP_PASSWORD missing in $ENV_FILE; refusing to create a plaintext backup"
[ -n "$PASSWORD" ] || die "MAIL_BACKUP_ZIP_PASSWORD is empty in $ENV_FILE; refusing to create a plaintext backup"
case "$PASSWORD" in
  *[[:cntrl:]]*) die "MAIL_BACKUP_ZIP_PASSWORD contains control characters" ;;
  REPLACE_WITH_RANDOM|CHANGEME|changeme) die "MAIL_BACKUP_ZIP_PASSWORD is still a placeholder" ;;
esac
[ "${#PASSWORD}" -ge 16 ] || die "MAIL_BACKUP_ZIP_PASSWORD must be at least 16 characters"
case "$RETENTION_DAYS" in
  ''|*[!0-9]*) die "HIVE_MAIL_BACKUP_RETENTION_DAYS must be a positive integer" ;;
esac
[ "$RETENTION_DAYS" -ge 1 ] || die "HIVE_MAIL_BACKUP_RETENTION_DAYS must be at least 1"

SEVENZ=""
for candidate in 7z 7zz 7za; do
  if command -v "$candidate" >/dev/null 2>&1; then
    SEVENZ=$(command -v "$candidate")
    break
  fi
done
ZIP_BIN=$(command -v zip || true)
UNZIP_BIN=$(command -v unzip || true)

case "$ZIP_TOOL" in
  auto)
    if [ -n "$SEVENZ" ]; then
      ZIP_MODE=aes
    elif [ -n "$ZIP_BIN" ] && [ -n "$UNZIP_BIN" ]; then
      ZIP_MODE=zipcrypto
    else
      die "no encrypting zip tool; install p7zip (AES-256) or zip+unzip: sudo dnf install -y p7zip p7zip-plugins  # or sudo dnf install -y zip unzip"
    fi
    ;;
  7z)
    [ -n "$SEVENZ" ] || die "HIVE_MAIL_BACKUP_ZIP_TOOL=7z but no 7z/7zz/7za found; sudo dnf install -y p7zip p7zip-plugins"
    ZIP_MODE=aes
    ;;
  zip)
    [ -n "$ZIP_BIN" ] && [ -n "$UNZIP_BIN" ] \
      || die "HIVE_MAIL_BACKUP_ZIP_TOOL=zip but zip/unzip missing; sudo dnf install -y zip unzip"
    ZIP_MODE=zipcrypto
    ;;
  *)
    die "invalid HIVE_MAIL_BACKUP_ZIP_TOOL=$ZIP_TOOL (auto|7z|zip)"
    ;;
esac

for dir in stalwart stalwart-etc; do
  [ -d "$ROOT/mail/$dir" ] || die "missing data dir: $ROOT/mail/$dir"
done
install -d -m 700 "$DEST"

if [ "$SKIP_DOCKER" != 1 ]; then
  command -v docker >/dev/null 2>&1 || die "docker not found"
  docker inspect "$STALWART_CONTAINER" >/dev/null 2>&1 \
    || die "Stalwart container not found: $STALWART_CONTAINER"
fi
if [ "$SKIP_DB" != 1 ]; then
  command -v docker >/dev/null 2>&1 || die "docker not found"
  docker inspect "$PG_CONTAINER" >/dev/null 2>&1 \
    || die "PostgreSQL container not found: $PG_CONTAINER"
fi

# ---- cold tar (Stalwart stopped only for this window) ----------------------

if [ "$SKIP_DOCKER" != 1 ]; then
  RUNNING=$(docker inspect -f '{{.State.Running}}' "$STALWART_CONTAINER")
  if [ "$RUNNING" = true ]; then
    docker stop --time 20 "$STALWART_CONTAINER" >/dev/null
    STOPPED=1
  else
    log "stalwart already stopped; skipping stop"
  fi
fi

TAR_ITEMS=(stalwart stalwart-etc)
if [ -d "$ROOT/mail/secrets" ]; then
  TAR_ITEMS+=(secrets)
fi
if [ -d "$ROOT/mail/tls" ]; then
  TAR_ITEMS+=(tls)
fi
tar -C "$ROOT/mail" -czf "$STAGING/$TAR_NAME" "${TAR_ITEMS[@]}"
tar -tzf "$STAGING/$TAR_NAME" >/dev/null

if [ "$STOPPED" = 1 ]; then
  docker start "$STALWART_CONTAINER" >/dev/null
  STOPPED=0
fi

# Archived env keeps every secret EXCEPT the backup password itself. The file
# stays 0600 in a 0700 staging dir and is removed by the cleanup trap.
grep -vE '^[[:space:]]*(export[[:space:]]+)?MAIL_BACKUP_ZIP_PASSWORD=' "$ENV_FILE" > "$STAGING/$ENV_NAME" || true
[ -s "$STAGING/$ENV_NAME" ] || die "failed to stage $ENV_FILE"
chmod 600 "$STAGING/$ENV_NAME"

PG_OK=0
if [ "$SKIP_DB" != 1 ]; then
  if docker exec -T "$PG_CONTAINER" pg_dump -U hive -d hive | gzip -1 > "$STAGING/$DUMP_NAME" \
      && gzip -t "$STAGING/$DUMP_NAME"; then
    PG_OK=1
  else
    rm -f "$STAGING/$DUMP_NAME"
    log "mail-backup: WARNING PostgreSQL dump failed; keeping the Stalwart-only archive"
  fi
fi

# ---- encrypted zip + read-back --------------------------------------------

MEMBERS=("$TAR_NAME" "$ENV_NAME")
if [ "$PG_OK" = 1 ]; then
  MEMBERS+=("$DUMP_NAME")
fi

create_archive() {
  if [ "$ZIP_MODE" = aes ]; then
    ( cd "$STAGING" && "$SEVENZ" a -tzip -mem=AES256 -mx=0 -p"$PASSWORD" -y \
        "$ARCHIVE" "${MEMBERS[@]}" >/dev/null )
  else
    ( cd "$STAGING" && "$ZIP_BIN" -q -0 -j -P "$PASSWORD" \
        "$ARCHIVE" "${MEMBERS[@]}" )
  fi
}

verify_archive() {
  if [ "$ZIP_MODE" = aes ]; then
    "$SEVENZ" t -p"$PASSWORD" "$ARCHIVE" >/dev/null
  else
    "$UNZIP_BIN" -t -P "$PASSWORD" "$ARCHIVE" >/dev/null
  fi
}

ARCHIVE_CREATED=1
create_archive
chmod 600 "$ARCHIVE"
verify_archive || die "encrypted archive failed read-back: $ARCHIVE"
ARCHIVE_OK=1
unset PASSWORD

if [ "$SKIP_DB" != 1 ] && [ "$PG_OK" != 1 ]; then
  log "mail backup incomplete: Stalwart archive kept at $ARCHIVE; PostgreSQL dump missing"
  exit 1
fi

# ---- retention: encrypted packages + legacy plaintext artifacts -----------

find "$DEST" -type f \
  \( -name 'hive-mail-*.zip' -o -name 'stalwart-*.tgz' -o -name 'hive-*.sql.gz' \) \
  -mtime +"$RETENTION_DAYS" -exec rm -f {} +

log "mail backup complete: $STAMP (archive=$(basename "$ARCHIVE") mode=$ZIP_MODE)"
du -sh "$DEST"
