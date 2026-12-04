#!/usr/bin/env bash
# Bootstrap + configure Stalwart v1 on the Hive host.
#
# Run as root on fde2e-cloud after deploy-go.sh has shipped the compose file:
#   sudo bash /opt/fde2e/hive/src/deploy/hive/mail/bootstrap-stalwart.sh
#
# Idempotent: if /etc/stalwart/config.json exists, the bootstrap step is
# skipped; post-bootstrap configuration always runs. Secrets are never echoed.
set -euo pipefail
umask 077
trap 'rm -f /tmp/stalwart-bootstrap.json /tmp/stalwart-bootstrap-response.json /root/mail-admin-secret.tmp' EXIT

ROOT=/opt/fde2e/hive
MAIL_DIR=$ROOT/mail
ENV_FILE=$ROOT/.env
COMPOSE=$ROOT/src/deploy/hive/docker-compose.go.yml
SCRIPT_DIR=$(cd "$(dirname "$0")" && pwd)
IMAGE=stalwartlabs/stalwart:v1.2.2
TMP_CONTAINER=fde2e-hive-stalwart-bootstrap
PROD_CONTAINER=fde2e-hive-stalwart
BOOTSTRAP_PORT=18080

[[ -f "$ENV_FILE" ]] || { echo "missing $ENV_FILE"; exit 1; }

# Read only the keys we need; sourcing the whole .env breaks on values with
# spaces in unquoted shell assignments (e.g. a display name).
env_value() {
  local key=$1 line value=""
  while IFS= read -r line; do
    case "$line" in
      "$key="*) value=${line#"$key="} ;;
    esac
  done < "$ENV_FILE"
  value=${value%$'\r'}
  if [[ ${#value} -ge 2 ]]; then
    case "$value" in
      \"*\") value=${value:1:${#value}-2} ;;
      \'*\') value=${value:1:${#value}-2} ;;
    esac
  fi
  printf '%s' "$value"
}

MAIL_DOMAIN=$(env_value MAIL_DOMAIN)
MAIL_HOSTNAME=$(env_value MAIL_HOSTNAME)
MAIL_ADMIN_USER=$(env_value MAIL_ADMIN_USER)
MAIL_ADMIN_PASSWORD=$(env_value MAIL_ADMIN_PASSWORD)

# MAIL_DOMAIN may be a comma-separated list; bootstrap the primary domain.
# Mirror Go/Python normalization: take the first item, trim surrounding
# whitespace and lowercase it before using it as the Stalwart domain/hostname.
DOMAIN=${MAIL_DOMAIN:-fde2e.com}
DOMAIN=${DOMAIN%%,*}
DOMAIN=$(printf '%s' "$DOMAIN" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' | tr '[:upper:]' '[:lower:]')
[[ -n "$DOMAIN" ]] || DOMAIN=fde2e.com
HOSTNAME=${MAIL_HOSTNAME:-mail.$DOMAIN}

# Fail before touching Stalwart if MAIL_DOMAIN / MAIL_RELAY_SECURITY are
# malformed. --check is offline and prints a readable error on stderr.
python3 "$SCRIPT_DIR/configure-stalwart.py" --check

install -d -m 755 -o 2000 -g 2000 "$MAIL_DIR/stalwart" "$MAIL_DIR/stalwart-etc"
install -d -m 700 "$MAIL_DIR/secrets"
install -d -m 750 -o 2000 -g 2000 "$MAIL_DIR/tls"
SSL_DIR=/opt/1panel/apps/openresty/openresty/www/alpha/_ssl
if [[ -f "$SSL_DIR/$HOSTNAME.fullchain.pem" && -f "$SSL_DIR/$HOSTNAME.key" ]]; then
  install -m 640 -o 2000 -g 2000 "$SSL_DIR/$HOSTNAME.fullchain.pem" "$MAIL_DIR/tls/fullchain.pem"
  install -m 640 -o 2000 -g 2000 "$SSL_DIR/$HOSTNAME.key" "$MAIL_DIR/tls/privkey.pem"
else
  echo "dedicated $HOSTNAME cert missing; using wildcard for Stalwart" >&2
  install -m 640 -o 2000 -g 2000 "$SSL_DIR/fullchain.pem" "$MAIL_DIR/tls/fullchain.pem"
  install -m 640 -o 2000 -g 2000 "$SSL_DIR/privkey.pem" "$MAIL_DIR/tls/privkey.pem"
fi

if [[ ! -f "$MAIL_DIR/stalwart-etc/config.json" ]]; then
  echo "== Stalwart bootstrap =="
  BOOTSTRAP_PASSWORD=$(openssl rand -hex 24)
  docker rm -f "$TMP_CONTAINER" >/dev/null 2>&1 || true
  docker run -d --name "$TMP_CONTAINER" \
    -p "127.0.0.1:${BOOTSTRAP_PORT}:8080" \
    -v "$MAIL_DIR/stalwart:/var/lib/stalwart" \
    -v "$MAIL_DIR/stalwart-etc:/etc/stalwart" \
    -v "$MAIL_DIR/tls:/etc/stalwart/tls:ro" \
    -e "STALWART_RECOVERY_ADMIN=admin:${BOOTSTRAP_PASSWORD}" \
    -e STALWART_RECOVERY_MODE_BIND=0.0.0.0 \
    -e STALWART_RECOVERY_MODE_PORT=8080 \
    "$IMAGE" >/dev/null

  code=""
  for _ in $(seq 1 150); do
    code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 \
      -u "admin:${BOOTSTRAP_PASSWORD}" "http://127.0.0.1:${BOOTSTRAP_PORT}/api/account" || true)
    [[ "$code" == "200" ]] && break
    sleep 2
  done
  if [[ "$code" != "200" ]]; then
    echo "bootstrap listener not ready (last code=$code)"
    docker logs --tail 30 "$TMP_CONTAINER" || true
    exit 1
  fi

  python3 - "$HOSTNAME" "$DOMAIN" <<'PY' > /tmp/stalwart-bootstrap.json
import json
import sys
hostname, domain = sys.argv[1], sys.argv[2]
obj = {
    "using": ["urn:ietf:params:jmap:core", "urn:stalwart:jmap"],
    "methodCalls": [["x:Bootstrap/set", {"update": {"singleton": {
        "defaultHostname": hostname,
        "defaultDomain": domain,
        "requestTlsCertificate": False,
        "generateDkimKeys": True,
        "dataStore": {"path": "/var/lib/stalwart/", "blobSize": 4096, "bufferSize": 134217728,
                      "poolWorkers": None, "cacheSize": None, "@type": "RocksDb"},
        "blobStore": {"@type": "Default"},
        "searchStore": {"@type": "Default"},
        "inMemoryStore": {"@type": "Default"},
        "directory": {"@type": "Internal"},
        "tracer": {"path": "/var/log/stalwart/", "prefix": "stalwart.log", "rotate": "daily",
                   "ansi": True, "multiline": False, "enable": True, "level": "info",
                   "lossy": False, "events": {}, "eventsPolicy": "exclude", "@type": "Log"},
        "dnsServer": {"@type": "Manual"},
    }}}, "c1"]],
}
print(json.dumps(obj))
PY
  curl -sS --max-time 30 -u "admin:${BOOTSTRAP_PASSWORD}" \
    -H 'Content-Type: application/json' -X POST \
    "http://127.0.0.1:${BOOTSTRAP_PORT}/jmap" -d @/tmp/stalwart-bootstrap.json \
    > /tmp/stalwart-bootstrap-response.json
  python3 - <<'PY'
import json
import os
raw = open('/tmp/stalwart-bootstrap-response.json').read()
data = json.loads(raw)
updated = data['methodResponses'][0][1].get('updated', {}).get('singleton', {})
secret = updated.get('secret', '')
if not secret:
    raise SystemExit('bootstrap failed: ' + raw[:500])
open('/root/mail-admin-secret.tmp', 'w').write(secret)
print('bootstrap admin created:', updated.get('username', ''))
PY
  python3 - <<'PY'
import os
secret = open('/root/mail-admin-secret.tmp').read().strip()
env = '/opt/fde2e/hive/.env'
lines = open(env).read().splitlines()
out, done = [], False
for line in lines:
    if line.startswith('MAIL_ADMIN_PASSWORD='):
        out.append('MAIL_ADMIN_PASSWORD=' + secret)
        done = True
    else:
        out.append(line)
if not done:
    out.append('MAIL_ADMIN_PASSWORD=' + secret)
open(env, 'w').write('\n'.join(out) + '\n')
os.chmod(env, 0o600)
os.makedirs('/opt/fde2e/hive/mail/secrets', exist_ok=True)
open('/opt/fde2e/hive/mail/secrets/admin.env', 'w').write(
    'MAIL_ADMIN_USER=admin@fde2e.com\nMAIL_ADMIN_PASSWORD=' + secret + '\n')
os.chmod('/opt/fde2e/hive/mail/secrets/admin.env', 0o600)
os.remove('/root/mail-admin-secret.tmp')
print('admin secret stored')
PY
  if grep -q '^MAIL_ADMIN_USER=' "$ENV_FILE"; then
    sed -i "s|^MAIL_ADMIN_USER=.*|MAIL_ADMIN_USER=admin@${DOMAIN}|" "$ENV_FILE"
  else
    printf 'MAIL_ADMIN_USER=admin@%s\n' "$DOMAIN" >> "$ENV_FILE"
  fi
  docker rm -f "$TMP_CONTAINER" >/dev/null
fi

echo "== start Stalwart =="
docker compose --env-file "$ENV_FILE" -f "$COMPOSE" up -d stalwart

MAIL_ADMIN_USER=$(env_value MAIL_ADMIN_USER)
MAIL_ADMIN_PASSWORD=$(env_value MAIL_ADMIN_PASSWORD)
code=""
for _ in $(seq 1 120); do
  code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 \
    -u "${MAIL_ADMIN_USER}:${MAIL_ADMIN_PASSWORD}" "http://127.0.0.1:8809/api/account" || true)
  [[ "$code" == "200" ]] && break
  sleep 2
done
if [[ "$code" != "200" ]]; then
  echo "Stalwart admin API not ready (last code=$code)"
  docker logs --tail 40 "$PROD_CONTAINER" || true
  exit 1
fi

echo "== configure Stalwart =="
python3 "$SCRIPT_DIR/configure-stalwart.py"

echo "== restart Stalwart to apply spam/route settings =="
docker restart fde2e-hive-stalwart >/dev/null
code=""
for _ in $(seq 1 120); do
  code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 \
    -u "${MAIL_ADMIN_USER}:${MAIL_ADMIN_PASSWORD}" "http://127.0.0.1:8809/api/account" || true)
  [[ "$code" == "200" ]] && break
  sleep 2
done
[[ "$code" == "200" ]] || { echo "Stalwart restart not ready"; exit 1; }

echo "== restart Hive API to pick up MAIL_* env =="
docker compose --env-file "$ENV_FILE" -f "$COMPOSE" up -d --force-recreate api >/dev/null

echo "== health =="
curl -s -o /dev/null -w 'mail webmail=%{http_code}\n' -L https://mail.fde2e.com/ || true
docker ps --filter name=fde2e-hive-stalwart --format '{{.Names}} {{.Status}}'
echo "mail-bootstrap-complete"
