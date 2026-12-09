#!/usr/bin/env python3
"""Development server for a static Econumo app (no dependencies).

usage: serve.py <dir> <port> <econumo-origin>
example: python3 serve.py . 5173 http://localhost:8181

Serves <dir> on localhost:<port>. A path with no file extension that is not a
file gets index.html, so every in-app path the app reports with `route`
(Econumo opens the frame at <origin><path>) loads the app. Sends
`Content-Security-Policy: frame-ancestors <econumo-origin>` so no other page
can frame the app. For production, use any static host that does the same.
"""
import http.server
import os
import sys

root, port, econumo = sys.argv[1], int(sys.argv[2]), sys.argv[3]


class Handler(http.server.SimpleHTTPRequestHandler):
    extensions_map = {
        **http.server.SimpleHTTPRequestHandler.extensions_map,
        ".js": "text/javascript",
        ".json": "application/json",
        ".svg": "image/svg+xml",
        ".png": "image/png",
    }

    def __init__(self, *a, **kw):
        super().__init__(*a, directory=root, **kw)

    def send_head(self):
        base = self.path.split("?", 1)[0].split("#", 1)[0]
        if not os.path.exists(self.translate_path(self.path)) and "." not in os.path.basename(base):
            self.path = "/index.html"
        return super().send_head()

    def end_headers(self):
        self.send_header("Content-Security-Policy", f"frame-ancestors {econumo}")
        self.send_header("Cache-Control", "no-store")
        super().end_headers()


httpd = http.server.ThreadingHTTPServer(("127.0.0.1", port), Handler)
print(f"serving {root} on http://localhost:{port}", flush=True)
httpd.serve_forever()
