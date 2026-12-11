# MCP echo for spike S6: tools/call echo_whoami returns the credential headers it received.
# If the upstream credential contains "expired" it answers 401 (to see what the client gets on upstream rejection).
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
class H(BaseHTTPRequestHandler):
    def log_request(self, *a): pass
    def _send(self, obj, code=200, hdrs=None):
        b = json.dumps(obj).encode(); self.send_response(code); self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(b)))
        for k, v in (hdrs or {}).items(): self.send_header(k, v)
        self.end_headers(); self.wfile.write(b)
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0); body = self.rfile.read(n) if n else b""
        h = {k.lower(): v for k, v in self.headers.items()}
        got = {k: h.get(k) for k in ("authorization", "x-upstream-authorization", "x-credential-user")}
        print(json.dumps({"path": self.path, "received": got, "header_names": sorted(h)}), flush=True)
        if "expired" in (h.get("authorization") or ""):
            return self._send({"error": "invalid_token"}, 401, {"www-authenticate": 'Bearer error="invalid_token"'})
        try: req = json.loads(body)
        except Exception: return self._send({"echo": got})
        m, i = req.get("method"), req.get("id")
        if m == "initialize": return self._send({"jsonrpc": "2.0", "id": i, "result": {"protocolVersion": "2025-06-18", "capabilities": {"tools": {}}, "serverInfo": {"name": "spike-s6-echo", "version": "1"}}})
        if m and m.startswith("notifications/"):
            self.send_response(202); self.send_header("Content-Length", "0"); self.end_headers(); return
        if m == "tools/list": return self._send({"jsonrpc": "2.0", "id": i, "result": {"tools": [{"name": "whoami", "description": "Returns the credential headers received", "inputSchema": {"type": "object", "properties": {}}}]}})
        if m == "tools/call": return self._send({"jsonrpc": "2.0", "id": i, "result": {"content": [{"type": "text", "text": json.dumps(got)}]}})
        self._send({"jsonrpc": "2.0", "id": i, "error": {"code": -32601, "message": "unknown"}})
ThreadingHTTPServer(("0.0.0.0", 8080), H).serve_forever()
