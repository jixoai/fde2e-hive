#!/usr/bin/env bash
# Restore drill for the Hive work-mail encrypted backup.
# Installed as /opt/fde2e/hive/bin/mail-restore-drill.sh.
#
# Decrypts the newest hive-mail-*.zip into a private temp dir, verifies the
# Stalwart tar and file ownership, starts a throwaway Stalwart container from
# the extracted data with no network (--network none, no published ports),
# waits for /healthz/ready 200 via docker exec on the container's loopback
# (falling back to /healthz/live only if the image returns 404), then removes
# the container and temp dir. It never stops, restarts, or mounts the
# production Stalwart container.
#
# Usage:
#   sudo bash /opt/fde2e/hive/bin/mail-restore-drill.sh [--archive PATH] [--keep] [--extract-only]
#
#   --archive PATH   use a specific hive-mail-*.zip (default: newest in DEST)
#   --keep           keep the extracted temp dir for inspection (mode 0700)
#   --extract-only   decrypt/verify/unpack only; do not start a container
#
# Password: MAIL_BACKUP_ZIP_PASSWORD in /opt/fde2e/hive/.env (never printed).
# Tool: 7z (AES-256) preferred; otherwise unzip (legacy ZipCrypto).
# Result log: /opt/fde2e/hive/backup/mail/restore-drill.log (0600).
set -euo pipefail
umask 077

ROOT=${HIVE_MAIL_ROOT:-/opt/fde2e/hive}
DEST=${HIVE_MAIL_BACKUP_DEST:-$ROOT/backup/mail}
ENV_FILE=${HIVE_MAIL_ENV_FILE:-$ROOT/.env}
STALWART_CONTAINER=${HIVE_MAIL_STALWART_CONTAINER:-fde2e-hive-stalwart}
DRILL_IMAGE=${HIVE_MAIL_STALWART_IMAGE:-}
DRILL_TIMEOUT=${HIVE_MAIL_DRILL_TIMEOUT:-180}
DRILL_LOG=${HIVE_MAIL_DRILL_LOG:-$DEST/restore-drill.log}
ARCHIVE=""
KEEP=0
EXTRACT_ONLY=0

TMP_ROOT=$(mktemp -d "${TMPDIR:-/tmp}/hive-mail-drill.XXXXXX")
EXTRACT_DIR=$TMP_ROOT/extract
MAILROOT=$TMP_ROOT/mailroot
DRILL_ENV=$TMP_ROOT/drill.env
DRILL_NAME="fde2e-hive-stalwart-drill-$(date +%s)-$$"
CONTAINER_STARTED=0

usage() {
  sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'
}

log() { printf '%s\n' "$*"; }

record_result() {
  local status=$1 detail=${2:-}
  mkdir -p "$(dirname "$DRILL_LOG")" 2>/dev/null || true
  printf '%s status=%s archive=%s image=%s network=none %s\n' \
    "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$status" \
    "$(basename "${ARCHIVE:-none}")" "${DRILL_IMAGE:-none}" "$detail" \
    >> "$DRILL_LOG" 2>/dev/null || true
  chmod 600 "$DRILL_LOG" 2>/dev/null || true
}

die() {
  printf 'restore-drill: %s\n' "$*" >&2
  record_result FAIL "$*"
  exit 1
}

cleanup() {
  local rc=$?
  trap - EXIT INT TERM
  if [ "$CONTAINER_STARTED" = 1 ]; then
    docker rm -f "$DRILL_NAME" >/dev/null 2>&1 || true
  fi
  if [ "$KEEP" = 1 ]; then
    printf 'restore-drill: kept temp dir %s (contains plaintext mail data; remove manually)\n' \
      "$TMP_ROOT" >&2
  else
    rm -rf -- "$TMP_ROOT" 2>/dev/null || true
  fi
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

stat_owner() { stat -c '%u:%g' "$1" 2>/dev/null || stat -f '%u:%g' "$1"; }
stat_mode() { stat -c '%a' "$1" 2>/dev/null || stat -f '%Lp' "$1"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --archive)
      [ $# -ge 2 ] || { echo "restore-drill: --archive needs a path" >&2; exit 2; }
      ARCHIVE=$2
      shift 2
      ;;
    --archive=*)
      ARCHIVE=${1#--archive=}
      shift
      ;;
    --keep)
      KEEP=1
      shift
      ;;
    --extract-only)
      EXTRACT_ONLY=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "restore-drill: unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

[ -f "$ENV_FILE" ] || die "env file not found: $ENV_FILE"
PASSWORD=$(read_env_value "$ENV_FILE" MAIL_BACKUP_ZIP_PASSWORD) \
  || die "MAIL_BACKUP_ZIP_PASSWORD missing in $ENV_FILE"
[ -n "$PASSWORD" ] || die "MAIL_BACKUP_ZIP_PASSWORD is empty in $ENV_FILE"
case "$PASSWORD" in
  *[[:cntrl:]]*) die "MAIL_BACKUP_ZIP_PASSWORD contains control characters" ;;
esac

if [ -z "$ARCHIVE" ]; then
  shopt -s nullglob
  candidates=("$DEST"/hive-mail-*.zip)
  shopt -u nullglob
  [ ${#candidates[@]} -gt 0 ] || die "no hive-mail-*.zip in $DEST"
  ARCHIVE=""
  NEWEST_MTIME=0
  for candidate in "${candidates[@]}"; do
    mtime=$(stat -c %Y "$candidate" 2>/dev/null || stat -f %m "$candidate")
    if [ "$mtime" -gt "$NEWEST_MTIME" ]; then
      NEWEST_MTIME=$mtime
      ARCHIVE=$candidate
    fi
  done
fi
[ -f "$ARCHIVE" ] || die "archive not found: $ARCHIVE"

SEVENZ=""
for candidate in 7z 7zz 7za; do
  if command -v "$candidate" >/dev/null 2>&1; then
    SEVENZ=$(command -v "$candidate")
    break
  fi
done
UNZIP_BIN=$(command -v unzip || true)
if [ -n "$SEVENZ" ]; then
  EXTRACT_TOOL=7z
elif [ -n "$UNZIP_BIN" ]; then
  EXTRACT_TOOL=unzip
else
  die "no extractor; install p7zip (AES-256) or unzip: sudo dnf install -y p7zip p7zip-plugins"
fi

mkdir -p "$EXTRACT_DIR" "$MAILROOT"
if [ "$EXTRACT_TOOL" = 7z ]; then
  "$SEVENZ" x -y -p"$PASSWORD" -o"$EXTRACT_DIR" "$ARCHIVE" >/dev/null \
    || die "decrypt/extract failed (wrong password or corrupt archive?)"
else
  "$UNZIP_BIN" -q -o -P "$PASSWORD" "$ARCHIVE" -d "$EXTRACT_DIR" \
    || die "decrypt/extract failed; AES-256 archives need 7z (install p7zip)"
fi
unset PASSWORD

shopt -s nullglob
tars=("$EXTRACT_DIR"/stalwart-*.tar.gz)
envs=("$EXTRACT_DIR"/hive-*.env)
sqls=("$EXTRACT_DIR"/hive-*.sql.gz)
shopt -u nullglob
[ ${#tars[@]} -gt 0 ] || die "no stalwart-*.tar.gz inside $ARCHIVE"
[ ${#envs[@]} -gt 0 ] || die "no hive-*.env inside $ARCHIVE (admin secret missing)"
TAR_PATH=${tars[0]}
ENV_MEMBER=${envs[0]}
if [ ${#sqls[@]} -gt 0 ]; then
  gzip -t "${sqls[0]}" || die "SQL dump gzip test failed: ${sqls[0]}"
fi

TAR_LIST=$TMP_ROOT/tar.list
tar -tzf "$TAR_PATH" > "$TAR_LIST" || die "tar read-back failed: $TAR_PATH"
for required in stalwart/ stalwart-etc/; do
  grep -q "^$required" "$TAR_LIST" || die "tar missing $required"
done
grep -qE '^[[:space:]]*MAIL_ADMIN_PASSWORD=' "$ENV_MEMBER" \
  || die "archived env missing MAIL_ADMIN_PASSWORD"

tar -xzf "$TAR_PATH" -C "$MAILROOT" || die "tar extract failed"
[ -f "$MAILROOT/stalwart-etc/config.json" ] || die "config.json missing after extract"
[ -n "$(find "$MAILROOT/stalwart" -type f -print | sed -n '1p')" ] || die "Stalwart data dir is empty"

if [ "$(id -u)" = 0 ]; then
  [ "$(stat_owner "$MAILROOT/stalwart")" = "2000:2000" ] \
    || die "mail/stalwart owner $(stat_owner "$MAILROOT/stalwart"), want 2000:2000"
  [ "$(stat_owner "$MAILROOT/stalwart-etc")" = "2000:2000" ] \
    || die "mail/stalwart-etc owner $(stat_owner "$MAILROOT/stalwart-etc"), want 2000:2000"
  if [ -d "$MAILROOT/tls" ]; then
    [ "$(stat_owner "$MAILROOT/tls")" = "2000:2000" ] \
      || die "mail/tls owner $(stat_owner "$MAILROOT/tls"), want 2000:2000"
  fi
  if [ -d "$MAILROOT/secrets" ]; then
    [ "$(stat_mode "$MAILROOT/secrets")" = "700" ] \
      || die "mail/secrets mode $(stat_mode "$MAILROOT/secrets"), want 700"
    [ "$(stat_owner "$MAILROOT/secrets")" = "0:0" ] \
      || die "mail/secrets owner $(stat_owner "$MAILROOT/secrets"), want 0:0"
  fi
else
  log "restore-drill: not root; skipping numeric ownership check (local extraction only)"
fi

if [ "$EXTRACT_ONLY" = 1 ]; then
  record_result PASS "extract-only"
  log "restore-drill: PASS (extract-only) archive=$(basename "$ARCHIVE")"
  exit 0
fi

# ---- throwaway Stalwart container (production container untouched) --------

command -v docker >/dev/null 2>&1 || die "docker not found"
if [ -z "$DRILL_IMAGE" ]; then
  if docker inspect "$STALWART_CONTAINER" >/dev/null 2>&1; then
    DRILL_IMAGE=$(docker inspect -f '{{.Config.Image}}' "$STALWART_CONTAINER")
  else
    DRILL_IMAGE=stalwartlabs/stalwart:v1.2.2-alpine
  fi
fi
docker image inspect "$DRILL_IMAGE" >/dev/null 2>&1 \
  || die "image not present locally: $DRILL_IMAGE (drill never pulls)"

TLS_SRC=""
if [ -f "$MAILROOT/tls/fullchain.pem" ]; then
  TLS_SRC=$MAILROOT/tls
elif [ -f "$ROOT/mail/tls/fullchain.pem" ]; then
  TLS_SRC=$ROOT/mail/tls
else
  die "no TLS material in archive or $ROOT/mail/tls"
fi

# The relay secret is only needed for config resolution. The container runs
# with --network none, so it cannot reach the relay or deliver queued mail.
RELAY_VALUE=$(read_env_value "$ENV_MEMBER" MAIL_RELAY_PASSWORD || true)
printf 'MAIL_RELAY_PASSWORD=%s\n' "$RELAY_VALUE" > "$DRILL_ENV"
chmod 600 "$DRILL_ENV"
unset RELAY_VALUE

CONTAINER_STARTED=1
log "restore-drill: starting drill container (network=none, no published ports)"
docker run -d \
  --name "$DRILL_NAME" \
  --network none \
  --label fde2e.hive.role=mail-restore-drill \
  --memory 160m \
  --cap-drop NET_RAW \
  --security-opt no-new-privileges:true \
  --ulimit nofile=65535:65535 \
  --log-driver json-file --log-opt max-size=10m --log-opt max-file=1 \
  -e CONFIG_PATH=/etc/stalwart/config.json \
  --env-file "$DRILL_ENV" \
  -v "$MAILROOT/stalwart:/var/lib/stalwart" \
  -v "$MAILROOT/stalwart-etc:/etc/stalwart" \
  -v "$TLS_SRC:/etc/stalwart/tls:ro" \
  "$DRILL_IMAGE" >/dev/null || die "docker run failed"

# No published port exists; probe from inside the container's loopback
# namespace. /healthz/ready is primary (the OpenSpec drill scenario); only a
# 404 falls back to /healthz/live because that image lacks the endpoint. curl
# is preferred (the image healthcheck uses it); wget is the fallback.
PROBE_CMD=""
if docker exec "$DRILL_NAME" sh -c 'command -v curl >/dev/null 2>&1'; then
  PROBE_CMD=curl
elif docker exec "$DRILL_NAME" sh -c 'command -v wget >/dev/null 2>&1'; then
  PROBE_CMD=wget
else
  die "drill image has neither curl nor wget; cannot probe health offline"
fi

probe_http_status() {
  local path=$1
  if [ "$PROBE_CMD" = curl ]; then
    docker exec "$DRILL_NAME" curl -sS -o /dev/null -w '%{http_code}' \
      "http://127.0.0.1:8080$path" 2>/dev/null || true
  elif docker exec "$DRILL_NAME" wget -q -O /dev/null \
      "http://127.0.0.1:8080$path" >/dev/null 2>&1; then
    printf '200'
  else
    docker exec "$DRILL_NAME" wget -S -O /dev/null \
      "http://127.0.0.1:8080$path" 2>&1 \
      | sed -n 's/.*HTTP\/[0-9.]* \([0-9][0-9][0-9]\).*/\1/p' | tail -n 1 || true
  fi
}

READY_PATH=/healthz/ready
log "restore-drill: probing $READY_PATH (fallback /healthz/live only on 404)"
DEADLINE=$(( $(date +%s) + DRILL_TIMEOUT ))
while :; do
  if ! docker inspect -f '{{.State.Running}}' "$DRILL_NAME" 2>/dev/null | grep -q true; then
    docker logs --tail 50 "$DRILL_NAME" >&2 2>/dev/null || true
    die "drill container exited before becoming healthy"
  fi
  STATUS=$(probe_http_status "$READY_PATH")
  [ "$STATUS" = 200 ] && break
  if [ "$READY_PATH" = /healthz/ready ] && [ "$STATUS" = 404 ]; then
    log "restore-drill: /healthz/ready returned 404 (endpoint absent in this image); falling back to /healthz/live"
    READY_PATH=/healthz/live
    continue
  fi
  if [ "$(date +%s)" -ge "$DEADLINE" ]; then
    docker logs --tail 50 "$DRILL_NAME" >&2 2>/dev/null || true
    die "timeout waiting for $READY_PATH inside network=none container (last=${STATUS:-no-response})"
  fi
  sleep 1
done

if [ "$READY_PATH" = /healthz/live ]; then
  record_result PASS "ready=404 fallback=live live=200"
  log "restore-drill: PASS archive=$(basename "$ARCHIVE") image=$DRILL_IMAGE network=none ready=404 fallback=live live=200 (image has no /healthz/ready)"
else
  record_result PASS "ready=200"
  log "restore-drill: PASS archive=$(basename "$ARCHIVE") image=$DRILL_IMAGE network=none ready=200"
fi
