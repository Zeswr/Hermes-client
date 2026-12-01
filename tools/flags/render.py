# Draws the PC's flags (internal/gui/frontend/flags/*.svg) as PNGs for the
# phone, which can't show SVG. A browser does the drawing, so the phone gets
# the same pictures as the PC's window:
#
#   python -I tools/flags/render.py internal/gui/frontend/flags android/common/assets/flags
#
# then open http://127.0.0.1:65095/ in a Chromium browser; the tab's title
# turns "done N" when all are written (66x44, 3:2). Stop the script after.
import http.server, os, re, sys
src, dst = sys.argv[1], sys.argv[2]
PAGE = b"""<!doctype html><meta charset=utf-8><body><script>
const W = 66, H = 44;
async function run() {
  const names = await (await fetch('/list')).json();
  let done = 0;
  for (const n of names) {
    const img = new Image();
    img.src = '/svg/' + n + '.svg';
    await img.decode();
    const c = document.createElement('canvas'); c.width = W; c.height = H;
    c.getContext('2d').drawImage(img, 0, 0, W, H);
    const blob = await new Promise(r => c.toBlob(r, 'image/png'));
    await fetch('/save/' + n, { method: 'POST', body: blob });
    done++;
  }
  document.title = 'done ' + done;
}
run().catch(e => document.title = 'error ' + e);
</script>"""
class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def send(self, code, body, ctype):
        self.send_response(code); self.send_header('Content-Type', ctype); self.end_headers(); self.wfile.write(body)
    def do_GET(self):
        if self.path == '/':
            return self.send(200, PAGE, 'text/html')
        if self.path == '/list':
            names = sorted(f[:-4] for f in os.listdir(src) if f.endswith('.svg'))
            return self.send(200, ('["' + '","'.join(names) + '"]').encode(), 'application/json')
        m = re.fullmatch(r'/png/([A-Za-z0-9_-]+)\.png', self.path)
        if m:
            return self.send(200, open(os.path.join(dst, m[1] + '.png'), 'rb').read(), 'image/png')
        m = re.fullmatch(r'/svg/([A-Za-z0-9_-]+)\.svg', self.path)
        if m:
            return self.send(200, open(os.path.join(src, m[1] + '.svg'), 'rb').read(), 'image/svg+xml')
        self.send(404, b'', 'text/plain')
    def do_POST(self):
        m = re.fullmatch(r'/save/([A-Za-z0-9_-]+)', self.path)
        if not m:
            return self.send(404, b'', 'text/plain')
        data = self.rfile.read(int(self.headers['Content-Length']))
        open(os.path.join(dst, m[1] + '.png'), 'wb').write(data)
        self.send(200, b'ok', 'text/plain')
http.server.ThreadingHTTPServer(('127.0.0.1', 65095), H).serve_forever()
