"""Exercise public imports, clients, query arguments and headers over real HTTP."""

import argparse
import json
import os
import subprocess
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit

calls = []


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send(self, payload):
        assert self.headers["Authorization"] == "Bearer test-token"
        body = json.dumps(payload).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("X-Orq-Trace-Id", "trace-local")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
        calls.append(self.command)

    def do_GET(self):
        target = urlsplit(self.path)
        assert target.path == "/v2/agents"
        params = parse_qs(target.query)
        assert float(params.pop("limit")[0]) == 2
        assert params == {"starting_after": ["cursor+7"], "type": ["internal"]}
        self.send({"object": "list", "data": [], "has_more": False})

    def do_POST(self):
        assert self.path == "/v3/websearch"
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        assert body == {"provider": "exa", "query": "test", "limit": 1}
        self.send(
            {
                "items": [],
                "metadata": {"provider": "exa", "requestId": "r1", "latencyMs": 1, "query": "test"},
            }
        )


parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--language", choices=["typescript", "python"])
args = parser.parse_args()
consumers = {
    "typescript": ("node", "consumer.js", ["GET", "GET", "GET", "POST"]),
    "python": (sys.executable, "consumer.py", ["GET", "POST", "GET"]),
}
expected = []
with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        for language, (runner, file, requests) in consumers.items():
            if args.language and args.language != language:
                continue
            expected.extend(requests)
            subprocess.run(
                [runner, file, f"http://127.0.0.1:{server.server_port}"],
                check=True,
                timeout=60,
                env=dict(os.environ, NO_PROXY="localhost,127.0.0.1"),
            )
    finally:
        server.shutdown()
    assert calls == expected, calls
    print("Unchanged consumers passed against a local HTTP server.")
