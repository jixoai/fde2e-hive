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
            bucket = "hour" if period in ("today", "last:24h") else "day"
            series = [
                {
                    "label": "12-19", "time": "2026-12-19T00:00:00Z", "calls": 1,
                    "input": 600, "output": 160, "cache_read": 3000, "cache_write": 50, "cost": 0.006,
                    "by": {
                        "model": {"deepseek-v4.1-flash": {"calls": 1, "tokens": 3760, "cost": 0.006}},
                        "modelAt": {"opencode/deepseek-v4.1-flash": {"calls": 1, "tokens": 3760, "cost": 0.006}},
                        "provider": {"opencode": {"calls": 1, "tokens": 3760, "cost": 0.006}},
                        "agent": {"zcode": {"calls": 1, "tokens": 3760, "cost": 0.006}},
                        "callerKey": {"key-e2e": {"calls": 1, "tokens": 3760, "cost": 0.006}, "key-other": {"calls": 99}},
                    },
                },
                {
                    "label": "12-20", "time": "2026-12-20T00:00:00Z", "calls": 1,
                    "input": 600, "output": 180, "cache_read": 2600, "cache_write": 50, "cost": 0.0063,
                    "by": {
                        "model": {"claude": {"calls": 1, "tokens": 3380, "cost": 0.0063}},
                        "modelAt": {"anthropic/claude": {"calls": 1, "tokens": 3380, "cost": 0.0063}},
                        "provider": {"anthropic": {"calls": 1, "tokens": 3380, "cost": 0.0063}},
                        "agent": {"dive": {"calls": 1, "tokens": 3380, "cost": 0.0063}},
                        "callerKey": {"key-e2e": {"calls": 1, "tokens": 3380, "cost": 0.0063}, "key-other": {"calls": 99}},
                    },
                },
                {
                    "label": "12-21", "time": "2026-12-21T00:00:00Z", "calls": 0,
                    "by": {"callerKey": {"key-e2e": {"calls": 0}, "key-other": {"calls": 99}}},
                },
            ]
            self._json({
                "callerKeys": [
                    {"callerKeyId": "key-e2e", "callerKeyName": "e2e", "calls": 2},
                    {"callerKeyId": "key-other", "callerKeyName": "other", "calls": 99},
                ],
                "period": period,
                "bucket": bucket,
                "rows": [
                    {"route_id": 1, "callerKeyId": caller, "t": "2026-12-21T01:10:00Z", "agent": "zcode", "agentName": "ZCode", "provider": "opencode", "providerName": "OpenCode", "model": "deepseek-v4.1-flash", "model_name": "DeepSeek V4.1 Flash", "in": 900, "out": 200, "cache_read": 4800, "cache_write": 40, "ms": 4384, "ttft_ms": 620, "cost": 0.0081, "status": 200},
                    {"route_id": 2, "callerKeyId": caller, "t": "2026-12-21T01:08:00Z", "agent": "dive", "agentName": "Dive", "provider": "anthropic", "providerName": "Anthropic", "model": "claude", "model_name": "Claude", "in": 300, "out": 140, "cache_read": 800, "cache_write": 10, "ms": 1511, "ttft_ms": 280, "cost": 0.0042, "status": 200},
                ],
                "offset": int(query.get("offset", ["0"])[0]),
                "total": 2,
                "calls": 2,
                "errors": 0,
                "retried": 0,
                "canceled": 0,
                "input": 1200,
                "output": 340,
                "cache_read": 5600,
                "cache_write": 50,
                "cache_hit_rate": 5600 / 6850,
                "reasoning": 0,
                "cost": 0.0123,
                "unpriced": 0,
                "timed": 2,
                "ttft_ms": 900,
                "decode_ms": 1200,
                "decode_out": 340,
                "decode_n": 2,
                "up_bytes": 12000,
                "down_bytes": 48000,
                "by": {
                    "callerKey": [
                        {"id": "key-e2e", "calls": 2},
                        {"id": "key-other", "calls": 99},
                    ],
                    "model": [
                        {"id": "deepseek-v4.1-flash", "name": "DeepSeek V4.1 Flash", "calls": 1, "input": 900, "output": 200, "cache_read": 4800, "cache_write": 40, "cost": 0.0081},
                        {"id": "claude", "name": "Claude", "calls": 1, "input": 300, "output": 140, "cache_read": 800, "cache_write": 10, "cost": 0.0042},
                    ],
                    "modelAt": [
                        {"id": "opencode/deepseek-v4.1-flash", "name": "DeepSeek V4.1 Flash · OpenCode", "calls": 1, "tokens": 5940, "cost": 0.0081},
                        {"id": "anthropic/claude", "name": "Claude · Anthropic", "calls": 1, "tokens": 1250, "cost": 0.0042},
                    ],
                    "provider": [
                        {"id": "opencode", "name": "OpenCode", "calls": 1, "input": 900, "output": 200, "cache_read": 4800, "cache_write": 40, "cost": 0.0081},
                        {"id": "anthropic", "name": "Anthropic", "calls": 1, "input": 300, "output": 140, "cache_read": 800, "cache_write": 10, "cost": 0.0042},
                    ],
                    "agent": [
                        {"id": "zcode", "name": "ZCode", "calls": 1, "input": 900, "output": 200, "cache_read": 4800, "cache_write": 40, "cost": 0.0081},
                        {"id": "dive", "name": "Dive", "calls": 1, "input": 300, "output": 140, "cache_read": 800, "cache_write": 10, "cost": 0.0042},
                    ],
                },
                "series": series,
            })
            return
        self.send_response(404)
        self.end_headers()


HTTPServer(("127.0.0.1", 18434), Handler).serve_forever()
