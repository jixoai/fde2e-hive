#!/usr/bin/env bash
# Copy a renewed *.fde2e.com certificate into the mail stack and restart
# Stalwart only when the files actually changed. Installed by deploy-go.sh;
# run daily from /etc/cron.d/fde2e-hive-mail (after the 1Panel/acme renewal).
set -euo pipefail

ROOT=/opt/fde2e/hive
SRC=/opt/1panel/apps/openresty/openresty/www/alpha/_ssl
DST=$ROOT/mail/tls
set -a
# shellcheck disable=SC1091
. "$ROOT/.env"
set +a

if cmp -s "$SRC/fullchain.pem" "$DST/fullchain.pem" && cmp -s "$SRC/privkey.pem" "$DST/privkey.pem"; then
  echo "mail tls unchanged"
  exit 0
fi

install -m 640 -o 2000 -g 2000 "$SRC/fullchain.pem" "$DST/fullchain.pem"
install -m 640 -o 2000 -g 2000 "$SRC/privkey.pem" "$DST/privkey.pem"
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
