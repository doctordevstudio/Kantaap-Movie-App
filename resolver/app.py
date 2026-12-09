"""Reference link-resolver service for Kantaap (Python + yt-dlp). Deploy it as its own Render free web service.

POST /resolve   header  X-Secret: <RESOLVER_SECRET>   body {"url": "...", "mode": "play|download|info"}
GET  /healthz

Environment: RESOLVER_SECRET (required), ALLOWED_HOSTS (comma separated, e.g. domain.com), PORT
"""
import json, os, hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse

SECRET = os.environ.get("RESOLVER_SECRET", "")
ALLOWED = [h.strip().lower() for h in os.environ.get("ALLOWED_HOSTS", "").split(",") if h.strip()]


def host_allowed(url):
    h = (urlparse(url).hostname or "").lower()
    return not ALLOWED or any(h == d or h.endswith("." + d) for d in ALLOWED)


def build_response(info):
    """Pure function: yt-dlp info dict -> the JSON contract the Go backend expects."""
    quals, best_prog, best_any = {}, None, None
    for f in info.get("formats") or []:
        url, height = f.get("url"), f.get("height")
        if not url or not height or f.get("vcodec") in (None, "none"):
            continue
        proto = f.get("protocol") or ""
        hls = "m3u8" in proto
        has_audio = f.get("acodec") not in (None, "none")
        q = {"label": "%dp" % height, "height": height, "url": url, "ext": f.get("ext") or "", "kind": "hls" if hls else "mp4",
             "size": int(f.get("filesize") or f.get("filesize_approx") or 0)}
        key = height
        cur = quals.get(key)
        # prefer progressive files with audio over HLS and over video-only streams
        score = (2 if has_audio else 0) + (0 if hls else 1)
        if cur is None or score > cur[0]:
            quals[key] = (score, q)
        if not hls and has_audio and (best_prog is None or height > best_prog["height"]):
            best_prog = q
        if best_any is None or height > best_any["height"]:
            best_any = q
    qualities = [v[1] for _, v in sorted(quals.items(), reverse=True)]
    master = info.get("manifest_url") or next((f.get("manifest_url") for f in info.get("formats") or [] if f.get("manifest_url")), "") or ""
    play = master or (best_prog or best_any or {}).get("url", "")
    download = (best_prog or best_any or {}).get("url", "")
    return {"ok": bool(play or download), "error": "" if (play or download) else "no playable formats found",
            "title": info.get("title") or "", "description": (info.get("description") or "")[:2000], "thumbnail": info.get("thumbnail") or "",
            "duration": int(info.get("duration") or 0), "master": master, "play": play, "download": download, "qualities": qualities,
            "headers": info.get("http_headers") or {}}


def resolve(url):
    import yt_dlp  # imported lazily so the module can be tested without yt-dlp installed
    opts = {"quiet": True, "no_warnings": True, "skip_download": True, "noplaylist": True, "socket_timeout": 15}
    with yt_dlp.YoutubeDL(opts) as ydl:
        return build_response(ydl.extract_info(url, download=False))


class H(BaseHTTPRequestHandler):
    def _send(self, code, obj):
        b = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def log_message(self, *a):
        pass

    def do_GET(self):
        self._send(200, {"ok": True}) if self.path == "/healthz" else self._send(404, {"ok": False})

    def do_POST(self):
        if self.path != "/resolve" or not SECRET or not hmac.compare_digest(self.headers.get("X-Secret", ""), SECRET):
            return self._send(401, {"ok": False, "error": "unauthorized"})
        try:
            body = json.loads(self.rfile.read(min(int(self.headers.get("Content-Length") or 0), 8192)) or b"{}")
            url = str(body.get("url", ""))
            if not url.startswith(("http://", "https://")) or not host_allowed(url):
                return self._send(200, {"ok": False, "error": "link not allowed"})
            self._send(200, resolve(url))
        except Exception as e:  # never leak internals
            self._send(200, {"ok": False, "error": "could not resolve: " + str(e)[:120]})


if __name__ == "__main__":
    ThreadingHTTPServer(("0.0.0.0", int(os.environ.get("PORT", "8000"))), H).serve_forever()
