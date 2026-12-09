# Deploying Kantaap backend + admin panel (Render free + Cloudflare + Firebase)

One Go service answers both `admin.domain.com` and `api.domain.com` (Render free allows 2 custom domains).
Replace `domain.com` with your domain everywhere.

## 0. Check the code first (5 minutes, on your computer)

This build was written without a Go compiler available, so run the checks once before deploying:

    go version          # needs 1.22 or newer
    sh scripts/check.sh # go vet + go build + go test -race

If any line fails, send me the exact error text and I will fix it. Nothing else in this guide needs to wait for that.
You can also try everything locally with no Firebase: `DB_MODE=local OWNER_USERNAME=owner OWNER_PASSWORD=ChangeMe12345 go run .`
and open http://localhost:10000 (local mode keeps data in `data/local.json`).

## 1. Firebase Realtime Database

1. console.firebase.google.com > Add project > Build > Realtime Database > Create database (pick a region near India, e.g. Singapore).
2. Rules tab: paste `firebase-rules.json` (everything closed). The backend uses a service account, which bypasses rules, so nobody else can read your data.
3. Project settings > Service accounts > Generate new private key. You get a JSON file.
4. Copy the database URL (`https://xxxx-default-rtdb.<region>.firebasedatabase.app`).

## 2. GitHub and Render

1. Create a **private** GitHub repo and push this folder (the `.gitignore` already excludes secrets).
2. render.com > New > Web Service > connect the repo. Runtime **Go**, plan **Free**,
   Build command `go build -ldflags="-s -w" -o server .`, Start command `./server`, Health check path `/healthz`.
   (Or use the included `render.yaml` as a Blueprint.)
3. Environment (see `.env.example`): `APP_ENV=production`, `GO_VERSION=1.22.5`, `ADMIN_HOST`, `API_HOST`, `SESSION_SECRET` (64 random characters),
   `OWNER_USERNAME`, `OWNER_PASSWORD`, `DB_MODE=firebase`, `FIREBASE_DB_URL`, `ORIGIN_SECRET`, `CACHE_MAX_MB=48`.
4. Environment > **Secret Files**: add `firebase.json` with the service-account JSON, and set `FIREBASE_SERVICE_ACCOUNT_FILE=/etc/secrets/firebase.json`.
5. Deploy. Logs should end with `ready: 0 videos in catalog`.
6. Settings > Custom Domains: add `api.domain.com` and `admin.domain.com`. Render shows a CNAME target for each.
7. After the first successful login, delete `OWNER_PASSWORD` from the environment.

Free-plan facts you should know: the service sleeps after 15 minutes without traffic (UptimeRobot, below, prevents that),
it has 512 MB RAM (the cache is capped at 48 MB, least recently used entries are dropped first), and it must stay a **single instance**
(the in-memory catalog and rate limiter are per instance).

## 3. Cloudflare

DNS: add `api` and `admin` as **CNAME** to the Render targets, **Proxied (orange cloud)**. Never publish the onrender.com address.

SSL/TLS: mode **Full (strict)**, Always Use HTTPS **on**, Minimum TLS **1.2**.

**Hide the origin.** Rules > Transform Rules > Modify Request Header > Create:
- When: `(http.host eq "api.domain.com") or (http.host eq "admin.domain.com")`
- Set static header `X-Origin-Secret` = the same value as the `ORIGIN_SECRET` environment variable.
Now the backend answers 404 to anything that did not come through your Cloudflare zone (even if someone finds the Render URL).

**Bot protection and browser verification** (Security > Settings): Bot Fight Mode **on**, Browser Integrity Check **on**, Security Level **Medium**.
In the admin panel, Settings > Cloudflare Turnstile: create a Turnstile widget in Cloudflare, paste the site key and secret, enable it. The login page then runs a browser verification before it accepts a password.

**The 5 custom (WAF) rules** (Security > WAF > Custom rules):

1. *Admin: browser verification* - Action **Managed Challenge**
   `(http.host eq "admin.domain.com")`
2. *API: only known paths* - Action **Block**
   `(http.host eq "api.domain.com" and not starts_with(http.request.uri.path, "/v1/") and not starts_with(http.request.uri.path, "/earn/") and not starts_with(http.request.uri.path, "/callback") and not starts_with(http.request.uri.path, "/public/") and not starts_with(http.request.uri.path, "/api/v1/") and not starts_with(http.request.uri.path, "/tg/") and not starts_with(http.request.uri.path, "/s/") and http.request.uri.path ne "/healthz")`
3. *App endpoint: app user agent only* - Action **Block**
   `(starts_with(http.request.uri.path, "/v1/") and not starts_with(http.user_agent, "Kantaap/"))`
   (the Android app must send `User-Agent: Kantaap/<version>`; this only stops lazy scripts, real protection is the encryption + signature)
4. *Telegram webhook only from Telegram* - Action **Block**
   `(starts_with(http.request.uri.path, "/tg/") and not ip.src in {149.154.160.0/20 91.108.4.0/22 91.108.8.0/22 91.108.12.0/22 91.108.16.0/22 91.108.56.0/22 185.76.151.0/24})`
5. *Admin panel: allowed country only (optional)* - Action **Block**
   `(http.host eq "admin.domain.com" and ip.geoip.country ne "IN")`  (change the country, or use Managed Challenge instead of Block if you travel)

**The 1 rate-limiting rule** (Security > WAF > Rate limiting rules; free plan allows one rule, 10-second window):
- When: `(http.host eq "api.domain.com") or (http.host eq "admin.domain.com")`
- Characteristics: **IP**; Requests: **100** per **10 seconds**; Action **Block** for **10 seconds**.
The backend has its own per-IP, per-device and per-endpoint limits with automatic bans (Settings > Rate limiting), so both layers work together.

Cache: add a Cache Rule for both hostnames: **Bypass cache**.

## 4. Policy pages and your landing page

Create a Cloudflare Worker from `docs/cloudflare-worker.js`, add variables `API_BASE=https://api.domain.com` and secret `PAGES_KEY`
(copy it from Admin > Settings > Public pages access). Route `domain.com/privacy_policy*`, `/terms_and_conditions*`, `/about_me*`, `/hire_me*`, `/support*`, `/dmca*` to the Worker.
Edit the pages in Admin > Pages & FAQs. Your Render IP is never exposed because the Worker talks to `api.domain.com` through Cloudflare.

## 5. UptimeRobot

New HTTP(s) monitor, URL `https://api.domain.com/healthz`, interval 5 minutes. It returns `ok` immediately and does not touch Firebase.

## 6. First login

1. Open `https://admin.domain.com`, sign in with the owner username/password.
2. Scan the QR code with an authenticator app, enter the 6-digit code. From now on every login asks for a code; sessions end after 60 minutes.
3. Work through the **Setup checklist** on the Dashboard and Settings:
   - Link resolver: URL + secret of your yt-dlp service, and **Allowed hosts** = your video domain(s). Deploy `resolver/` to a second Render free service (`RESOLVER_SECRET`, `ALLOWED_HOSTS`).
   - Shortener: add your provider(s) on the Shortener page. Use a template such as `https://yourshortener.com/st?api=YOUR_KEY&url={url_enc}`. The shortener must redirect to the `{url}` you give it, which is your `/callback` link.
   - Telegram: bot token, owner chat id, UPI provider chat id, then **Register webhook**.
   - UPI accounts and credit plans (Purchase page).
   - App security: package name, signing-certificate SHA-256, attestation root pin, then switch attestation to **enforce** (see below).
   - Security page: copy the **app encryption key** into the Android app.
4. Add categories, tabs, sections and videos (or use the Api page and `docs/PYTHON_INGEST_EXAMPLE.py`).

## 7. Anti-mod protection: what is real and what is not

Server-side (enforced here): all credit changes are atomic transactions on the server; play/download resolve the link first and charge after; source links never reach the app;
every app request is encrypted (ECDH + AES-GCM), signed by a hardware-backed device key, timestamped and single-use; per-IP/device rate limits with automatic bans;
device<->browser binding with permanent block above 2 browsers; shortener sessions are single-use, expire in 10 minutes and need a minimum return time.

Attestation: with mode **enforce**, registration requires an Android Keystore attestation chain proving the key lives in secure hardware, was created by your package, and your app is signed with your certificate.
Fill in: package name, certificate SHA-256 (`apksigner verify --print-certs app.apk`), and the SHA-256 of Google's attestation root public key (take it from Android's key-attestation documentation and verify it yourself).
No client-side protection is unbreakable. The design goal is that a modified or re-signed APK cannot register, cannot forge requests and cannot mint credits, because the server never trusts the client.
This is NOT the Play Integrity API (you asked not to use it). Rooted devices with a patched attestation can still defeat any non-Play-Integrity check; the rate limits and ban tools limit the damage.

## 8. Backups

Firebase Console > Realtime Database > Data > menu > Export JSON. Do this weekly.
