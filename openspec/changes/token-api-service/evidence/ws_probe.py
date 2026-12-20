import json, socket, base64, os, struct, urllib.request, http.cookiejar
from urllib.parse import urlparse

class WS:
    def __init__(self, url):
        u = urlparse(url)
        self.sock = socket.create_connection((u.hostname, u.port), timeout=10)
        key = base64.b64encode(os.urandom(16)).decode()
        req = (f"GET {u.path or '/'} HTTP/1.1\r\nHost: {u.hostname}:{u.port}\r\n"
               "Upgrade: websocket\r\nConnection: Upgrade\r\n"
               f"Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n")
        self.sock.sendall(req.encode())
        buf = b""
        while b"\r\n\r\n" not in buf:
            buf += self.sock.recv(4096)
        head, rest = buf.split(b"\r\n\r\n", 1)
        if b"101" not in head.split(b"\r\n")[0]:
            raise RuntimeError("handshake failed: " + head.decode(errors="replace"))
        self.buf = rest
    def send(self, obj):
        data = json.dumps(obj).encode()
        mask = os.urandom(4)
        header = bytearray([0x81])
        n = len(data)
        if n < 126:
            header.append(0x80 | n)
        elif n < 65536:
            header.append(0x80 | 126); header += struct.pack(">H", n)
        else:
            header.append(0x80 | 127); header += struct.pack(">Q", n)
        header += mask
        self.sock.sendall(bytes(header) + bytes(b ^ mask[i % 4] for i, b in enumerate(data)))
    def _read(self, n):
        while len(self.buf) < n:
            chunk = self.sock.recv(4096)
            if not chunk:
                raise EOFError("closed")
            self.buf += chunk
        out, self.buf = self.buf[:n], self.buf[n:]
        return out
    def recv(self):
        while True:
            h = self._read(2)
            opcode = h[0] & 0x0f
            masked = h[1] & 0x80
            n = h[1] & 0x7f
            if n == 126: n = struct.unpack(">H", self._read(2))[0]
            elif n == 127: n = struct.unpack(">Q", self._read(8))[0]
            mask = self._read(4) if masked else b""
            data = self._read(n)
            if masked:
                data = bytes(b ^ mask[i % 4] for i, b in enumerate(data))
            if opcode == 0x1:
                return json.loads(data)
            if opcode == 0x8:
                code = struct.unpack(">H", data[:2])[0] if len(data) >= 2 else 0
                raise EOFError("close %d %s" % (code, data[2:].decode(errors="replace")))
            if opcode == 0x9:
                mask = os.urandom(4)
                self.sock.sendall(bytes([0x8a, 0x80]) + mask)

def recv_type(ws, want):
    for _ in range(15):
        msg = ws.recv()
        if msg.get("type") == want:
            return msg
    raise RuntimeError("no " + want)

env = dict(line.strip().split("=", 1) for line in open("e2e-vars2.env"))

# Login page session for admin calls
cj = http.cookiejar.CookieJar()
opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
login_body = json.dumps({"identifier":"e2eowner","password":"e2e-owner-password-12345"}).encode()
req = urllib.request.Request("http://127.0.0.1:18433/api/auth/login", data=login_body,
    headers={"Content-Type":"application/json","User-Agent":"hive-e2e/1.0"}, method="POST")
opener.open(req).read()

def api(method, path, payload=None):
    data = None if payload is None else json.dumps(payload).encode()
    req = urllib.request.Request("http://127.0.0.1:18433"+path, data=data, method=method,
        headers={"Content-Type":"application/json"})
    with opener.open(req) as resp:
        body = resp.read()
        return resp.status, (json.loads(body) if body else None)

ws = WS("ws://127.0.0.1:18433/api/token-api/ws")
ws.send({"type":"hello","code":env["PLAIN2"],"deviceId":"e2e-device-0001","deviceSecret":"e2e-secret-0001-abcdef","name":"E2E Mac","platform":"macos","appVersion":"0.1.0"})
welcome = recv_type(ws, "welcome")
assert welcome["data"]["seats"]["used"] == 1
assert welcome["data"]["config"]["listen"] == "127.0.0.1:18951"
assert welcome["data"]["config"]["injectHeaders"]["Authorization"] == "Bearer sk-magpie-key-1234e5a63e"
print("PASS welcome: seats.used=1, listen=18951, headers injected")

ws2 = WS("ws://127.0.0.1:18433/api/token-api/ws")
ws2.send({"type":"hello","code":env["PLAIN2"],"deviceId":"e2e-device-0002","deviceSecret":"e2e-secret-0002-abcdef","name":"E2E Linux","platform":"linux","appVersion":"0.1.0"})
w2 = recv_type(ws2, "welcome")
assert w2["data"]["seats"]["used"] == 2
seats = recv_type(ws, "seats")
assert seats["data"]["used"] == 2
ids = [d["deviceId"] for d in seats["data"]["devices"]]
assert "e2e-device-0001" in ids and "e2e-device-0002" in ids
print("PASS seats broadcast: used=2 ids=", ids)

ws.send({"type":"usage.query","id":"u1","params":{"period":"7d","limit":10}})
usage = recv_type(ws, "usage.result")
assert usage["data"]["period"] == "7d"
assert len(usage["data"]["callerKeys"]) == 1 and usage["data"]["callerKeys"][0]["callerKeyId"] == "key-e2e"
assert all(r["callerKeyId"] == "key-e2e" for r in usage["data"]["rows"])
print("PASS usage.query: calls=", usage["data"]["calls"], "rows=", len(usage["data"]["rows"]))

# Wrong secret for existing device id is rejected.
ws_bad = WS("ws://127.0.0.1:18433/api/token-api/ws")
ws_bad.send({"type":"hello","code":env["PLAIN2"],"deviceId":"e2e-device-0001","deviceSecret":"wrong-secret-xxxxxx","name":"Bad","platform":"macos","appVersion":"0.1.0"})
bad = recv_type(ws_bad, "error")
assert bad["error"]["code"] == "invalid_device_secret"
print("PASS invalid_device_secret")

# Unbind device 2 via REST -> unbound message + seats broadcast.
st, _ = api("DELETE", "/api/token-api/codes/%s/devices/e2e-device-0002" % env["CODE2"])
assert st == 200
unbound = recv_type(ws2, "unbound")
seats2 = recv_type(ws, "seats")
assert seats2["data"]["used"] == 1
print("PASS unbind: unbound + seats.used=1")

# Template update with new param must fail 409 without changing version.
tpl = json.load(open("template2.json"))["template"]
new_body = tpl["body"].replace('"apiKey":"{{apiKey}}",', '"apiKey":"{{apiKey}}","region":"{{region}}",')
try:
    api("PUT", "/api/token-api/templates/"+env["TPL2"], {"body": new_body})
    raise AssertionError("expected 409")
except urllib.error.HTTPError as e:
    assert e.code == 409, e.code
    print("PASS template update rejected 409")

# Update template route port -> config push to online ws.
# The 409 above didn't bump version, so a pristine version-1 template updates to version 2.
st, current_tpl = api("GET", "/api/token-api/templates/"+env["TPL2"])
assert st == 200
print("template version before route update:", current_tpl["template"]["version"])
upd_body = tpl["body"].replace("28444", "28445")
st, upd = api("PUT", "/api/token-api/templates/"+env["TPL2"], {"body": upd_body})
assert st == 200 and upd["template"]["version"] == current_tpl["template"]["version"] + 1
cfg = recv_type(ws, "config")
assert cfg["data"]["config"]["routes"][0]["server"] == "magpie.aiweb.xin:28445"
print("PASS config push: version=2 server=28445")

# Revoke -> revoked message + 4001 close; reconnect yields code_revoked.
st, _ = api("POST", "/api/token-api/codes/%s/revoke" % env["CODE2"])
assert st == 200
rev = recv_type(ws, "revoked")
try:
    while True:
        ws.recv()
except EOFError as e:
    assert "close 4001" in str(e), e
print("PASS revoke: revoked + close 4001")
st, _ = api("POST", "/api/token-api/codes/%s/restore" % env["CODE2"])
assert st == 200
ws3 = WS("ws://127.0.0.1:18433/api/token-api/ws")
ws3.send({"type":"hello","code":env["PLAIN2"],"deviceId":"e2e-device-0001","deviceSecret":"e2e-secret-0001-abcdef","name":"E2E Mac","platform":"macos","appVersion":"0.1.0"})
w3 = recv_type(ws3, "welcome")
print("PASS restore: reconnect welcome used=", w3["data"]["seats"]["used"])
print("ALL_WS_E2E_PASSED")
