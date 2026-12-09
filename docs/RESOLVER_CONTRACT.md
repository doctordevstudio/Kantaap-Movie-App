# Resolver service contract (your separate yt-dlp service)

The backend never runs yt-dlp. It calls your Python service over HTTPS.

    POST {Settings > Link resolver > URL}/resolve
    Headers: X-Secret: <Settings > Link resolver > Secret>, Content-Type: application/json
    Body:    {"url": "https://domain.com/watch/abc", "mode": "play" | "download" | "info"}

Reply (HTTP 200, JSON):

    {
      "ok": true,
      "error": "",                       // text when ok=false
      "title": "Movie", "description": "...", "thumbnail": "https://...", "duration": 5400,
      "master": "https://.../master.m3u8",   // optional HLS master playlist
      "play": "https://...",                 // best URL to stream (master if present)
      "download": "https://...",             // best progressive file to download
      "qualities": [ {"label":"1080p","height":1080,"url":"https://...","ext":"mp4","size":123456,"kind":"mp4|hls"} ],
      "headers": {"User-Agent":"..."},       // optional headers the player must send
      "expires": 1760000000                  // optional unix seconds
    }

Rules the backend follows: timeout (default 20 s), at most 6 parallel calls, one retry on network/5xx errors, only
`http(s)` URLs in the reply are accepted, and the credit is charged only after a successful reply.
`resolver/app.py` is a ready reference implementation. Its response mapping is covered by a small offline check; the
yt-dlp call itself needs `pip install yt-dlp` and network access, so test it on your machine first.
