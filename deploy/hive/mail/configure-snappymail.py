#!/usr/bin/env python3
"""Configure SnappyMail for FDE2E Stalwart (idempotent, file-based).

The SnappyMail web admin panel is disabled at the OpenResty edge; domain
settings are maintained here. The container runs as www-data (uid 82) and
reads the files from /var/lib/snappymail (host volume).
"""
import glob
import json
import os
import re

BASE = "/opt/fde2e/hive/mail/snappymail/_data_/_default_"
ENV_PATH = "/opt/fde2e/hive/.env"


def env(key, default=""):
    if os.environ.get(key):
        return os.environ[key]
    if os.path.exists(ENV_PATH):
        for line in open(ENV_PATH):
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                k, v = line.split("=", 1)
                if k.strip() == key:
                    return v.strip().strip("'\"")
    return default


domain = env("MAIL_DOMAIN", "fde2e.com")
updated = []
for path in glob.glob(BASE + "/domains/*.json"):
    data = json.load(open(path))
    imap = data.setdefault("IMAP", {})
    smtp = data.setdefault("SMTP", {})
    sieve = data.setdefault("Sieve", {})
    imap.update({"host": "stalwart", "port": 993, "type": 1, "shortLogin": False, "lowerLogin": True, "verify_peer": False})
    smtp.update(
        {
            "host": "stalwart",
            "port": 465,
            "type": 1,
            "shortLogin": False,
            "lowerLogin": True,
            "useAuth": True,
            "setSender": False,
            "verify_peer": False,
        }
    )
    sieve.update({"host": "stalwart", "port": 4190, "type": 0, "enabled": False})
    with open(path, "w") as handle:
        json.dump(data, handle, indent=4)
    os.chown(path, 82, 82)
    os.chmod(path, 0o600)
    updated.append(os.path.basename(path))

ini = BASE + "/configs/application.ini"
if os.path.exists(ini):
    text = open(ini).read()
    text = re.sub(r"^title = .*$", 'title = "FDE2E 工作邮箱"', text, flags=re.M)
    text = re.sub(r"^default_domain = .*$", f'default_domain = "{domain}"', text, flags=re.M)
    text = re.sub(r"^allow_admin_panel = .*$", "allow_admin_panel = Off", text, flags=re.M)
    if "allow_admin_panel" not in text:
        text = text.replace("[webmail]", "[webmail]\nallow_admin_panel = Off", 1)
    open(ini, "w").write(text)
    os.chown(ini, 82, 82)
    os.chmod(ini, 0o600)

print("snappymail-domains:", ", ".join(updated) if updated else "none")
print("snappymail-default-domain:", domain)
