#!/usr/bin/env python3
"""Idempotent Stalwart v1 post-bootstrap configuration for FDE2E Hive mail.

Run on the Hive host as root after the Stalwart container is healthy:
  python3 configure-stalwart.py
  python3 configure-stalwart.py --check   # validate relay env, no network

Reads MAIL_* from /opt/fde2e/hive/.env (or the process environment). The
admin JMAP endpoint defaults to the host-loopback published port 8809.
MAIL_DOMAIN may be a comma-separated list; this script only uses the first
(primary) entry. No secret is printed; the script only reports what it changed.
"""
import base64
import json
import os
import re
import sys
import urllib.request

ENV_PATH = "/opt/fde2e/hive/.env"

# Relay routes are keyed by this name so reruns update the existing route
# instead of creating a duplicate. MtaOutboundStrategy also hardcodes it.
RELAY_ROUTE_NAME = "resend"
RELAY_SECRET_VARIABLE = "MAIL_RELAY_PASSWORD"

# Defaults keep the historical Resend 465 implicit-TLS behaviour until
# load_environment() reads the deployment values.
BASE = "http://127.0.0.1:8809"
USER = ""
PASSWORD = ""
DOMAIN = "fde2e.com"
DOMAINS = ["fde2e.com"]
RELAY_HOST = "smtp.resend.com"
RELAY_PORT = 465
RELAY_USER = "resend"
RELAY_SECURITY = "implicit"
RELAY_IMPLICIT_TLS = True


def read_env(path):
    out = {}
    if os.path.exists(path):
        for line in open(path):
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                key, value = line.split("=", 1)
                out[key.strip()] = value.strip().strip("'\"")
    return out


def env(key, default=""):
    return os.environ.get(key) or read_env(ENV_PATH).get(key) or default


def parse_relay_security(raw):
    """Return (mode, implicit_tls) for MAIL_RELAY_SECURITY.

    Empty/unset means implicit (Resend 465). Both values are case-insensitive;
    anything else is a startup error rather than a silent fallback.
    """
    value = (raw or "").strip().lower()
    if value == "":
        value = "implicit"
    if value == "implicit":
        return value, True
    if value == "starttls":
        return value, False
    raise ValueError(f"must be one of implicit|starttls, got {raw!r}")


def load_environment():
    """Load MAIL_* globals from the process env or /opt/fde2e/hive/.env."""
    global BASE, USER, PASSWORD, DOMAIN, DOMAINS
    global RELAY_HOST, RELAY_PORT, RELAY_USER, RELAY_SECURITY, RELAY_IMPLICIT_TLS

    BASE = env("MAIL_ADMIN_URL", "http://127.0.0.1:8809").rstrip("/")
    raw_domains = env("MAIL_DOMAIN", "fde2e.com")
    DOMAINS = [part.strip().lower() for part in raw_domains.split(",") if part.strip()]
    if not DOMAINS:
        DOMAINS = ["fde2e.com"]
    DOMAIN = DOMAINS[0]  # primary domain; extra entries are registry-only
    USER = env("MAIL_ADMIN_USER", "admin@" + DOMAIN)
    PASSWORD = env("MAIL_ADMIN_PASSWORD")
    RELAY_HOST = env("MAIL_RELAY_HOST", "smtp.resend.com")
    try:
        RELAY_PORT = int(env("MAIL_RELAY_PORT", "465"))
    except ValueError as error:
        sys.exit(f"MAIL_RELAY_PORT must be an integer: {error}")
    RELAY_USER = env("MAIL_RELAY_USER", "resend")
    try:
        RELAY_SECURITY, RELAY_IMPLICIT_TLS = parse_relay_security(
            env("MAIL_RELAY_SECURITY", "implicit")
        )
    except ValueError as error:
        sys.exit(f"invalid MAIL_RELAY_SECURITY: {error}")


def authorization():
    return "Basic " + base64.b64encode(f"{USER}:{PASSWORD}".encode()).decode()



def call(method, args):
    body = {
        "using": ["urn:ietf:params:jmap:core", "urn:stalwart:jmap"],
        "methodCalls": [[method, args, "c1"]],
    }
    request = urllib.request.Request(
        BASE + "/jmap",
        data=json.dumps(body).encode(),
        headers={"Authorization": authorization(), "Content-Type": "application/json"},
    )
    with urllib.request.urlopen(request, timeout=30) as response:
        payload = json.load(response)
    return payload["methodResponses"][0][1]


def ensure_certificate():
    certs = call("x:Certificate/get", {}).get("list", [])
    if certs:
        print("certificate: present")
        return
    result = call(
        "x:Certificate/set",
        {
            "create": {
                "tls1": {
                    "certificate": {"@type": "File", "filePath": "/etc/stalwart/tls/fullchain.pem"},
                    "privateKey": {"@type": "File", "filePath": "/etc/stalwart/tls/privkey.pem"},
                }
            }
        },
    )
    print("certificate:", "created" if result.get("created") else result.get("notCreated", result))


def relay_route_fields():
    """Desired non-secret relay fields for the named route."""
    return {
        "host": RELAY_HOST,
        "port": RELAY_PORT,
        "protocol": "smtp",
        "implicitTls": RELAY_IMPLICIT_TLS,
        "allowInvalidCerts": False,
        "auth": {
            "@type": "Basic",
            "username": RELAY_USER,
            "secret": {"@type": "EnvironmentVariable", "variableName": RELAY_SECRET_VARIABLE},
        },
    }


def _int_or_none(value):
    try:
        return int(value)
    except (TypeError, ValueError):
        return None


def relay_route_drift(existing, desired):
    """Return the drifted fields for one route.

    The relay password is never read or printed: Stalwart resolves the
    MAIL_RELAY_PASSWORD EnvironmentVariable at send time, so "password" drift
    is detected by comparing the secret reference instead of plaintext.
    """
    drift = {}
    for field in ("host", "protocol"):
        if existing.get(field) != desired[field]:
            drift[field] = desired[field]
    if _int_or_none(existing.get("port")) != desired["port"]:
        drift["port"] = desired["port"]
    for field in ("implicitTls", "allowInvalidCerts"):
        if bool(existing.get(field, False)) != desired[field]:
            drift[field] = desired[field]
    auth = existing.get("auth") or {}
    secret = auth.get("secret")
    if not isinstance(secret, dict):
        secret = {}
    if (
        auth.get("@type", "Basic") != desired["auth"]["@type"]
        or auth.get("username") != desired["auth"]["username"]
        or secret.get("@type", "EnvironmentVariable") != desired["auth"]["secret"]["@type"]
        or secret.get("variableName") != desired["auth"]["secret"]["variableName"]
    ):
        drift["auth"] = desired["auth"]
    return drift


def ensure_relay():
    routes = call("x:MtaRoute/get", {}).get("list", [])
    matches = [route for route in routes if route.get("name") == RELAY_ROUTE_NAME]
    desired = relay_route_fields()
    create = {
        "@type": "Relay",
        "name": RELAY_ROUTE_NAME,
        "description": "Resend SMTP relay",
        **desired,
    }
    if not matches:
        result = call("x:MtaRoute/set", {"create": {RELAY_ROUTE_NAME: create}})
        if result.get("created"):
            print("relay: created")
            return
        sys.exit(f"relay: create failed: {result.get('notCreated', result)}")
    if len(matches) > 1:
        print(
            f"relay: warning: {len(matches)} routes named {RELAY_ROUTE_NAME}; "
            "updating the first, leaving duplicates untouched"
        )
    route = matches[0]
    drift = relay_route_drift(route, desired)
    if not drift:
        print("relay: unchanged")
        return
    route_id = route.get("id") or RELAY_ROUTE_NAME
    result = call("x:MtaRoute/set", {"update": {route_id: drift}})
    if result.get("updated") is not None:
        print("relay: updated (" + ", ".join(sorted(drift)) + ")")
        return
    sys.exit(f"relay: update failed: {result.get('notUpdated', result)}")


def ensure_outbound_route():
    current = call("x:MtaOutboundStrategy/get", {"ids": ["singleton"]}).get("list", [])
    route = {
        "match": {"0": {"if": "is_local_domain(rcpt_domain)", "then": "'local'"}},
        "else": "'resend'",
    }
    if not current:
        result = call("x:MtaOutboundStrategy/set", {"create": {"singleton": {"route": route}}})
        print("outbound-route:", "created" if result.get("created") else result.get("notCreated", result))
        return
    if current[0].get("route") == route:
        print("outbound-route: present")
        return
    result = call("x:MtaOutboundStrategy/set", {"update": {"singleton": {"route": route}}})
    print("outbound-route:", "updated" if result.get("updated") else result.get("notUpdated", result))


def ensure_submission_listener():
    listeners = call("x:NetworkListener/get", {}).get("list", [])
    if any("587" in str(listener.get("bind")) for listener in listeners):
        print("listener-587: present")
        return
    result = call(
        "x:NetworkListener/set",
        {
            "create": {
                "submission": {
                    "name": "submission",
                    "bind": {"[::]:587": True},
                    "protocol": "smtp",
                    "useTls": True,
                    "implicitTls": False,
                }
            }
        },
    )
    print("listener-587:", "created" if result.get("created") else result.get("notCreated", result))


def ensure_spam_disabled():
    current = call("x:SpamSettings/get", {"ids": ["singleton"]}).get("list", [])
    if not current:
        result = call("x:SpamSettings/set", {"create": {"singleton": {"enable": False}}})
        print("spam-filter:", "created-disabled" if result.get("created") else result.get("notCreated", result))
        return
    if current[0].get("enable") is False:
        print("spam-filter: disabled")
        return
    result = call("x:SpamSettings/set", {"update": {"singleton": {"enable": False}}})
    print("spam-filter:", "disabled" if result.get("updated") else result.get("notUpdated", result))


def ensure_admin_aliases():
    domains = call("x:Domain/get", {}).get("list", [])
    domain = next((item for item in domains if item.get("name") == DOMAIN), None)
    if not domain:
        print("aliases: domain missing")
        return
    accounts = call("x:Account/get", {}).get("list", [])
    admin = next(
        (item for item in accounts if item.get("emailAddress") == USER or item.get("name") == "admin"),
        None,
    )
    if not admin:
        print("aliases: admin account missing")
        return
    aliases = dict(admin.get("aliases") or {})
    existing = {value.get("name") for value in aliases.values() if isinstance(value, dict)}
    changed = False
    for name in ("postmaster", "abuse", "dmarc"):
        if name not in existing:
            aliases[str(len(aliases))] = {"name": name, "domainId": domain["id"]}
            changed = True
    if not changed:
        print("aliases: present")
        return
    result = call("x:Account/set", {"update": {admin["id"]: {"aliases": aliases}}})
    print("aliases:", "updated" if result.get("updated") else result.get("notUpdated", result))


FROM_HEADER_SIEVE = '''require ["variables", "envelope", "reject"];

if not string :is "${env.authenticated_as}" "" {
    if not address :all :comparator "i;unicode-casemap" :is "from" "${envelope.from}" {
        reject "550 5.7.1 The From header must match the sender address.";
    }
}
'''


def ensure_from_header_guard():
    """Reject authenticated submissions whose visible From differs from MAIL FROM.

    mustMatchSender covers only the envelope sender, so a mailbox user could
    otherwise send as any @domain address while DKIM/DMARC still pass.
    The DATA-stage script needs a Stalwart restart to take effect.
    """
    scripts = call("x:SieveSystemScript/get", {}).get("list", [])
    current = next((item for item in scripts if item.get("name") == "from-header"), None)
    if current is None:
        result = call(
            "x:SieveSystemScript/set",
            {
                "create": {
                    "fh1": {
                        "name": "from-header",
                        "description": "Require From header to match authenticated envelope sender",
                        "isActive": True,
                        "contents": FROM_HEADER_SIEVE,
                    }
                }
            },
        )
        print("from-header:", "created" if result.get("created") else result.get("notCreated", result))
    elif current.get("contents") != FROM_HEADER_SIEVE or not current.get("isActive"):
        result = call(
            "x:SieveSystemScript/set",
            {
                "update": {
                    current["id"]: {
                        "contents": FROM_HEADER_SIEVE,
                        "isActive": True,
                    }
                }
            },
        )
        print("from-header:", "updated" if result.get("updated") else result.get("notUpdated", result))
    else:
        print("from-header: present")
    result = call(
        "x:MtaStageData/set",
        {"update": {"singleton": {"script": {"else": "'from-header'"}}}},
    )
    print("from-header-stage:", "bound" if result.get("updated") is not None else result)


def dump_zone():
    domains = call("x:Domain/get", {}).get("list", [])
    domain = next((item for item in domains if item.get("name") == DOMAIN), None)
    if not domain:
        return
    path = "/opt/fde2e/hive/mail/dns-zone.txt"
    with open(path, "w") as handle:
        handle.write(domain.get("dnsZoneFile", ""))
    os.chmod(path, 0o600)
    print("zone-file:", path)


def print_check():
    """Print the resolved relay settings without touching Stalwart."""
    print(f"check: domains={','.join(DOMAINS)} primary={DOMAIN}")
    print(
        f"check: relay={RELAY_ROUTE_NAME} host={RELAY_HOST} port={RELAY_PORT} "
        f"user={RELAY_USER} security={RELAY_SECURITY} "
        f"implicitTls={'true' if RELAY_IMPLICIT_TLS else 'false'}"
    )
    print("check: no network calls made")


def main(argv):
    load_environment()
    if "--check" in argv:
        print_check()
        return
    if not PASSWORD:
        sys.exit("MAIL_ADMIN_PASSWORD is missing; run bootstrap-stalwart.sh first")

    ensure_certificate()
    ensure_relay()
    ensure_outbound_route()
    ensure_submission_listener()
    ensure_spam_disabled()
    ensure_admin_aliases()
    ensure_from_header_guard()
    dump_zone()
    print("stalwart-configure-complete")


if __name__ == "__main__":
    main(sys.argv[1:])
