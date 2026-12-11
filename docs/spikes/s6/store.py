# Stub credential store for spike S6 (HTTP ext_authz-style hook).
# AgentGateway calls GET /check/<mcp-server> with headers built from CEL (x-sub, x-azp, x-act, ...).
# Admin (port-forward only): POST /admin/token/<sub> {"token": "..."}   POST /admin/mode/<status>
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
TOKENS, MODE = {}, {"status": 403}
class H(BaseHTTPRequestHandler):
    def log_request(self, *a): pass
    def _send(self, code, obj, hdrs=None):
        b = json.dumps(obj).encode(); self.send_response(code)
        self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(b)))
        for k, v in (hdrs or {}).items(): self.send_header(k, v)
        self.end_headers(); self.wfile.write(b)
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0); body = json.loads(self.rfile.read(n) or b"{}")
        p = self.path.split("/")
        if p[1:3] == ["admin", "token"]:
            if body.get("token") is None: TOKENS.pop(p[3], None)
            else: TOKENS[p[3]] = body["token"]
            return self._send(200, {"ok": True})
        if p[1:3] == ["admin", "mode"]: MODE["status"] = int(p[3]); return self._send(200, {"ok": True})
        self.do_GET()
    do_PUT = do_GET = lambda self: self._check()
    def _check(self):
        h = {k.lower(): v for k, v in self.headers.items()}
        seen = {k: ("<present, %d chars>" % len(v) if k in ("authorization", "cookie") else v) for k, v in h.items()}
        sub, server = h.get("x-sub"), self.path.rstrip("/").split("/")[-1]
        tok = TOKENS.get(sub)
        print(json.dumps({"path": self.path, "sub": sub, "azp": h.get("x-azp"), "act": h.get("x-act"), "server": server,
                          "has_token": bool(tok), "headers_seen": seen}), flush=True)
        if tok:
            return self._send(200, {"ok": True}, {"x-upstream-authorization": "Bearer " + tok, "authorization": "Bearer " + tok,
                                                  "x-credential-user": sub or "", "x-cache-ttl": "20s"})
        return self._send(MODE["status"], {"error": "not_connected", "server": server, "connect_url": "https://harness.example/profile/connected-apps?connect=" + server},
                          {"x-harness-error": "not_connected", "x-cache-ttl": "0s", "www-authenticate": 'Bearer error="insufficient_scope", error_description="not_connected"'})
ThreadingHTTPServer(("0.0.0.0", 8080), H).serve_forever()
