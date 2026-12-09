package main

import (
	"context"
	"embed"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

//go:embed web
var webFS embed.FS

var indexHTML []byte

func logf(format string, args ...any) { log.Printf(format, args...) }

type App struct {
	cfg        Config
	raw        Store
	st         Store
	cache      *lru
	buf        *Buf
	rl         *limiter
	nonces     *nonceCache
	set        settingsStore
	cat        *catalog
	hc         *http.Client
	locks      [256]sync.Mutex
	ready      atomic.Bool
	inflight   int64
	started    time.Time
	banMu      sync.RWMutex
	banned     map[string]banRec
	failMu     sync.Mutex
	fails      map[string]*failRec
	keyMu      sync.RWMutex
	srvKeys    []srvKey
	pend       sync.Map
	openOrders sync.Map
	resSem     chan struct{}
	imgSem     chan struct{}
	seen       daySeen
	rr         uint32
}

func newApp(cfg Config) *App {
	a := &App{cfg: cfg, started: time.Now(), cat: newCatalog(), nonces: &nonceCache{}, rl: newLimiter(),
		banned: map[string]banRec{}, fails: map[string]*failRec{}, resSem: make(chan struct{}, 6), imgSem: make(chan struct{}, 2),
		hc: &http.Client{Timeout: 25 * time.Second}}
	var inner Store
	if cfg.DBMode == "firebase" {
		if cfg.DBURL == "" || len(cfg.SAJSON) == 0 {
			log.Fatal("DB_MODE=firebase needs FIREBASE_DB_URL and FIREBASE_SERVICE_ACCOUNT (or FIREBASE_SERVICE_ACCOUNT_FILE)")
		}
		fb, err := newFBStore(cfg.DBURL, cfg.SAJSON)
		if err != nil {
			log.Fatalf("firebase setup failed: %v", err)
		}
		inner = fb
	} else {
		inner = newMemStore(cfg.LocalFile)
	}
	a.raw = inner
	a.cache = newLRU(int64(cfg.CacheMB) << 20)
	a.st = &cachedStore{in: inner, c: a.cache}
	a.buf = newBuf(a.st)
	a.rl.onBan = a.onRateBan
	return a
}

// boot loads everything from the database. Retries a few times so a slow Firebase does not crash the service.
func (a *App) boot() error {
	var err error
	for i := 0; i < 6; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = a.bootOnce(ctx)
		cancel()
		if err == nil {
			return nil
		}
		logf("boot attempt %d failed: %v", i+1, err)
		time.Sleep(time.Duration(i+1) * 2 * time.Second)
	}
	return err
}

func (a *App) bootOnce(ctx context.Context) error {
	if err := a.loadSettings(ctx); err != nil {
		return err
	}
	if err := a.reloadServerKeys(ctx); err != nil {
		if err2 := a.rotateServerKey(ctx); err2 != nil {
			return err2
		}
	}
	if err := a.loadCatalog(ctx); err != nil {
		return err
	}
	if bans, ok := dbGet[map[string]banRec](ctx, a.raw, "bans/admin"); ok {
		a.banMu.Lock()
		for k, b := range bans {
			a.banned[k] = b
		}
		a.banMu.Unlock()
	}
	if rls, ok := dbGet[map[string]Obj](ctx, a.raw, "bans/rl"); ok {
		for _, o := range rls {
			if until := int64(num(o, "until")); until > nowMs() {
				a.rl.banUntil(str(o, "key"), until)
			}
		}
	}
	if a.sStr("telegram", "webhookSecret") == "" {
		_ = a.setSecret(ctx, "telegram", "webhookSecret", randHex(16))
	}
	if a.sStr("pages", "key") == "" {
		_ = a.setSecret(ctx, "pages", "key", randHex(16))
	}
	a.bootstrapOwner(ctx)
	a.rebuildPending(ctx)
	a.rebuildOpenOrders(ctx)
	logf("ready: %d videos in catalog, db=%s", a.cat.size(), a.cfg.DBMode)
	return nil
}

func pathKind(p string) string {
	if p == "/" || strings.HasPrefix(p, "/admin/") || strings.HasPrefix(p, "/static/") {
		return "admin"
	}
	return "api"
}

func (a *App) hostOK(host, kind string) bool {
	if i := strings.LastIndexByte(host, ':'); i > 0 && !strings.Contains(host[i:], "]") {
		host = host[:i]
	}
	host = strings.ToLower(host)
	want := a.cfg.APIHost
	if kind == "admin" {
		want = a.cfg.AdminHost
	}
	if want == "" {
		return !a.cfg.Prod
	}
	return host == want
}

func (a *App) mw(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if e := recover(); e != nil {
				logf("panic on %s %s: %v\n%s", r.Method, r.URL.Path, e, debug.Stack())
				jsonErr(w, 500, "internal error")
			}
		}()
		if r.URL.Path == "/healthz" {
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte("ok"))
			return
		}
		if a.cfg.OriginSecret != "" && !ctEq(r.Header.Get("X-Origin-Secret"), a.cfg.OriginSecret) {
			http.NotFound(w, r)
			return
		}
		kind := pathKind(r.URL.Path)
		if !a.hostOK(r.Host, kind) {
			http.NotFound(w, r)
			return
		}
		if !a.ready.Load() {
			w.Header().Set("Retry-After", "5")
			jsonErr(w, 503, "starting")
			return
		}
		if n := atomic.AddInt64(&a.inflight, 1); n > 400 {
			atomic.AddInt64(&a.inflight, -1)
			w.Header().Set("Retry-After", "2")
			jsonErr(w, 503, "busy")
			return
		}
		defer atomic.AddInt64(&a.inflight, -1)
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if a.secure(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if kind == "admin" {
			h.Set("X-Frame-Options", "DENY")
			h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' https://challenges.cloudflare.com; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; connect-src 'self'; frame-src https://challenges.cloudflare.com; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *App) handler() http.Handler {
	mux := http.NewServeMux()
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	indexHTML, _ = fs.ReadFile(sub, "index.html")
	static := http.StripPrefix("/static/", http.FileServer(http.FS(sub)))
	pub := http.StripPrefix("/s/", http.FileServer(http.FS(mustSub(sub, "pub"))))

	// ---- admin host ----
	mux.HandleFunc("GET /{$}", a.hIndex)
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if a.isAdminBanned(r, "") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /admin/api/session", a.hSession)
	mux.HandleFunc("POST /admin/api/login", a.hLogin)
	mux.HandleFunc("POST /admin/api/2fa/setup", a.hTwoFASetup)
	mux.HandleFunc("POST /admin/api/login/verify", a.hLoginVerify)
	mux.HandleFunc("POST /admin/api/logout", a.adm(false, a.hLogout))
	mux.HandleFunc("POST /admin/api/password", a.adm(false, a.hChangePw))
	anyRole, own := false, true
	// any role (owner or admin): video management only
	mux.HandleFunc("GET /admin/api/structure", a.adm(anyRole, a.hStructure))
	mux.HandleFunc("GET /admin/api/videos", a.adm(anyRole, a.hVideoList))
	mux.HandleFunc("GET /admin/api/videos/{id}", a.adm(anyRole, a.hVideoGet))
	mux.HandleFunc("POST /admin/api/videos", a.adm(anyRole, a.hVideoSave))
	mux.HandleFunc("PUT /admin/api/videos/{id}", a.adm(anyRole, a.hVideoSave))
	mux.HandleFunc("DELETE /admin/api/videos/{id}", a.adm(own, a.hVideoDelete))
	// owner only
	o := func(p string, h func(http.ResponseWriter, *http.Request, *Sess)) { mux.HandleFunc(p, a.adm(own, h)) }
	o("GET /admin/api/schema", a.hSchema)
	o("GET /admin/api/dashboard", a.hDashboard)
	o("GET /admin/api/stats/users", a.hStatUsers)
	o("GET /admin/api/users/search", a.hUserSearch)
	o("GET /admin/api/users/{id}", a.hUserGet)
	o("GET /admin/api/users/{id}/events", a.hUserEvents)
	o("POST /admin/api/users/{id}/credit", a.hUserCredit)
	o("POST /admin/api/users/{id}/ban", a.hUserBan)
	o("GET /admin/api/credits", a.hCredits)
	o("GET /admin/api/shortener", a.hShortener)
	o("GET /admin/api/shortener/sessions", a.hShortenerSessions)
	o("GET /admin/api/upi/stats", a.hUPIStats)
	o("GET /admin/api/carousel/stats", a.hCarouselStats)
	o("GET /admin/api/logs/{kind}", a.hLogs)
	o("GET /admin/api/r/{res}", a.hResList)
	o("POST /admin/api/r/{res}", a.hResCreate)
	o("PUT /admin/api/r/{res}/{id}", a.hResUpdate)
	o("DELETE /admin/api/r/{res}/{id}", a.hResDelete)
	o("GET /admin/api/settings", a.hSettingsGet)
	o("PUT /admin/api/settings/{group}", a.hSettingsPut)
	o("POST /admin/api/settings/{group}/reset", a.hSettingsReset)
	o("GET /admin/api/settings/{group}/history", a.hSettingsHistory)
	o("POST /admin/api/settings/{group}/restore", a.hSettingsRestore)
	o("GET /admin/api/orders", a.hOrders)
	o("GET /admin/api/orders/{id}/shot", a.hOrderShot)
	o("POST /admin/api/orders/{id}/approve", a.hOrderApprove)
	o("POST /admin/api/orders/{id}/fail", a.hOrderFail)
	o("GET /admin/api/admins", a.hAdminsList)
	o("POST /admin/api/admins", a.hAdminCreate)
	o("PUT /admin/api/admins/{id}", a.hAdminUpdate)
	o("GET /admin/api/admins/{id}", a.hAdminDetail)
	o("GET /admin/api/apikeys", a.hAPIKeys)
	o("POST /admin/api/apikeys", a.hAPIKeyCreate)
	o("DELETE /admin/api/apikeys/{id}", a.hAPIKeyDelete)
	o("GET /admin/api/bans", a.hBans)
	o("POST /admin/api/bans/remove", a.hBanRemove)
	o("GET /admin/api/security/serverkey", a.hServerKey)
	o("POST /admin/api/security/serverkey/rotate", a.hServerKeyRotate)
	o("GET /admin/api/system", a.hSystem)
	o("POST /admin/api/telegram/webhook", a.hTGWebhook)
	o("POST /admin/api/telegram/test", a.hTGTest)

	// ---- API host ----
	mux.HandleFunc("GET /s/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=300")
		pub.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /v1/challenge", a.hChallenge)
	mux.HandleFunc("POST /v1/register", a.appH("register", false, 64<<10, a.appRegister))
	app := func(route string, fn appFn) {
		mux.HandleFunc("POST /v1/"+route, a.appH(route, true, 64<<10, fn))
	}
	app("config", a.appConfig)
	app("home", a.appHome)
	app("category", a.appCategory)
	app("tab", a.appTab)
	app("list", a.appList)
	app("section", a.appSection)
	app("search", a.appSearch)
	app("video", a.appVideo)
	app("play", a.appPlayDownload("play"))
	app("download", a.appPlayDownload("download"))
	app("resolve", a.appResolve)
	app("wallet", a.appWallet)
	app("earn/start", a.earnStart)
	app("purchase/create", a.appPurchaseCreate)
	app("purchase/status", a.appPurchaseStatus)
	app("purchase/list", a.appPurchaseList)
	app("carousel/click", a.appCarouselClick)
	app("ping", a.appPing)
	mux.HandleFunc("POST /v1/purchase/upload", a.appH("purchase/upload", true, 9<<20, a.appPurchaseUpload))

	mux.HandleFunc("GET /earn/{sid}", a.hEarnPage)
	mux.HandleFunc("POST /earn/{sid}/bind", a.hEarnBind)
	mux.HandleFunc("GET /callback", a.hCallbackPage)
	mux.HandleFunc("POST /callback/verify", a.hCallbackVerify)
	mux.HandleFunc("GET /public/page/{slug}", a.hPage)
	mux.HandleFunc("OPTIONS /public/page/{slug}", a.hPage)
	mux.HandleFunc("GET /public/landing", a.hLanding)
	mux.HandleFunc("OPTIONS /public/landing", a.hLanding)
	mux.HandleFunc("POST /public/visit", a.hVisit)
	mux.HandleFunc("OPTIONS /public/visit", a.hVisit)
	mux.HandleFunc("POST /tg/{secret}", a.hTelegram)
	mux.HandleFunc("GET /api/v1/structure", a.keyAuth(a.hIngestStructure))
	mux.HandleFunc("GET /api/v1/videos", a.keyAuth(a.hIngestList))
	mux.HandleFunc("GET /api/v1/videos/{id}", a.keyAuth(a.hIngestGet))
	mux.HandleFunc("POST /api/v1/videos", a.keyAuth(a.hIngestSave))
	mux.HandleFunc("PUT /api/v1/videos/{id}", a.keyAuth(a.hIngestSave))
	mux.HandleFunc("DELETE /api/v1/videos/{id}", a.keyAuth(a.hIngestDelete))
	return a.mw(mux)
}

func mustSub(f fs.FS, dir string) fs.FS {
	s, err := fs.Sub(f, dir)
	if err != nil {
		log.Fatal(err)
	}
	return s
}

func (a *App) background() {
	go a.buf.run()
	go func() {
		t := time.NewTicker(30 * time.Second)
		for range t.C {
			a.sweepSessions()
			a.sweepOrders()
		}
	}()
}

func main() {
	cfg := loadConfig()
	tzOffset = cfg.TZMin * 60
	a := newApp(cfg)
	srv := &http.Server{
		Addr: ":" + cfg.Port, Handler: a.handler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second,
		IdleTimeout: 90 * time.Second, MaxHeaderBytes: 1 << 16,
	}
	go func() {
		if err := a.boot(); err != nil {
			log.Fatalf("startup failed: %v", err)
		}
		a.background()
		a.ready.Store(true)
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		logf("shutting down...")
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		a.buf.Flush(ctx)
		if m, ok := a.raw.(*memStore); ok {
			m.flush()
		}
		os.Exit(0)
	}()
	logf("listening on :%s (db=%s, prod=%v)", cfg.Port, cfg.DBMode, cfg.Prod)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
