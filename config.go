package main

import (
	"encoding/base64"
	"log"
	"os"
	"strconv"
	"strings"
)

// Config holds everything read from environment variables (see .env.example).
type Config struct {
	Port         string
	Prod         bool
	DBMode       string // firebase | local
	DBURL        string
	SAJSON       []byte
	LocalFile    string
	Secret       []byte
	OwnerUser    string
	OwnerPass    string
	AdminHost    string
	APIHost      string
	OriginSecret string
	TrustProxy   bool
	CacheMB      int
	TZMin        int
	TelegramBase string
	TurnstileURL string
}

func env(k, d string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return d
}

func envInt(k string, d int) int {
	if v := env(k, ""); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return d
}

func envBool(k string, d bool) bool {
	v := strings.ToLower(env(k, ""))
	if v == "" {
		return d
	}
	return v == "1" || v == "true" || v == "yes"
}

func loadConfig() Config {
	c := Config{
		Port:         env("PORT", "10000"),
		Prod:         strings.EqualFold(env("APP_ENV", "development"), "production"),
		DBURL:        strings.TrimRight(env("FIREBASE_DB_URL", ""), "/"),
		LocalFile:    env("LOCAL_DB_FILE", "data/local.json"),
		OwnerUser:    env("OWNER_USERNAME", ""),
		OwnerPass:    env("OWNER_PASSWORD", ""),
		AdminHost:    strings.ToLower(env("ADMIN_HOST", "")),
		APIHost:      strings.ToLower(env("API_HOST", "")),
		OriginSecret: env("ORIGIN_SECRET", ""),
		TrustProxy:   envBool("TRUST_PROXY_HEADERS", true),
		CacheMB:      envInt("CACHE_MAX_MB", 48),
		TZMin:        envInt("TZ_OFFSET_MIN", 330),
		TelegramBase: strings.TrimRight(env("TELEGRAM_API_BASE", "https://api.telegram.org"), "/"),
		TurnstileURL: env("TURNSTILE_VERIFY_URL", "https://challenges.cloudflare.com/turnstile/v0/siteverify"),
	}
	c.DBMode = strings.ToLower(env("DB_MODE", ""))
	if c.DBMode == "" {
		if c.DBURL != "" {
			c.DBMode = "firebase"
		} else {
			c.DBMode = "local"
		}
	}
	sa := env("FIREBASE_SERVICE_ACCOUNT", "")
	switch {
	case sa == "":
		if f := env("FIREBASE_SERVICE_ACCOUNT_FILE", ""); f != "" {
			if b, err := os.ReadFile(f); err == nil {
				c.SAJSON = b
			} else {
				log.Printf("cannot read service account file: %v", err)
			}
		}
	case strings.HasPrefix(sa, "{"):
		c.SAJSON = []byte(sa)
	default:
		if b, err := base64.StdEncoding.DecodeString(sa); err == nil {
			c.SAJSON = b
		}
	}
	sec := env("SESSION_SECRET", "")
	if len(sec) < 32 {
		if c.Prod {
			log.Fatal("SESSION_SECRET must be at least 32 characters")
		}
		log.Println("WARNING: SESSION_SECRET missing or short; using a random one (sessions reset on restart)")
		sec = randHex(32)
	}
	c.Secret = []byte(sec)
	if c.Prod && c.DBMode == "local" {
		log.Println("WARNING: DB_MODE=local in production. Data is lost on every Render restart. Configure Firebase.")
	}
	return c
}
