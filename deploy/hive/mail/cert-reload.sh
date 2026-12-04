#!/usr/bin/env bash
# Reload OpenResty and sync Stalwart after the dedicated mail certificate is
# installed or renewed. Installed as /opt/fde2e/hive/bin/mail-cert-reload.sh;
# used as acme.sh --install-cert --reloadcmd and from the daily mail cron as a
# backstop (a missed reload during renewal is repaired within 24h).
set -uo pipefail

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
HOST=$(env_value MAIL_HOSTNAME)
HOST=${HOST:-mail.fde2e.com}
HOST=$(printf '%s' "$HOST" | tr '[:upper:]' '[:lower:]')
KEY=$SSL_DIR/$HOST.key
FULLCHAIN=$SSL_DIR/$HOST.fullchain.pem
RC=0

# acme.sh renewals rewrite these files; make sure the modes survive.
[[ -f "$KEY" ]] && chmod 600 "$KEY"
[[ -f "$FULLCHAIN" ]] && chmod 644 "$FULLCHAIN"

CONTAINER=$(docker ps --format '{{.Names}}' | grep -m1 '^1Panel-openresty-' || true)
if [[ -z "$CONTAINER" ]]; then
  echo "openresty container not found; cannot reload nginx" >&2
  RC=1
elif docker exec "$CONTAINER" nginx -t; then
  docker exec "$CONTAINER" nginx -s reload || {
    echo "nginx reload failed in $CONTAINER" >&2
    RC=1
  }
else
  echo "nginx -t failed; certificate files were installed but nginx was not reloaded" >&2
  RC=1
fi

if ! "$ROOT/bin/mail-tls-sync.sh"; then
  echo "Stalwart TLS sync failed" >&2
  RC=1
fi

exit "$RC"
