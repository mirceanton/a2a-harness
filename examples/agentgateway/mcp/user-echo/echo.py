# MCP echo for the user-mode live check. `whoami` returns what the server received: the Authorization scheme
# and the first 12 hex digits of the SHA-256 of the credential, so a tester can compare it with their own token
# (`printf %s "$TOKEN" | sha256sum | cut -c1-12`) while neither the response nor the pod log ever holds the token.
import hashlib, json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

def seen(headers):
    auth = headers.get("Authorization") or ""
    scheme, _, cred = auth.partition(" ")
    return {"authorization_present": bool(auth), "scheme": scheme, "sha256_prefix": hashlib.sha256(cred.encode()).hexdigest()[:12] if cred else None}

class H(BaseHTTPRequestHandler):
    def log_request(self, *a): pass
    def _send(self, obj, code=200):
        b = json.dumps(obj).encode()
        self.send_response(code); self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        try: req = json.loads(self.rfile.read(n) if n else b"{}")
        except Exception: return self._send({"error": "bad request"}, 400)
        m, i = req.get("method"), req.get("id")
        got = seen(self.headers)
        print(json.dumps({"method": m, **got}), flush=True)
        if m == "initialize": return self._send({"jsonrpc": "2.0", "id": i, "result": {"protocolVersion": "2025-06-18", "capabilities": {"tools": {}}, "serverInfo": {"name": "echo-user", "version": "1"}}})
        if m and m.startswith("notifications/"):
            self.send_response(202); self.send_header("Content-Length", "0"); self.end_headers(); return
        if m == "tools/list": return self._send({"jsonrpc": "2.0", "id": i, "result": {"tools": [{"name": "whoami", "description": "Describes the credential this server received", "inputSchema": {"type": "object", "properties": {}}}]}})
        if m == "tools/call": return self._send({"jsonrpc": "2.0", "id": i, "result": {"content": [{"type": "text", "text": json.dumps(got)}]}})
        self._send({"jsonrpc": "2.0", "id": i, "error": {"code": -32601, "message": "unknown"}})

ThreadingHTTPServer(("0.0.0.0", 8080), H).serve_forever()
