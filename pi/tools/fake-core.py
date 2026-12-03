#!/usr/bin/env python3
"""Stand-in for the Go core's HTTP side, for bench-testing the kiosk browser on a Pi
before (or without) a CMS. Serves the same routes the core does: /player/, /files/,
/info, /events (SSE) and accepts POST /stats, /faults, /trigger...

It plays one generated layout: an image, an HTML text widget and a video side by side.

  python3 fake-core.py --web-dir ../web/dist --video sample-1080p.mp4 [--image photo.jpg]

Then open http://127.0.0.1:9696/player/ in the browser under test.
Stdlib only, so it runs on Raspberry Pi OS Lite as-is.
"""
import argparse, json, os, shutil, tempfile, time
from http.server import ThreadingHTTPServer, SimpleHTTPRequestHandler

XLF = """<?xml version="1.0"?>
<layout width="1920" height="1080" bgcolor="#000000" schemaVersion="4">
  <region id="1" width="960" height="1080" top="0" left="0">
    <media id="1" type="image" render="native" duration="3600" fileId="1"><options><uri>{image}</uri><scaleType>center</scaleType></options></media>
  </region>
  <region id="2" width="960" height="540" top="0" left="960">
    <media id="2" type="text" render="html" duration="3600"><options/></media>
  </region>
  <region id="3" width="960" height="540" top="540" left="960">
    <media id="3" type="video" render="native" duration="0" fileId="3"><options><uri>{video}</uri><mute>1</mute><loop>1</loop></options></media>
  </region>
</layout>
"""

TEXT_HTML = """<!DOCTYPE html><html><body style="margin:0;background:#123;color:#fff;font:64px sans-serif;
display:flex;align-items:center;justify-content:center;height:100vh"><div id="t"></div>
<script>setInterval(()=>t.textContent=new Date().toLocaleTimeString(),250)</script></body></html>"""

# 1x1 PNG, used when no --image is given.
PIXEL = bytes.fromhex("89504e470d0a1a0a0000000d4948445200000001000000010806000000"
                      "1f15c4890000000d49444154789c6360f8cfc0f01f0005000201e2b8"
                      "a3c80000000049454e44ae426082")


def make_library(args):
    lib = tempfile.mkdtemp(prefix="xibo-fake-lib-")
    image = "image" + (os.path.splitext(args.image)[1] if args.image else ".png")
    if args.image:
        shutil.copy(args.image, os.path.join(lib, image))
    else:
        open(os.path.join(lib, image), "wb").write(PIXEL)
    video = "video" + os.path.splitext(args.video)[1] if args.video else "none.mp4"
    if args.video:
        os.symlink(os.path.abspath(args.video), os.path.join(lib, video))
    open(os.path.join(lib, "1.xlf"), "w").write(XLF.format(image=image, video=video))
    open(os.path.join(lib, "layout_1_region_2_media_2.html"), "w").write(TEXT_HTML)
    return lib


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--web-dir", required=True)
    p.add_argument("--video")
    p.add_argument("--image")
    p.add_argument("--listen", default="127.0.0.1:9696")
    args = p.parse_args()
    lib, web = make_library(args), os.path.abspath(args.web_dir)
    item = {"layoutId": 1, "path": "1.xlf", "shortPath": "1.xlf", "scheduleId": 1,
            "shareOfVoice": 0, "duration": 3600, "response": {"$": {"file": "1"}}}
    layouts = json.dumps({"loop": [item], "unique": [item], "overlays": []})

    class H(SimpleHTTPRequestHandler):
        def translate_path(self, path):
            path = path.split("?", 1)[0]
            for prefix, root in (("/player/", web), ("/files/", lib)):
                if path.startswith(prefix):
                    self.directory = root
                    return super().translate_path("/" + path[len(prefix):])
            return "/nonexistent"

        def do_GET(self):
            if self.path == "/info":
                return self.send_json({"displayName": "fake", "hardwareKey": "fake"})
            if self.path == "/events":
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.send_header("Cache-Control", "no-cache")
                self.end_headers()
                try:
                    self.wfile.write(f"event: layouts\ndata: {layouts}\n\n".encode())
                    while True:  # keepalive comment, like the core should send
                        self.wfile.flush()
                        time.sleep(15)
                        self.wfile.write(b": ping\n\n")
                except (BrokenPipeError, ConnectionResetError):
                    return
            return super().do_GET()

        def do_POST(self):
            body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
            print("POST", self.path, body[:300].decode(errors="replace"), flush=True)
            self.send_response(204)
            self.end_headers()

        def send_json(self, obj):
            data = json.dumps(obj).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(data)

        def end_headers(self):
            self.send_header("Access-Control-Allow-Origin", "*")
            super().end_headers()

    host, port = args.listen.rsplit(":", 1)
    print(f"library {lib}\nopen http://{args.listen}/player/", flush=True)
    ThreadingHTTPServer((host, int(port)), H).serve_forever()


if __name__ == "__main__":
    main()
