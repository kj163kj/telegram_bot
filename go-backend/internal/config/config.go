package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	JWTSecret            string
	MySQLHost            string
	MySQLPort            int
	MySQLUser            string
	MySQLPassword        string
	MySQLDatabase        string
	MySQLCharset         string
	MySQLMaxOpenConns    int
	MySQLMaxIdleConns    int
	MySQLConnMaxLifetime time.Duration
	MySQLConnMaxIdleTime time.Duration
	APIListenAddr        string
	BotListenAddr        string
	WebhookPath          string
	WebhookSecret        string
	AIAllowedHosts       string
	UploadDir            string
	FrontendOrigin       string
	TrustedProxyCIDRs    string
	InitialAdminUsername string
	InitialAdminPassword string
	CacheTTL             time.Duration
	HTTPTimeout          time.Duration
	TelegramAPIBaseURL   string
	// TelegramLocalAPIURL reaches the local Bot API server the bot runs when
	// the owner configures one: localhost in the bot, the bot service in the
	// API.
	TelegramLocalAPIURL string
	// LocalBotAPIBinary and LocalBotAPIDir are the server's program and its
	// data directory, in the bot container.
	LocalBotAPIBinary  string
	LocalBotAPIDir     string
	BotInternalURL     string
	InternalToken      string
	TurnstileVerifyURL string
	RecaptchaVerifyURL string
	HCaptchaVerifyURL  string
	EnablePprof        bool
}

func Load() Config {
	jwtSecret := String("JWT_SECRET", "change-me")
	internalToken := String("INTERNAL_API_TOKEN", "")
	if internalToken == "" {
		digest := sha256.Sum256([]byte("nmverify-internal:" + jwtSecret))
		internalToken = hex.EncodeToString(digest[:])
	}
	webhookSecret := String("TELEGRAM_WEBHOOK_SECRET", "")
	if webhookSecret == "" && jwtSecret != "change-me" && len(jwtSecret) >= 32 {
		digest := sha256.Sum256([]byte("nmverify-telegram-webhook:" + jwtSecret))
		webhookSecret = hex.EncodeToString(digest[:])
	}
	return Config{
		JWTSecret:            jwtSecret,
		MySQLHost:            String("MYSQL_HOST", "127.0.0.1"),
		MySQLPort:            Int("MYSQL_PORT", 3306),
		MySQLUser:            String("MYSQL_USER", "telegram_bot"),
		MySQLPassword:        String("MYSQL_PASSWORD", ""),
		MySQLDatabase:        String("MYSQL_DATABASE", "telegram_bot"),
		MySQLCharset:         String("MYSQL_CHARSET", "utf8mb4"),
		MySQLMaxOpenConns:    Int("GO_MYSQL_MAX_OPEN_CONNS", 30),
		MySQLMaxIdleConns:    Int("GO_MYSQL_MAX_IDLE_CONNS", 10),
		MySQLConnMaxLifetime: Duration("GO_MYSQL_CONN_MAX_LIFETIME", 30*time.Minute),
		MySQLConnMaxIdleTime: Duration("GO_MYSQL_CONN_MAX_IDLE_TIME", 5*time.Minute),
		APIListenAddr:        String("API_LISTEN_ADDR", ":8000"),
		BotListenAddr:        String("BOT_GATEWAY_LISTEN", ":8443"),
		WebhookPath:          String("WEBHOOK_PATH", "/webhook/telegram"),
		WebhookSecret:        webhookSecret,
		AIAllowedHosts:       String("AI_ALLOWED_HOSTS", ""),
		UploadDir:            String("UPLOAD_DIR", "/app/data/uploads"),
		FrontendOrigin:       strings.TrimRight(String("FRONTEND_ORIGIN", String("SITE_URL", "http://localhost:5173")), "/"),
		TrustedProxyCIDRs:    String("TRUSTED_PROXY_CIDRS", "127.0.0.0/8,::1/128"),
		InitialAdminUsername: String("INITIAL_ADMIN_USERNAME", "admin"),
		InitialAdminPassword: String("INITIAL_ADMIN_PASSWORD", ""),
		CacheTTL:             Duration("CONFIG_CACHE_TTL", 3*time.Second),
		HTTPTimeout:          Duration("OUTBOUND_HTTP_TIMEOUT", 20*time.Second),
		TelegramAPIBaseURL:   strings.TrimRight(String("TELEGRAM_API_BASE_URL", "https://api.telegram.org"), "/"),
		TelegramLocalAPIURL:  strings.TrimRight(String("TELEGRAM_LOCAL_API_URL", "http://127.0.0.1:8081"), "/"),
		LocalBotAPIBinary:    String("LOCAL_BOT_API_BINARY", "/usr/local/bin/telegram-bot-api"),
		LocalBotAPIDir:       String("LOCAL_BOT_API_DIR", "/app/data/telegram-bot-api"),
		BotInternalURL:       strings.TrimRight(String("BOT_INTERNAL_URL", "http://bot:8443"), "/"),
		InternalToken:        internalToken,
		TurnstileVerifyURL:   String("TURNSTILE_VERIFY_URL", "https://challenges.cloudflare.com/turnstile/v0/siteverify"),
		RecaptchaVerifyURL:   String("RECAPTCHA_VERIFY_URL", "https://www.google.com/recaptcha/api/siteverify"),
		HCaptchaVerifyURL:    String("HCAPTCHA_VERIFY_URL", "https://api.hcaptcha.com/siteverify"),
		EnablePprof:          Bool("ENABLE_PPROF", false),
	}
}

// ValidateJWTSecret rejects the built-in default and short secrets. Sessions
// are also checked server-side, but a guessable signing key should never run.
func (c Config) ValidateJWTSecret() error {
	if c.JWTSecret == "change-me" || len(c.JWTSecret) < 32 {
		return errors.New("JWT_SECRET must be set to a random value of at least 32 characters")
	}
	return nil
}

func String(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func Int(key string, fallback int) int {
	value, err := strconv.Atoi(String(key, strconv.Itoa(fallback)))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func Bool(key string, fallback bool) bool {
	value, err := strconv.ParseBool(String(key, strconv.FormatBool(fallback)))
	if err != nil {
		return fallback
	}
	return value
}

func Duration(key string, fallback time.Duration) time.Duration {
	value, err := time.ParseDuration(String(key, fallback.String()))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}
