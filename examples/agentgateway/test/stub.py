# Test stub standing in for every upstream of the reference config (used by validate.sh only).
#   /agents/<ns>/<name>[/.well-known/agent-card.json]   A2A v1.0: card, SendMessage, streaming (SSE, 1 event/s)
#   /agents/.../slow                                    SSE with a 5 s gap between events
#   /mcp                                                MCP streamable HTTP: tools echo_whoami and echo_danger;
#                                                       whoami returns the Authorization header it received
#   /check/<server>                                     credential store (the T25 contract: x-sub -> token, else 403);
#                                                       any HTTP method: the gateway repeats the client's
#   /v1/audio/transcriptions, /v1/audio/speech          OpenAI-compatible audio endpoints
# Admin: POST /admin/token/<sub> {"token": "..."} (via kubectl exec; unauthenticated, test only)
import base64
import json
import os
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

TOKENS = {}


def claims(auth):
    try:
        p = auth.split(" ", 1)[1].split(".")[1]
        p += "=" * (-len(p) % 4)
        c = json.loads(base64.urlsafe_b64decode(p))
        return {k: c.get(k) for k in ("sub", "azp", "aud", "act", "typ") if k in c}
    except Exception:
        return {"opaque": True}


class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a):
        pass

    def _send(self, code, obj, hdrs=None, raw=None, ctype="application/json"):
        b = raw if raw is not None else json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(b)))
        for k, v in (hdrs or {}).items():
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(b)

    def _sse(self, gap, n):
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Transfer-Encoding", "chunked")
        self.end_headers()
        who = claims(self.headers.get("Authorization", ""))
        for i in range(n):
            ev = {"jsonrpc": "2.0", "id": 1, "result": {"statusUpdate": {"taskId": "t1", "contextId": "c1", "status": {"state": "TASK_STATE_WORKING", "message": {"role": "ROLE_AGENT", "parts": [{"text": f"tick {i} {json.dumps(who)}"}]}}}}}
            d = f"data: {json.dumps(ev)}\n\n".encode()
            self.wfile.write(b"%x\r\n%s\r\n" % (len(d), d))
            self.wfile.flush()
            time.sleep(gap)
        self.wfile.write(b"0\r\n\r\n")
        self.wfile.flush()

    def do_GET(self):
        who = claims(self.headers.get("Authorization", ""))
        print(json.dumps({"GET": self.path, "token": who}), flush=True)
        if self.path.endswith("/.well-known/agent-card.json"):
            return self._send(200, {"name": "stub", "description": "t09 stub", "version": "v1", "skills": [],
                                    "supportedInterfaces": [{"url": "http://stub.invalid" + self.path.rsplit("/.well-known", 1)[0], "protocolBinding": "JSONRPC", "protocolVersion": "1.0"}],
                                    "capabilities": {"streaming": True}, "defaultInputModes": ["text"], "defaultOutputModes": ["text"]})
        if self.path.startswith("/check/"):
            return self._check()
        self._send(200, {"path": self.path, "token": who})

    def _check(self):
        h = {k.lower(): v for k, v in self.headers.items()}
        tok = TOKENS.get(h.get("x-sub"))
        print(json.dumps({"check": self.path, "method": self.command, "sub": h.get("x-sub"), "azp": h.get("x-azp"), "act": h.get("x-act"), "tool": h.get("x-mcp-tool"), "connected": bool(tok)}), flush=True)
        if h.get("x-secret") != os.environ.get("STORE_SECRET", "test-secret"):
            return self._send(403, {"error": "bad_secret"})
        if tok:
            return self._send(200, {}, {"authorization": "Bearer " + tok, "x-cache-ttl": "20s"})
        return self._send(403, {"error": "not_connected", "server": self.path.rsplit("/", 1)[-1], "connect_url": "https://harness.example/profile/connected-apps"},
                          {"x-harness-error": "not_connected", "x-cache-ttl": "0s"})

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(n) if n else b""
        if self.path.startswith("/admin/token/"):
            TOKENS[self.path.rsplit("/", 1)[-1]] = json.loads(body)["token"]
            return self._send(200, {"ok": True})
        if self.path.startswith("/check/"):
            return self._check()  # the gateway repeats the client's method (POST for MCP) on the auth call
        auth = self.headers.get("Authorization", "")
        print(json.dumps({"POST": self.path, "authorization": ("Bearer <jwt>" if auth.count(".") == 2 else auth), "token": claims(auth)}), flush=True)
        if self.path.startswith("/agents/"):
            if self.path.endswith("/slow"):
                return self._sse(5, 4)
            try:
                method = json.loads(body).get("method")
            except Exception:
                method = None
            if method == "SendStreamingMessage":
                return self._sse(1, 4)
            return self._send(200, {"jsonrpc": "2.0", "id": 1, "result": {"message": {"role": "ROLE_AGENT", "messageId": "m1", "parts": [{"text": json.dumps(claims(auth))}]}}})
        if self.path.startswith("/v1/audio/transcriptions"):
            return self._send(200, {"text": "hello from the stub", "token": claims(auth)})
        if self.path.startswith("/v1/audio/speech"):
            return self._send(200, None, raw=b"RIFFstub-audio", ctype="audio/wav")
        if self.path.startswith("/mcp"):
            try:
                req = json.loads(body)
            except Exception:
                return self._send(400, {})
            m, i = req.get("method"), req.get("id")
            if m == "initialize":
                return self._send(200, {"jsonrpc": "2.0", "id": i, "result": {"protocolVersion": "2025-06-18", "capabilities": {"tools": {}}, "serverInfo": {"name": "t09-stub", "version": "1"}}})
            if m and m.startswith("notifications/"):
                return self._send(202, None, raw=b"")
            if m == "tools/list":
                tools = [{"name": t, "description": t, "inputSchema": {"type": "object", "properties": {}}} for t in ("whoami", "danger")]
                return self._send(200, {"jsonrpc": "2.0", "id": i, "result": {"tools": tools}})
            if m == "tools/call":
                text = json.dumps({"authorization": ("Bearer <jwt>" if auth.count(".") == 2 else auth), "token": claims(auth)})
                return self._send(200, {"jsonrpc": "2.0", "id": i, "result": {"content": [{"type": "text", "text": text}]}})
        self._send(404, {"error": "unknown"})


ThreadingHTTPServer(("0.0.0.0", 8080), H).serve_forever()
