import json
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import urlparse, parse_qs

MASKED = "sk-magpie-key-\u2026e5a63e"


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass

    def _json(self, payload):
        body = json.dumps(payload).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        parsed = urlparse(self.path)
        query = parse_qs(parsed.query)
        if parsed.path == "/":
            cookie = self.headers.get("Cookie", "")
            if "magpie=ok" in cookie:
                self.send_response(200)
                self.end_headers()
                self.wfile.write(b"ok")
                return
            if query.get("k") == ["web-key"]:
                self.send_response(302)
                self.send_header("Set-Cookie", "magpie=ok; Path=/")
                self.send_header("Location", "/")
                self.end_headers()
                return
            self.send_response(401)
            self.end_headers()
            return
        if parsed.path == "/api/caller-keys":
            self._json({"keys": [
                {"id": "key-e2e", "name": "e2e", "masked": MASKED},
                {"id": "key-other", "name": "other", "masked": "sk-magpie-key-\u2026bbbbbb"},
            ]})
            return
        if parsed.path == "/api/usage/requests":
            caller = query.get("callerKey", [""])[0]
            period = query.get("period", ["30d"])[0]
            self._json({
                "callerKeys": [
                    {"callerKeyId": "key-e2e", "callerKeyName": "e2e", "calls": 2},
                    {"callerKeyId": "key-other", "callerKeyName": "other", "calls": 99},
                ],
                "period": period,
                "rows": [
                    {"route_id": 1, "callerKeyId": caller, "t": "2026-12-21T01:10:00Z", "agent": "zcode", "agentName": "ZCode", "provider": "opencode", "providerName": "OpenCode", "model": "deepseek-v4.1-flash", "model_name": "DeepSeek V4.1 Flash", "in": 900, "out": 200, "cache_read": 4800, "ms": 4384, "cost": 0.0081, "status": 200},
                    {"route_id": 2, "callerKeyId": caller, "t": "2026-12-21T01:08:00Z", "agent": "dive", "agentName": "Dive", "provider": "anthropic", "providerName": "Anthropic", "model": "claude", "model_name": "Claude", "in": 300, "out": 140, "cache_read": 800, "ms": 1511, "cost": 0.0042, "status": 200},
                ],
                "offset": int(query.get("offset", ["0"])[0]),
                "total": 2,
                "calls": 2,
                "errors": 0,
                "input": 1200,
                "output": 340,
                "cache_read": 5600,
                "cost": 0.0123,
                "by": {
                    "callerKey": [
                        {"id": "key-e2e", "calls": 2},
                        {"id": "key-other", "calls": 99},
                    ],
                    "model": [{"id": "deepseek-v4.1-flash", "calls": 2}],
                },
                "series": [{"label": "today", "calls": 2}],
            })
            return
        self.send_response(404)
        self.end_headers()


HTTPServer(("127.0.0.1", 18434), Handler).serve_forever()
