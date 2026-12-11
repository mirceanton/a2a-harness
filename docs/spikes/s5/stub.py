# Echo stub for spike S5: logs and returns the decoded claims of the bearer token it receives.
# Serves: any HTTP path (echo), MCP streamable-HTTP (initialize / tools/list / tools/call "whoami"),
# and an A2A v1.0 agent card + SendMessage so it can sit behind an `a2a` backend.
import base64, json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

def claims(auth):
    if not auth.lower().startswith("bearer "):
        return {"_note": "no bearer token", "authorization_present": bool(auth)}
    tok = auth.split(" ", 1)[1]
    try:
        p = tok.split(".")[1]; p += "=" * (-len(p) % 4)
        c = json.loads(base64.urlsafe_b64decode(p))
        return {k: c.get(k) for k in ("iss", "sub", "azp", "aud", "scope", "act", "preferred_username", "typ", "exp") if k in c}
    except Exception as e:
        return {"_note": "opaque/undecodable token", "error": str(e), "len": len(tok)}

class H(BaseHTTPRequestHandler):
    def _send(self, obj, code=200):
        b = json.dumps(obj).encode()
        self.send_response(code); self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def log_request(self, *a): pass
    def _who(self):
        c = claims(self.headers.get("Authorization", ""))
        print(json.dumps({"method": self.command, "path": self.path, "token": c}), flush=True)
        return c
    def do_GET(self):
        who = self._who()
        if self.path.endswith("/.well-known/agent-card.json"):
            return self._send({"name": "spike_s5", "description": "s5 stub", "version": "v1",
                "supportedInterfaces": [{"url": "http://spike-s5-stub.harness-spikes.svc.cluster.local:8080/a2a", "protocolBinding": "JSONRPC", "protocolVersion": "1.0"}],
                "capabilities": {"streaming": False}, "defaultInputModes": ["text"], "defaultOutputModes": ["text"], "skills": []})
        self._send({"echo": who})
    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0); body = self.rfile.read(n) if n else b""
        who = self._who()
        try: req = json.loads(body)
        except Exception: return self._send({"echo": who, "path": self.path})
        m, i = req.get("method"), req.get("id")
        if m == "initialize":
            return self._send({"jsonrpc": "2.0", "id": i, "result": {"protocolVersion": "2025-06-18", "capabilities": {"tools": {}}, "serverInfo": {"name": "spike-s5-echo", "version": "1"}}})
        if m and m.startswith("notifications/"):
            self.send_response(202); self.send_header("Content-Length", "0"); self.end_headers(); return
        if m == "tools/list":
            return self._send({"jsonrpc": "2.0", "id": i, "result": {"tools": [{"name": "whoami", "description": "Returns the token claims the server received", "inputSchema": {"type": "object", "properties": {}}}]}})
        if m == "tools/call":
            return self._send({"jsonrpc": "2.0", "id": i, "result": {"content": [{"type": "text", "text": json.dumps(who)}]}})
        if m in ("SendMessage", "message/send"):
            return self._send({"jsonrpc": "2.0", "id": i, "result": {"message": {"role": "ROLE_AGENT", "messageId": "m1", "parts": [{"text": json.dumps(who)}]}}})
        self._send({"jsonrpc": "2.0", "id": i, "error": {"code": -32601, "message": "unknown"}})

ThreadingHTTPServer(("0.0.0.0", 8080), H).serve_forever()
