#!/usr/bin/env bash
# Copy the dedicated mail.fde2e.com certificate into the mail stack and
# restart Stalwart only when the files actually changed. Installed by
# deploy-go.sh; run daily from /etc/cron.d/fde2e-hive-mail and by acme.sh
# after a renewal (via mail-cert-reload.sh).
#
# Source is the per-host certificate issued by issue-cert.sh. The wildcard
# fallback only applies while that certificate has not been issued yet (or
# during an explicit rollback); once both dedicated files exist they win.
set -euo pipefail

ROOT=/opt/fde2e/hive

# Read only the keys we need; sourcing the whole .env breaks on values with
# spaces in unquoted shell assignments.
env_value() {
  local key=$1 line value=""
  [[ -f "$ROOT/.env" ]] || return 0
  while IFS= read -r line; do
    case "$line" in
      "$key="*) value=${line#"$key="} ;;
    esac
  done < "$ROOT/.env"
  value=${value%$'\r'}
  if [[ ${#value} -ge 2 ]]; then
    case "$value" in
      \"*\") value=${value:1:${#value}-2} ;;
      \'*\') value=${value:1:${#value}-2} ;;
    esac
  fi
  printf '%s' "$value"
}

SSL_DIR=$(env_value MAIL_TLS_SRC_DIR)
SSL_DIR=${SSL_DIR:-/opt/1panel/apps/openresty/openresty/www/alpha/_ssl}
DST=$ROOT/mail/tls
HOST=$(env_value MAIL_HOSTNAME)
HOST=${HOST:-mail.fde2e.com}
HOST=$(printf '%s' "$HOST" | tr '[:upper:]' '[:lower:]')
MAIL_ADMIN_USER=$(env_value MAIL_ADMIN_USER)
MAIL_ADMIN_PASSWORD=$(env_value MAIL_ADMIN_PASSWORD)
HIVE_MAIL_ADMIN_PORT=$(env_value HIVE_MAIL_ADMIN_PORT)
HIVE_MAIL_ADMIN_PORT=${HIVE_MAIL_ADMIN_PORT:-8809}
if [[ -z "$MAIL_ADMIN_USER" || -z "$MAIL_ADMIN_PASSWORD" ]]; then
  echo "MAIL_ADMIN_USER/MAIL_ADMIN_PASSWORD missing in $ROOT/.env" >&2
  exit 1
fi

if [[ -f "$SSL_DIR/$HOST.fullchain.pem" && -f "$SSL_DIR/$HOST.key" ]]; then
  SRC_CERT=$SSL_DIR/$HOST.fullchain.pem
  SRC_KEY=$SSL_DIR/$HOST.key
  if ! openssl x509 -in "$SRC_CERT" -noout -text 2>/dev/null | grep -q "DNS:$HOST"; then
    echo "dedicated certificate $SRC_CERT does not cover $HOST; refusing to sync" >&2
    exit 1
  fi
  CERT_PUB=$(openssl x509 -in "$SRC_CERT" -noout -pubkey | openssl sha256)
  KEY_PUB=$(openssl pkey -in "$SRC_KEY" -pubout | openssl sha256)
  if [[ "$CERT_PUB" != "$KEY_PUB" ]]; then
    echo "dedicated certificate and key do not match; refusing to sync" >&2
    exit 1
  fi
else
  echo "dedicated certificate for $HOST missing; using wildcard fallback" >&2
  SRC_CERT=$SSL_DIR/fullchain.pem
  SRC_KEY=$SSL_DIR/privkey.pem
fi

if [[ ! -s "$SRC_CERT" || ! -s "$SRC_KEY" ]]; then
  echo "missing certificate material under $SSL_DIR" >&2
  exit 1
fi

if cmp -s "$SRC_CERT" "$DST/fullchain.pem" && cmp -s "$SRC_KEY" "$DST/privkey.pem"; then
  echo "mail tls unchanged"
  exit 0
fi

install -m 640 -o 2000 -g 2000 "$SRC_CERT" "$DST/fullchain.pem"
install -m 640 -o 2000 -g 2000 "$SRC_KEY" "$DST/privkey.pem"
docker restart fde2e-hive-stalwart >/dev/null

for _ in $(seq 1 60); do
  code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 \
    -u "${MAIL_ADMIN_USER}:${MAIL_ADMIN_PASSWORD}" \
    "http://127.0.0.1:${HIVE_MAIL_ADMIN_PORT:-8809}/api/account" || true)
  [[ "$code" == "200" ]] && { echo "mail tls reloaded"; exit 0; }
  sleep 2
done
echo "mail tls copied but Stalwart did not become ready" >&2
exit 1
