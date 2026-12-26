"""Synthetic E08 browser fixture; run only inside the disposable SSH guest.
Listens on guest loopback:18480. No external requests or real credentials.
"""
from collections import OrderedDict
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse
import html
import json
import re
import threading

MARKERS = ('alice-e08', 'bob-e08')
proofs = OrderedDict()
lock = threading.Lock()
nonce_re = re.compile(r'[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}')


class Site(BaseHTTPRequestHandler):
    def respond(self, body, mime='text/html; charset=utf-8', headers=()):
        if isinstance(body, str):
            body = body.encode()
        self.send_response(200)
        self.send_header('Content-Type', mime)
        self.send_header('Content-Length', str(len(body)))
        self.send_header('Cache-Control', 'no-store')
        for k, v in headers:
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        url = urlparse(self.path)
        query = parse_qs(url.query)
        marker = query.get('marker', [''])[0]
        cookie = ''
        for part in self.headers.get('Cookie', '').split(';'):
            key, _, value = part.strip().partition('=')
            if key == 'e08marker' and value in MARKERS:
                cookie = value
        if url.path == '/download':
            self.respond('SYNTHETIC_DISTANTGAZE_E08_DOWNLOAD\n', 'text/plain',
                         [('Content-Disposition', 'attachment; filename="e08-qa-download.txt"')])
            return
        if url.path in ('/proof', '/prove', '/proof-status'):
            expected = query.get('expect', [''])[0]
            nonce = query.get('nonce', [''])[0]
            if expected not in MARKERS or not nonce_re.fullmatch(nonce):
                self.send_error(400)
                return
            if url.path == '/proof':
                # Actual browser JS + same-origin HTTP cookie, not a local
                # profile read. Each test run uses a new nonce.
                self.respond('<!doctype html><meta charset="utf-8"><h1>Browser profile proof</h1><p id="status">Checking</p><script>'
                             'const p=new URLSearchParams(location.search);p.set("storage",localStorage.getItem("dg_e08_marker")||"");'
                             'fetch("/prove?"+p).then(r=>r.json()).then(v=>document.getElementById("status").textContent=v.ok?"OK":"Mismatch");</script>')
                return
            key = (expected, nonce)
            with lock:
                if url.path == '/prove':
                    proofs[key] = cookie == expected and query.get('storage', [''])[0] == expected
                    while len(proofs) > 64:
                        proofs.popitem(last=False)
                result = {'seen': key in proofs, 'ok': proofs.get(key, False)}
            self.respond(json.dumps(result), 'application/json')
            return
        if url.path not in ('/', '/set') or (url.path == '/set' and marker not in MARKERS):
            self.send_error(400)
            return
        if url.path != '/set':
            marker = ''
        header = [('Set-Cookie', f'e08marker={marker}; Max-Age=86400; Path=/; SameSite=Lax')] if marker else []
        self.respond(f'''<!doctype html><meta charset="utf-8"><title>DG E08 Synthetic Browser QA</title>
<style>body{{font:24px sans-serif;padding:32px;background:#d6e8ed;color:#173b48}}a{{display:block;margin:12px 0}}</style>
<h1>DG E08 Synthetic Browser QA</h1><p>Cookie marker: {html.escape(marker or cookie or 'none')}</p><p id="local">Local storage: pending</p>
<a href="/set?marker=alice-e08">Set Alice marker</a><a href="/set?marker=bob-e08">Set Bob marker</a><a href="/">Reload identity</a><a href="/download">Download synthetic file</a>
<script>const marker={json.dumps(marker)};if(marker)localStorage.setItem('dg_e08_marker',marker);document.getElementById('local').textContent='Local storage: '+(localStorage.getItem('dg_e08_marker')||'none')</script>''', headers=header)

    def log_message(self, *_):
        pass


if __name__ == '__main__':
    ThreadingHTTPServer(('127.0.0.1', 18480), Site).serve_forever()
