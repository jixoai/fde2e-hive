#!/usr/bin/env bash
# Issue/renew the dedicated mail.fde2e.com certificate with Let's Encrypt.
# Run as root on fde2e-cloud:
#
#   sudo bash .../issue-cert.sh --staging --dns dns_ali
#   sudo bash .../issue-cert.sh --force   --dns dns_ali
#
# Validation modes:
#   * default: HTTP-01 through the OpenResty webroot on port 80.
#   * --dns dns_ali: DNS-01 through the existing acme.sh Aliyun credentials.
#     Production currently uses DNS-01 because overseas port 80 is intercepted
#     before nginx (HTTP-01 gets 403 from Let's Encrypt).
#
# Staging is validation-only: it never installs or reloads anything.
# Production issues, installs the key/fullchain under OpenResty's _ssl dir,
# reloads nginx and syncs Stalwart through mail-cert-reload.sh.
set -euo pipefail
umask 077

ROOT=/opt/fde2e/hive
ACME_HOME=${ACME_HOME:-/root/.acme.sh}
ACME=$ACME_HOME/acme.sh
NGINX_CONF_DIR=/opt/1panel/apps/openresty/openresty/conf/conf.d
VHOST=$NGINX_CONF_DIR/mail.fde2e.com.conf
RELOAD_CMD=$ROOT/bin/mail-cert-reload.sh
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO_VHOST=$SCRIPT_DIR/../nginx/mail.fde2e.com.conf
PROD_SERVER=https://acme-v02.api.letsencrypt.org/directory
STAGING_SERVER=https://acme-staging-v02.api.letsencrypt.org/directory

# Read only the keys we need. Sourcing the whole .env breaks on valid shell
# assignments whose values contain spaces (e.g. a display name).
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
WEBROOT=$(env_value MAIL_ACME_WEBROOT)
WEBROOT=${WEBROOT:-/opt/1panel/apps/openresty/openresty/www/alpha/acme}
HOST=$(env_value MAIL_HOSTNAME)
HOST=${HOST:-mail.fde2e.com}
HOST=$(printf '%s' "$HOST" | tr '[:upper:]' '[:lower:]')
CERT=$SSL_DIR/$HOST.fullchain.pem
KEY=$SSL_DIR/$HOST.key

STAGING=0
FORCE=0
INSTALL=1
DNS_PLUGIN=""

usage() {
  cat <<'EOF'
Issue/renew the dedicated mail.fde2e.com certificate with Let's Encrypt.
Run as root on fde2e-cloud:

  sudo bash /opt/fde2e/hive/src/deploy/hive/mail/issue-cert.sh --staging --dns dns_ali
  sudo bash /opt/fde2e/hive/src/deploy/hive/mail/issue-cert.sh --force   --dns dns_ali

Default validation is HTTP-01 through the OpenResty webroot on port 80.
Use --dns dns_ali for DNS-01 with the existing acme.sh Aliyun credentials;
production currently uses DNS-01 because overseas port 80 is intercepted.

Staging is validation-only: it never installs or reloads anything.
Production issues, installs the key/fullchain under OpenResty's _ssl dir,
reloads nginx and syncs Stalwart through mail-cert-reload.sh.

usage: issue-cert.sh [--staging|--production] [--force] [--no-install] [--dns dns_ali]
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --staging) STAGING=1 ;;
    --production) STAGING=0 ;;
    --force) FORCE=1 ;;
    --no-install) INSTALL=0 ;;
    --dns)
      [[ $# -ge 2 && -n "$2" ]] || { echo "missing value for --dns" >&2; exit 2; }
      DNS_PLUGIN=$2
      shift
      ;;
    --dns=*)
      DNS_PLUGIN=${1#*=}
      [[ -n "$DNS_PLUGIN" ]] || { echo "missing value for --dns" >&2; exit 2; }
      ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done

log() { printf '%s\n' "$*"; }
die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }

[[ $(id -u) -eq 0 ]] || die "run as root (sudo bash $0)"
[[ -x "$ACME" ]] || die "acme.sh not found at $ACME"
[[ -d "$SSL_DIR" ]] || die "OpenResty ssl dir not found: $SSL_DIR"

# A staging run rewrites the same acme.sh record as production. Refuse once a
# production certificate is installed or recorded, otherwise a later staging
# re-validation could make the cron/renewal hook deploy a staging certificate.
if [[ "$STAGING" -eq 1 ]]; then
  [[ -f "$CERT" ]] \
    && die "refusing --staging: production cert already installed at $CERT; use a separate ACME_HOME for staging"
  ACME_CONF=$ACME_HOME/${HOST}_ecc/${HOST}.conf
  if [[ -f "$ACME_CONF" ]] && grep -q 'acme-v02.api.letsencrypt.org' "$ACME_CONF"; then
    die "refusing --staging: $ACME_CONF already tracks a production certificate; use a separate ACME_HOME"
  fi
fi

nginx_container() {
  docker ps --format '{{.Names}}' | grep -m1 '^1Panel-openresty-' || true
}

nginx_test_reload() {
  local c
  c=$(nginx_container)
  [[ -n "$c" ]] || die "OpenResty container (1Panel-openresty-*) not found"
  docker exec "$c" nginx -t || die "nginx -t failed; not reloading"
  docker exec "$c" nginx -s reload || die "nginx reload failed"
  # Graceful reload keeps old workers briefly; let the new config take over
  # before probing it.
  sleep 1
  log "nginx reloaded in $c"
}

# Install $1 as the mail vhost, keeping one timestamped backup of the old file.
install_vhost() {
  local src=$1 backup
  [[ -f "$src" ]] || return 1
  if [[ -f "$VHOST" ]] && cmp -s "$src" "$VHOST"; then
    return 0
  fi
  if [[ -f "$VHOST" ]]; then
    backup=$VHOST.pre-cert-$(date +%Y%m%d-%H%M%S)
    cp -a "$VHOST" "$backup"
    log "backed up $VHOST -> $backup"
  fi
  install -m 644 "$src" "$VHOST"
  log "installed $VHOST"
}

# Before the first issuance the final vhost points at certificate files that
# do not exist yet, so nginx would refuse to load it. Install a wildcard
# bootstrap copy that keeps the ACME location on port 80; after issuance the
# final vhost is installed.
prepare_vhost() {
  local tmp
  if [[ -f "$CERT" && -f "$KEY" ]]; then
    if [[ -f "$REPO_VHOST" ]] && { [[ ! -f "$VHOST" ]] || ! cmp -s "$REPO_VHOST" "$VHOST"; }; then
      install_vhost "$REPO_VHOST"
      nginx_test_reload
    fi
    return 0
  fi

  [[ -f "$REPO_VHOST" ]] || {
    grep -q 'acme-challenge' "$VHOST" 2>/dev/null \
      || die "$REPO_VHOST missing and installed vhost has no ACME location"
    nginx_test_reload
    return 0
  }

  tmp=$(mktemp)
  sed -e 's#/www/alpha/_ssl/[^; ]*fullchain\.pem#/www/alpha/_ssl/fullchain.pem#' \
      -e 's#/www/alpha/_ssl/[^; ]*\.key#/www/alpha/_ssl/privkey.pem#' \
      "$REPO_VHOST" > "$tmp"
  grep -q 'acme-challenge' "$tmp" \
    || { rm -f "$tmp"; die "repo mail vhost lacks an ACME challenge location"; }
  if [[ -f "$VHOST" ]] && cmp -s "$tmp" "$VHOST"; then
    rm -f "$tmp"
    nginx_test_reload
    return 0
  fi
  install_vhost "$tmp"
  rm -f "$tmp"
  nginx_test_reload
}

# Prove that the running nginx serves the webroot before asking Let's Encrypt
# to validate it. This catches a missing ACME location or a port-80 redirect.
http01_preflight() {
  local probe body i
  install -d -m 755 "$WEBROOT/.well-known/acme-challenge"
  probe=".well-known/acme-challenge/preflight-$$-$RANDOM"
  printf 'hive-acme-preflight-%s\n' "$$" > "$WEBROOT/$probe"
  chmod 644 "$WEBROOT/$probe"
  # shellcheck disable=SC2064
  trap "rm -f '$WEBROOT/$probe'" EXIT

  body=""
  for i in 1 2 3 4 5; do
    body=$(curl --noproxy '*' -fsS --max-time 5 -H "Host: $HOST" \
      "http://127.0.0.1/$probe" || true)
    [[ "$body" == hive-acme-preflight-* ]] && break
    sleep 1
  done
  [[ "$body" == hive-acme-preflight-* ]] \
    || die "nginx did not serve http://$HOST/.well-known/acme-challenge/ (port 80/ACME location)"

  rm -f "$WEBROOT/$probe"
  trap - EXIT
  log "HTTP-01 preflight ok: nginx serves $WEBROOT/.well-known/acme-challenge/"
}

issue() {
  local server=$1 args
  if [[ -n "$DNS_PLUGIN" ]]; then
    args=(--issue --home "$ACME_HOME" --server "$server"
      -d "$HOST" --keylength ec-256 --dns "$DNS_PLUGIN")
  else
    args=(--issue --home "$ACME_HOME" --server "$server" --webroot "$WEBROOT"
      -d "$HOST" --keylength ec-256)
  fi
  [[ "$FORCE" -eq 1 ]] && args+=(--force)
  log "requesting certificate for $HOST via $server (${DNS_PLUGIN:-http-01})"
  if ! "$ACME" "${args[@]}"; then
    die "acme.sh failed; see $ACME_HOME/acme.sh.log (no private key is printed)"
  fi
}

show_cert() {
  local file=$1
  [[ -f "$file" ]] || die "certificate not found: $file"
  openssl x509 -in "$file" -noout -subject -issuer -dates
  openssl x509 -in "$file" -noout -text 2>/dev/null \
    | grep -A1 'Subject Alternative Name' || true
}

if [[ -n "$DNS_PLUGIN" ]]; then
  [[ -f "$ACME_HOME/dnsapi/$DNS_PLUGIN.sh" ]] \
    || die "acme.sh DNS plugin not found: $ACME_HOME/dnsapi/$DNS_PLUGIN.sh"
  log "validation mode: DNS-01 via $DNS_PLUGIN (nginx is not touched)"
else
  prepare_vhost
  http01_preflight
fi

if [[ "$STAGING" -eq 1 ]]; then
  issue "$STAGING_SERVER"
  show_cert "$ACME_HOME/${HOST}_ecc/${HOST}.cer"
  log "staging certificate validated; nothing installed or reloaded"
  exit 0
fi

issue "$PROD_SERVER"

if [[ "$INSTALL" -eq 0 ]]; then
  show_cert "$ACME_HOME/${HOST}_ecc/${HOST}.cer"
  log "production certificate issued; --no-install skipped deployment"
  exit 0
fi

[[ -x "$RELOAD_CMD" ]] || die "missing executable $RELOAD_CMD"
"$ACME" --install-cert -d "$HOST" --ecc --home "$ACME_HOME" \
  --key-file "$KEY" --fullchain-file "$CERT" --reloadcmd "$RELOAD_CMD"

chmod 600 "$KEY"
chmod 644 "$CERT"
[[ -f "$REPO_VHOST" ]] && install_vhost "$REPO_VHOST"
# install-cert already invoked the reload hook; run it once more after the
# final vhost is in place. tls-sync is idempotent and will not restart
# Stalwart when the files already match.
"$RELOAD_CMD"

show_cert "$CERT"
log "dedicated certificate installed: $CERT"
