#!/usr/bin/env python3
"""Idempotent Stalwart v1 post-bootstrap configuration for FDE2E Hive mail.

Run on the Hive host as root after the Stalwart container is healthy:
  python3 configure-stalwart.py

Reads MAIL_* from /opt/fde2e/hive/.env (or the process environment). The
admin JMAP endpoint defaults to the host-loopback published port 8809.
No secret is printed; the script only reports what it changed.
"""
import base64
import json
import os
import re
import sys
import urllib.request

ENV_PATH = "/opt/fde2e/hive/.env"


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


BASE = env("MAIL_ADMIN_URL", "http://127.0.0.1:8809").rstrip("/")
USER = env("MAIL_ADMIN_USER", "admin@fde2e.com")
PASSWORD = env("MAIL_ADMIN_PASSWORD")
DOMAIN = env("MAIL_DOMAIN", "fde2e.com")
RELAY_HOST = env("MAIL_RELAY_HOST", "smtp.resend.com")
RELAY_PORT = int(env("MAIL_RELAY_PORT", "465"))
RELAY_USER = env("MAIL_RELAY_USER", "resend")

if not PASSWORD:
    sys.exit("MAIL_ADMIN_PASSWORD is missing; run bootstrap-stalwart.sh first")

AUTH = base64.b64encode(f"{USER}:{PASSWORD}".encode()).decode()


def call(method, args):
    body = {
        "using": ["urn:ietf:params:jmap:core", "urn:stalwart:jmap"],
        "methodCalls": [[method, args, "c1"]],
    }
    request = urllib.request.Request(
        BASE + "/jmap",
        data=json.dumps(body).encode(),
        headers={"Authorization": "Basic " + AUTH, "Content-Type": "application/json"},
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


def ensure_relay():
    routes = call("x:MtaRoute/get", {}).get("list", [])
    if any(route.get("name") == "resend" for route in routes):
        print("relay: present")
        return
    result = call(
        "x:MtaRoute/set",
        {
            "create": {
                "resend": {
                    "@type": "Relay",
                    "name": "resend",
                    "description": "Resend SMTP relay",
                    "host": RELAY_HOST,
                    "port": RELAY_PORT,
                    "protocol": "smtp",
                    "implicitTls": True,
                    "allowInvalidCerts": False,
                    "auth": {
                        "@type": "Basic",
                        "username": RELAY_USER,
                        "secret": {"@type": "EnvironmentVariable", "variableName": "MAIL_RELAY_PASSWORD"},
                    },
                }
            }
        },
    )
    print("relay:", "created" if result.get("created") else result.get("notCreated", result))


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


ensure_certificate()
ensure_relay()
ensure_outbound_route()
ensure_submission_listener()
ensure_spam_disabled()
ensure_admin_aliases()
ensure_from_header_guard()
dump_zone()
print("stalwart-configure-complete")
