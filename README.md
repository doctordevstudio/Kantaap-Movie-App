# Kantaap backend and admin panel

Go (standard library only) backend + vanilla-JS admin panel. One binary serves:

- `admin.domain.com`: admin panel (`/admin/api/*`, static UI embedded in the binary)
- `api.domain.com`: Android app API (`/v1/*`), shortener pages (`/earn/*`, `/callback`), public pages (`/public/*`), Telegram webhook (`/tg/*`), private video API (`/api/v1/*`), health check (`/healthz`)

Start with `docs/DEPLOY.md`. Other docs: `docs/RESOLVER_CONTRACT.md`, `docs/PYTHON_INGEST_EXAMPLE.py`, `docs/cloudflare-worker.js`, `resolver/` (yt-dlp service).

Local try-out (no Firebase needed): `DB_MODE=local OWNER_USERNAME=owner OWNER_PASSWORD=ChangeMe12345 go run .` then open http://localhost:10000
(add `ADMIN_HOST`/`API_HOST` only in production; locally both live on localhost).

Files: `app.go` server/middleware/routes, `adminauth.go` login/2FA/sessions/bans, `admin_*.go` admin endpoints, `appcrypto.go` + `attest.go` app request protection,
`appapi.go` app endpoints, `earn.go` shortener flow, `purchase.go` + `telegram.go` UPI payments, `videos.go` catalog, `store.go` + `firebase.go` + `cache.go` database layer,
`settings.go` every configurable value, `web/` admin UI.
