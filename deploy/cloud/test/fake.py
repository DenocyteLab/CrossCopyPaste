"""A fake package store and ntfy server, for test.sh.

Serves builds from DIR/blobs/<digest> and DIR/manifests/<reference> (a file
holding the digest it points at), as GitHub's package storage does, and keeps
each ntfy message's title in DIR/ntfy.log. Prints its port, then serves.
"""
import http.server
import json
import os
import sys

DIR = sys.argv[1]


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send(self, code, body=b"", headers=()):
        self.send_response(code)
        for k, v in headers:
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def do_GET(self):
        path = self.path.split("?")[0]
        if path == "/token":
            return self.send(200, json.dumps({"token": "t"}).encode())
        parts = path.split("/")
        # /v2/<owner>/<name>/manifests/<ref> and /v2/<owner>/<name>/blobs/<digest>
        if len(parts) == 6 and parts[4] == "manifests":
            ref = parts[5]
            if not ref.startswith("sha256:"):
                tag = os.path.join(DIR, "manifests", ref)
                if not os.path.exists(tag):
                    return self.send(404)
                ref = open(tag).read().strip()
            return self.blob(ref, [("Docker-Content-Digest", ref), ("Content-Type", "application/vnd.oci.image.manifest.v1+json")])
        if len(parts) == 6 and parts[4] == "blobs":
            return self.blob(parts[5], [])
        self.send(404)

    do_HEAD = do_GET

    def blob(self, digest, headers):
        f = os.path.join(DIR, "blobs", digest)
        if not os.path.exists(f):
            return self.send(404)
        self.send(200, open(f, "rb").read(), headers)

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0))).decode()
        with open(os.path.join(DIR, "ntfy.log"), "a") as log:
            log.write(f"{self.headers.get('Title')} | {body}\n")
        self.send(200)


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
print(server.server_address[1], flush=True)
server.serve_forever()
