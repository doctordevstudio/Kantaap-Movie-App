package main

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const maskStr = "••••••••"

type SField struct {
	G     string `json:"g"`
	K     string `json:"k"`
	Label string `json:"label"`
	Type  string `json:"type"` // text textarea url bool int color select list secret
	Def   string `json:"def"`
	Opts  string `json:"opts,omitempty"`
}

type GMeta struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Help  string `json:"help"`
	Page  string `json:"page"` // settings | activity | fragment | dialog
	Prev  string `json:"prev"` // preview kind: theme | screen | dialog | none
}

var (
	schema []SField
	groups []GMeta
)

type settingsStore struct {
	mu sync.RWMutex
	v  map[string]map[string]any
}

func init() {
	add := func(g, k, label, typ, def string, opts ...string) {
		o := ""
		if len(opts) > 0 {
			o = opts[0]
		}
		schema = append(schema, SField{g, k, label, typ, def, o})
	}
	grp := func(id, title, help, page, prev string) { groups = append(groups, GMeta{id, title, help, page, prev}) }

	grp("app", "App identity", "Names, links and basic behaviour used by the Android app.", "settings", "none")
	add("app", "name", "App name", "text", "Kantaap")
	add("app", "tagline", "Tagline", "text", "Movies, series and live TV")
	add("app", "madeBy", "Splash credit line", "text", "Made by Dr. Dev || Dr. Hamza")
	add("app", "versionName", "Current version name", "text", "1.0.0")
	add("app", "landingUrl", "Landing page URL", "url", "https://domain.com")
	add("app", "apkUrl", "APK / download link", "url", "https://domain.com")
	add("app", "deepLink", "Deep link used by 'Open app' buttons", "text", "kantaap://wallet")
	add("app", "telegramFallback", "Telegram link when server is unreachable", "url", "https://t.me/dekhohatke")
	add("app", "contactTelegram", "Telegram contact (7-tap fingerprint dialog)", "url", "https://t.me/dekhohatke")
	add("app", "aboutText", "About text (first-time screen)", "textarea", "Kantaap lets you stream and download movies, series and live TV in one place.")
	add("app", "ageText", "Age consent text", "text", "I confirm that I am 18 years or older")
	add("app", "pageSize", "Items per page (max content per call)", "int", "20")
	add("app", "sectionPreview", "Items shown in a horizontal row", "int", "12")
	add("app", "searchMinChars", "Search: minimum characters", "int", "2")
	add("app", "splashSeconds", "Splash duration (seconds)", "int", "2")
	add("app", "tourEnabled", "Show guided tour after first-time screen", "bool", "true")

	grp("features", "Feature switches", "Turn app features on or off instantly.", "settings", "none")
	for _, f := range [][2]string{{"search", "Search"}, {"wallet", "Wallet and credits"}, {"categories", "Category tab"}, {"downloads", "Downloads tab"}, {"gallery", "Gallery (device videos)"}, {"liveTv", "Live TV"}, {"filters", "Filter icon"}, {"pip", "Picture-in-picture"}, {"backgroundPlay", "Background playback"}, {"faq", "FAQs in profile"}, {"share", "Share app"}, {"hireMe", "Hire me"}, {"pasteLink", "Paste link in Downloads"}} {
		add("features", f[0], f[1], "bool", "true")
	}

	grp("ui", "Theme", "Global colours and shape. Screens and dialogs inherit these unless they set their own.", "settings", "theme")
	for _, f := range [][3]string{
		{"primary", "Primary", "#FFC21A"}, {"secondary", "Secondary", "#7C5CFF"}, {"background", "Background", "#0F0E14"},
		{"surface", "Cards", "#1A1922"}, {"surface2", "Raised surface", "#23212D"}, {"textPrimary", "Text", "#F4F2FA"},
		{"textSecondary", "Muted text", "#A19CB5"}, {"success", "Success", "#2ECC71"}, {"danger", "Danger", "#FF4D5E"},
		{"gradStart", "Background gradient start", "#1A1530"}, {"gradEnd", "Background gradient end", "#0F0E14"},
		{"toolbarStart", "Toolbar gradient start", "#0F0E14"}, {"toolbarEnd", "Toolbar gradient end", "#1A1530"},
		{"navBg", "Bottom navigation background", "#14131B"}, {"navActive", "Bottom navigation active", "#FFC21A"},
		{"navInactive", "Bottom navigation inactive", "#7C778F"}, {"tabIndicator", "Tab indicator", "#FFC21A"}, {"ratingColor", "Rating star", "#FFC21A"},
	} {
		add("ui", f[0], f[1], "color", f[2])
	}
	add("ui", "cardRadius", "Card corner radius (dp)", "int", "12")
	add("ui", "buttonRadius", "Button corner radius (dp)", "int", "12")
	add("ui", "themeMode", "Default theme mode", "select", "dark", "dark|light|system")

	grp("buttons", "Buttons", "Button names and colours used across the app.", "settings", "theme")
	for _, f := range [][3]string{{"play", "Play", "#FFC21A"}, {"download", "Download", "#23212D"}, {"recharge", "Recharge", "#FFC21A"}, {"earn", "Earn credits", "#7C5CFF"}} {
		lab := f[1]
		if f[0] == "earn" {
			lab = "Earn 10 credit (under 3 min)"
		}
		add("buttons", f[0]+"Label", f[1]+" label", "text", lab)
		add("buttons", f[0]+"Bg", f[1]+" background", "color", f[2])
		txt := "#F4F2FA"
		if f[2] == "#FFC21A" {
			txt = "#1A1500"
		}
		add("buttons", f[0]+"Text", f[1]+" text colour", "color", txt)
	}
	for _, f := range [][2]string{{"seeAllLabel", "See all"}, {"continueLabel", "Continue"}, {"retryLabel", "Retry"}, {"updateLabel", "Update now"}, {"confirmLabel", "Confirm"}, {"cancelLabel", "Cancel"}} {
		add("buttons", f[0], f[0], "text", f[1])
	}

	screens := []struct{ id, title, page string }{
		{"splash", "Splash", "activity"}, {"onboarding", "First-time screen", "activity"}, {"search", "Search", "activity"},
		{"details", "Video details", "activity"}, {"player", "Player", "activity"},
		{"home", "Home", "fragment"}, {"category", "Category", "fragment"}, {"downloads", "My Download", "fragment"},
		{"wallet", "Wallet", "fragment"}, {"profile", "Profile", "fragment"},
	}
	for _, s := range screens {
		id := "screen_" + s.id
		grp(id, s.title, "Per-screen overrides. Leave a colour empty to inherit the theme.", s.page, "screen")
		add(id, "title", "Title", "text", s.title)
		add(id, "bgStart", "Background gradient start", "color", "")
		add(id, "bgEnd", "Background gradient end", "color", "")
		add(id, "toolbarStart", "Toolbar gradient start", "color", "")
		add(id, "toolbarEnd", "Toolbar gradient end", "color", "")
	}
	add("screen_home", "carouselSeconds", "Carousel auto-slide (seconds)", "int", "5")
	add("screen_details", "showRelated", "Show related videos", "bool", "true")
	add("screen_downloads", "defaultTab", "Default tab", "select", "downloads", "downloads|gallery")

	dialogs := []struct{ id, title, msg, b1, b2 string }{
		{"purchase", "Buy credits", "Choose a plan. Credits are added after payment is verified.", "Pay now", "Cancel"},
		{"confirm", "Use credit?", "{cost} credit will be deducted from your balance ({balance}). Continue?", "Confirm", "Cancel"},
		{"update", "Update available", "A new version is available. Update now for the best experience.", "Update now", "Later"},
		{"forced", "Notice", "Please read this message.", "OK", ""},
		{"maintenance", "Under maintenance", "We'll be back shortly.", "Join Telegram", ""},
		{"offline", "You are offline", "Connect to the internet or watch your downloaded videos.", "Open downloads", "Retry"},
		{"secret", "Your device ID", "Share this ID with support if you need help with your account.", "Copy", "Contact me on Telegram"},
	}
	for _, d := range dialogs {
		id := "dialog_" + d.id
		grp(id, d.title+" dialog", "Text, buttons and colours of this dialog.", "dialog", "dialog")
		add(id, "title", "Title", "text", d.title)
		add(id, "message", "Message", "textarea", d.msg)
		add(id, "button1", "Primary button", "text", d.b1)
		add(id, "button1Bg", "Primary button colour", "color", "#FFC21A")
		add(id, "button1Text", "Primary button text colour", "color", "#1A1500")
		add(id, "button2", "Secondary button", "text", d.b2)
		add(id, "bgStart", "Dialog gradient start", "color", "#23212D")
		add(id, "bgEnd", "Dialog gradient end", "color", "#1A1922")
		add(id, "textColor", "Text colour", "color", "#F4F2FA")
		add(id, "radius", "Corner radius (dp)", "int", "20")
	}

	grp("credits", "Credits", "Costs, rewards and limits. All enforced on the server.", "settings", "none")
	for _, f := range [][3]string{
		{"playCost", "Credits per play", "1"}, {"downloadCost", "Credits per download", "1"}, {"earnReward", "Credits per completed shortener", "10"},
		{"earnMinSeconds", "Minimum seconds between redirect and return", "30"}, {"earnExpiryMin", "Shortener session expiry (minutes)", "10"},
		{"earnDailyLimit", "Max shortener sessions per device per day", "8"}, {"earnCooldownSec", "Cooldown between sessions (seconds)", "45"},
		{"replayMinutes", "Free replay window after paying (minutes)", "360"}, {"welcomeBonus", "Welcome bonus credits", "0"},
		{"orderExpiryMin", "UPI payment window (minutes)", "15"}, {"maxShotMB", "Max screenshot size (MB)", "5"}, {"maxOpenOrders", "Max open orders per device", "3"},
	} {
		add("credits", f[0], f[1], "int", f[2])
	}

	grp("shortener", "Shortener behaviour", "Providers are added on the Shortener page.", "settings", "none")
	add("shortener", "enabled", "Earn-by-shortener enabled", "bool", "true")
	add("shortener", "pickMode", "Provider selection", "select", "weighted", "weighted|round|first")
	add("shortener", "strictIp", "Require same IP in app and browser", "bool", "false")
	add("shortener", "apiTimeoutSec", "Shortener API timeout (seconds)", "int", "8")

	grp("earnpage", "Earn and result pages", "The website pages users see after tapping Earn (redirect page and credited page).", "settings", "none")
	add("earnpage", "title", "Redirect title", "text", "Opening your reward link")
	add("earnpage", "subtitle", "Redirect subtitle", "text", "Please wait while we take you to the verification page.")
	add("earnpage", "bgStart", "Background start", "color", "#1A1530")
	add("earnpage", "bgEnd", "Background end", "color", "#0F0E14")
	add("earnpage", "accent", "Accent colour", "color", "#FFC21A")
	add("earnpage", "animationSec", "Animation before redirect (seconds)", "int", "2")
	add("earnpage", "successTitle", "Success title", "text", "Credits added")
	add("earnpage", "successText", "Success text ({credits} is replaced)", "text", "{credits} credits were added to your wallet.")
	add("earnpage", "tooFastTitle", "Too-fast title", "text", "That was too fast")
	add("earnpage", "tooFastText", "Too-fast text", "text", "Complete the full verification to earn credits. Go back to the app and try again.")
	add("earnpage", "errorTitle", "Error title", "text", "Something went wrong")
	add("earnpage", "errorText", "Error text", "text", "This link is invalid or has expired. Return to the app and start again.")
	add("earnpage", "openAppLabel", "Open-app button", "text", "Open Kantaap")

	grp("rate", "Rate limiting", "Applied to every API endpoint. Too many hits bans the IP or device automatically.", "settings", "none")
	for _, f := range [][3]string{
		{"windowSec", "Window (seconds)", "60"}, {"maxPerIP", "Max requests per IP per window", "150"}, {"maxPerDevice", "Max requests per device per window", "120"},
		{"authPerIP", "Max register/earn/login requests per IP per window", "20"}, {"banAfterViolations", "Ban after N violations", "5"}, {"banMinutes", "Ban duration (minutes)", "30"},
	} {
		add("rate", f[0], f[1], "int", f[2])
	}

	grp("security", "App security", "Request protection and device checks.", "settings", "none")
	add("security", "attestMode", "Key attestation", "select", "log", "off|log|enforce")
	add("security", "allowedPkgs", "Allowed package names", "list", "com.drdev.kantaap")
	add("security", "allowedCerts", "Allowed signing certificate SHA-256 (hex, comma separated)", "list", "")
	add("security", "attestPins", "Attestation root public-key pins (SHA-256 of SPKI, hex)", "list", "")
	add("security", "minSecLevel", "Minimum key security level (0 software, 1 TEE, 2 StrongBox)", "select", "1", "0|1|2")
	add("security", "tsSkewSec", "Allowed clock skew (seconds)", "int", "90")
	add("security", "maxNewPerIP", "Max new devices per IP per day", "int", "6")
	add("security", "maxRebinds", "Max key re-bindings per device before flagging", "int", "8")
	add("security", "maxBrowsers", "Max browsers per device before permanent block", "int", "2")

	grp("resolver", "Link resolver (yt-dlp service)", "Your separate Python service. The backend only sends it links from allowed hosts.", "settings", "none")
	add("resolver", "url", "Resolver base URL", "url", "")
	add("resolver", "secret", "Resolver secret key", "secret", "")
	add("resolver", "timeoutSec", "Timeout (seconds)", "int", "20")
	add("resolver", "allowedHosts", "Allowed video link hosts (your domains)", "list", "domain.com")
	add("resolver", "allowAnyHost", "Allow links from any host (not recommended)", "bool", "false")
	add("resolver", "pasteEnabled", "Allow pasted links in Downloads", "bool", "true")

	grp("telegram", "Telegram bot", "Order notifications and approve/fail buttons.", "settings", "none")
	add("telegram", "botToken", "Bot token", "secret", "")
	add("telegram", "ownerChatId", "Owner chat id", "text", "")
	add("telegram", "upiChatId", "Default UPI provider chat id", "text", "")
	add("telegram", "webhookSecret", "Webhook secret (auto)", "secret", "")

	grp("turnstile", "Cloudflare Turnstile", "Browser verification on the admin login page.", "settings", "none")
	add("turnstile", "enabled", "Enabled", "bool", "false")
	add("turnstile", "siteKey", "Site key", "text", "")
	add("turnstile", "secretKey", "Secret key", "secret", "")

	grp("update", "Update dialog", "Show an update dialog to users on older versions.", "settings", "none")
	add("update", "enabled", "Enabled", "bool", "false")
	add("update", "versionCode", "Latest version code", "int", "1")
	add("update", "versionName", "Latest version name", "text", "1.0.0")
	add("update", "minVersionCode", "Minimum supported version code", "int", "1")
	add("update", "force", "Block the app until updated", "bool", "false")
	add("update", "url", "Update link (opens in browser)", "url", "")

	grp("maintenance", "Maintenance mode", "When enabled the app shows the maintenance dialog.", "settings", "none")
	add("maintenance", "enabled", "Enabled", "bool", "false")
	add("maintenance", "message", "Message", "textarea", "We'll be back shortly.")
	add("maintenance", "telegramUrl", "Button link", "url", "https://t.me/dekhohatke")

	grp("forced", "Non-dismissible dialog", "A message every user must see. Change the version number to show it again.", "settings", "none")
	add("forced", "enabled", "Enabled", "bool", "false")
	add("forced", "version", "Message version", "int", "1")
	add("forced", "title", "Title", "text", "Notice")
	add("forced", "message", "Message", "textarea", "")
	add("forced", "buttonLabel", "Button label (empty = no button)", "text", "")
	add("forced", "buttonUrl", "Button link (opens in browser)", "url", "")

	grp("share", "Share app", "What the Android share sheet sends.", "settings", "none")
	add("share", "text", "Share text", "textarea", "Watch movies and series on Kantaap!")
	add("share", "imageUrl", "Share image URL", "url", "")
	add("share", "link", "Share link (empty = landing page)", "url", "")

	grp("social", "Social links", "Opened in the default browser.", "settings", "none")
	for _, s := range []string{"instagram", "facebook", "youtube", "telegram", "x"} {
		add("social", s, strings.ToUpper(s[:1])+s[1:], "url", "")
	}

	grp("links", "Profile page links", "Empty means landing page + /slug. Edit page contents on the Pages screen.", "settings", "none")
	for _, s := range []string{"support", "privacy", "terms", "about", "hire", "dmca"} {
		add("links", s, strings.ToUpper(s[:1])+s[1:]+" link", "url", "")
	}

	grp("landing", "Landing page", "Texts the landing page reads from /public/landing.", "settings", "none")
	add("landing", "heroTitle", "Hero title", "text", "Every show. One slap away.")
	add("landing", "heroSubtitle", "Hero subtitle", "textarea", "Stream or download movies, series and live TV. No sign-up.")
	add("landing", "ctaLabel", "Download button label", "text", "Download for Android")
	add("landing", "screenshots", "Screenshot URLs", "list", "")
	add("landing", "accent", "Accent colour", "color", "#FFC21A")

	grp("pages", "Public pages access", "Used by your Cloudflare Worker that serves policy pages from this backend.", "settings", "none")
	add("pages", "key", "Pages key (Worker sends it as X-Pages-Key)", "secret", "")
	add("pages", "corsOrigin", "Landing page origin allowed to call /public APIs", "text", "https://domain.com")
}

func defVal(f SField) any {
	switch f.Type {
	case "bool":
		return f.Def == "true"
	case "int":
		n, _ := strconv.ParseInt(f.Def, 10, 64)
		return n
	case "list":
		return splitList(f.Def)
	}
	return f.Def
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func findField(g, k string) (SField, bool) {
	for _, f := range schema {
		if f.G == g && f.K == k {
			return f, true
		}
	}
	return SField{}, false
}

func coerceSetting(f SField, in any, prev any) (any, error) {
	bad := func() (any, error) { return nil, fmt.Errorf("%s: invalid value", f.Label) }
	switch f.Type {
	case "bool":
		switch t := in.(type) {
		case bool:
			return t, nil
		case string:
			return t == "true" || t == "1", nil
		}
		return bad()
	case "int":
		var n float64
		switch t := in.(type) {
		case float64:
			n = t
		case string:
			x, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
			if err != nil {
				return bad()
			}
			n = x
		default:
			return bad()
		}
		if n < 0 || n > 1e9 {
			return nil, fmt.Errorf("%s: out of range", f.Label)
		}
		return int64(n), nil
	case "color":
		s, ok := in.(string)
		s = strings.TrimSpace(s)
		if !ok || (s != "" && !reColor.MatchString(s)) {
			return nil, fmt.Errorf("%s: use a hex colour like #FFC21A", f.Label)
		}
		return s, nil
	case "url":
		s, ok := in.(string)
		s = strings.TrimSpace(s)
		if !ok || (s != "" && !isHTTPURL(s)) {
			return nil, fmt.Errorf("%s: must be an http(s) link", f.Label)
		}
		return clip(s, 1000), nil
	case "select":
		s, ok := in.(string)
		if !ok {
			return bad()
		}
		for _, o := range strings.Split(f.Opts, "|") {
			if o == s {
				return s, nil
			}
		}
		return nil, fmt.Errorf("%s: pick one of %s", f.Label, f.Opts)
	case "list":
		var out []string
		switch t := in.(type) {
		case string:
			out = splitList(t)
		case []any:
			for _, x := range t {
				if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, clip(strings.TrimSpace(s), 500))
				}
			}
		case []string:
			out = t
		default:
			return bad()
		}
		if len(out) > 200 {
			out = out[:200]
		}
		if out == nil {
			out = []string{}
		}
		return out, nil
	case "secret":
		s, _ := in.(string)
		if s == "" || s == maskStr {
			if p, ok := prev.(string); ok {
				return p, nil
			}
			return "", nil
		}
		return clip(strings.TrimSpace(s), 600), nil
	case "textarea":
		s, ok := in.(string)
		if !ok {
			return bad()
		}
		return clip(s, 20000), nil
	}
	s, ok := in.(string)
	if !ok {
		return bad()
	}
	return clip(strings.TrimSpace(s), 2000), nil
}

func (a *App) loadSettings(ctx context.Context) error {
	stored, _, err := dbGetE[map[string]map[string]any](ctx, a.raw, "settings")
	if err != nil {
		return err
	}
	v := map[string]map[string]any{}
	for _, f := range schema {
		if v[f.G] == nil {
			v[f.G] = map[string]any{}
		}
		if raw, ok := stored[f.G][f.K]; ok {
			if cv, err := coerceSetting(f, raw, nil); err == nil {
				v[f.G][f.K] = cv
				continue
			}
		}
		v[f.G][f.K] = defVal(f)
	}
	a.set.mu.Lock()
	a.set.v = v
	a.set.mu.Unlock()
	return nil
}

func (a *App) sGet(g, k string) any {
	a.set.mu.RLock()
	defer a.set.mu.RUnlock()
	return a.set.v[g][k]
}

func (a *App) sStr(g, k string) string { s, _ := a.sGet(g, k).(string); return s }
func (a *App) sBool(g, k string) bool  { b, _ := a.sGet(g, k).(bool); return b }
func (a *App) sInt(g, k string) int {
	switch t := a.sGet(g, k).(type) {
	case int64:
		return int(t)
	case float64:
		return int(t)
	case int:
		return t
	}
	return 0
}
func (a *App) sList(g, k string) []string {
	switch t := a.sGet(g, k).(type) {
	case []string:
		return t
	case []any:
		out := []string{}
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// sGroup returns a copy of a group; secrets are masked when forAdmin, removed otherwise.
func (a *App) sGroup(g string, forAdmin bool) Obj {
	a.set.mu.RLock()
	defer a.set.mu.RUnlock()
	out := Obj{}
	for _, f := range schema {
		if f.G != g {
			continue
		}
		v := a.set.v[g][f.K]
		if f.Type == "secret" {
			if !forAdmin {
				continue
			}
			if s, _ := v.(string); s != "" {
				v = maskStr
			}
		}
		out[f.K] = v
	}
	return out
}

func (a *App) saveSettings(ctx context.Context, g string, in map[string]any) error {
	a.set.mu.RLock()
	cur := a.set.v[g]
	a.set.mu.RUnlock()
	if cur == nil {
		return fmt.Errorf("unknown settings group")
	}
	next := map[string]any{}
	for k, v := range cur {
		next[k] = v
	}
	for _, f := range schema {
		if f.G != g {
			continue
		}
		raw, ok := in[f.K]
		if !ok {
			continue
		}
		cv, err := coerceSetting(f, raw, cur[f.K])
		if err != nil {
			return err
		}
		next[f.K] = cv
	}
	// keep a snapshot of the previous version (last 15) for undo
	if _, err := a.st.Push(ctx, "settingsHistory/"+g, Obj{"ts": nowMs(), "v": cur}); err == nil {
		if kvs, err := a.st.Query(ctx, "settingsHistory/"+g, QueryOpts{}); err == nil && len(kvs) > 15 {
			for _, kv := range kvs[:len(kvs)-15] {
				_ = a.st.Delete(ctx, "settingsHistory/"+g+"/"+kv.Key)
			}
		}
	}
	if err := a.st.Set(ctx, "settings/"+g, next); err != nil {
		return err
	}
	a.set.mu.Lock()
	a.set.v[g] = next
	a.set.mu.Unlock()
	return nil
}

func (a *App) resetSettings(ctx context.Context, g string) error {
	if err := a.st.Delete(ctx, "settings/"+g); err != nil {
		return err
	}
	a.set.mu.Lock()
	m := map[string]any{}
	for _, f := range schema {
		if f.G == g {
			m[f.K] = defVal(f)
		}
	}
	a.set.v[g] = m
	a.set.mu.Unlock()
	return nil
}

// setSecret stores a single secret-type value without the admin form (e.g. generated webhook secret).
func (a *App) setSecret(ctx context.Context, g, k, val string) error {
	return a.saveSettings(ctx, g, map[string]any{k: val})
}

// publicSettings is the part of the settings tree that is safe to send to the Android app.
func (a *App) publicSettings() Obj {
	out := Obj{}
	names := []string{"app", "features", "ui", "buttons", "share", "social"}
	for _, g := range groups {
		if strings.HasPrefix(g.ID, "screen_") || strings.HasPrefix(g.ID, "dialog_") {
			names = append(names, g.ID)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		out[n] = a.sGroup(n, false)
	}
	cr := a.sGroup("credits", false)
	out["credits"] = Obj{"playCost": cr["playCost"], "downloadCost": cr["downloadCost"], "earnReward": cr["earnReward"], "earnDailyLimit": cr["earnDailyLimit"]}
	return out
}

func (a *App) landing() string { return strings.TrimRight(a.sStr("app", "landingUrl"), "/") }

// pageLink builds the profile page links (support, privacy ...).
func (a *App) pageLinks() Obj {
	slugs := map[string]string{"support": "support", "privacy": "privacy_policy", "terms": "terms_and_conditions", "about": "about_me", "hire": "hire_me", "dmca": "dmca"}
	out := Obj{}
	for k, slug := range slugs {
		if u := a.sStr("links", k); u != "" {
			out[k] = u
		} else {
			out[k] = a.landing() + "/" + slug
		}
	}
	return out
}
