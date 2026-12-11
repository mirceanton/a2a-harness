# Stub A2A v1.0 server: replays a captured Kagent SSE stream with 1s between events.
import json, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
CARD = {"supportedInterfaces":[{"url":"http://spike-s1-stub.harness-spikes.svc.cluster.local:8080/agents/x/y","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],
        "capabilities":{"pushNotifications":False,"streaming":True},"defaultInputModes":["text"],"defaultOutputModes":["text"],
        "description":"stub","name":"stub","skills":[],"version":"v1"}
EVENTS = [e for e in open('/data/raw.sse').read().split('\n\n') if e.strip()]
class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def do_GET(self):
        b = json.dumps(CARD).encode()
        self.send_response(200); self.send_header('Content-Type','application/json'); self.send_header('Content-Length',str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_POST(self):
        n = int(self.headers.get('Content-Length', 0)); self.rfile.read(n)
        self.send_response(200); self.send_header('Content-Type','text/event-stream'); self.send_header('Cache-Control','no-cache'); self.send_header('Transfer-Encoding','chunked'); self.end_headers()
        for e in EVENTS:
            d = (e + '\n\n').encode()
            self.wfile.write(b'%x\r\n%s\r\n' % (len(d), d)); self.wfile.flush(); time.sleep(1)
        self.wfile.write(b'0\r\n\r\n'); self.wfile.flush()
ThreadingHTTPServer(('0.0.0.0', 8080), H).serve_forever()
