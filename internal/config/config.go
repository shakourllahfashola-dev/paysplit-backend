package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds validated runtime configuration loaded from environment variables.
type Config struct {
	AppEnv    string
	Port      int
	LogLevel  string
	LogFormat string

	DatabaseURL string
	DBMaxConns  int32
	DBMinConns  int32
	AutoMigrate bool

	FrontendURL        string
	CORSAllowedOrigins []string

	JWTSecret       string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration
	RememberMeTTL   time.Duration

	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	SchedulingEnabled bool
	SeedAdminEnabled  bool
	SeedAdminEmail    string
	SeedAdminPassword string

	Paystack PaystackConfig
	Dojah    DojahConfig
	Brevo    BrevoConfig
	Resend   ResendConfig
}

// PaystackConfig configures the Paystack payment provider integration.
type PaystackConfig struct {
	BaseURL       string
	SecretKey     string
	WebhookSecret string
}

// DojahConfig configures the Dojah KYC provider integration.
type DojahConfig struct {
	BaseURL       string
	AppID         string
	SecretKey     string
	WebhookSecret string
}

// BrevoConfig configures the Brevo transactional email integration.
type BrevoConfig struct {
	BaseURL     string
	APIKey      string
	SenderEmail string
	SenderName  string
}

// ResendConfig configures the Resend fallback email integration.
type ResendConfig struct {
	APIKey    string
	FromEmail string
}

// Load reads configuration from environment variables with safe local defaults and validates it.
func Load() (Config, error) {
	appEnv := strings.ToLower(getEnv("APP_ENV", "local"))
	frontendURL := getEnv("FRONTEND_URL", "http://localhost:3000")

	originsRaw := getEnv("CORS_ALLOWED_ORIGINS", frontendURL)
	origins := parseCSV(originsRaw)

	cfg := Config{
		AppEnv:            appEnv,
		Port:              getEnvInt("PORT", 8080),
		LogLevel:          strings.ToLower(getEnv("LOG_LEVEL", "info")),
		LogFormat:         strings.ToLower(getEnv("LOG_FORMAT", defaultLogFormat(appEnv))),
		DatabaseURL:       getEnv("DATABASE_URL", "postgres://paysplit:paysplit@localhost:5435/paysplit?sslmode=disable"),
		DBMaxConns:        int32(getEnvInt("DB_MAX_CONNS", 10)),
		DBMinConns:        int32(getEnvInt("DB_MIN_CONNS", 2)),
		AutoMigrate:       getEnvBool("AUTO_MIGRATE", true),
		FrontendURL:       frontendURL,
		CORSAllowedOrigins: origins,
		JWTSecret:         getEnv("JWT_SECRET", "local-dev-insecure-jwt-secret-change-in-prod-2026"),
		AccessTokenTTL:    getEnvDuration("ACCESS_TOKEN_TTL", 15*time.Minute),
		RefreshTokenTTL:   getEnvDuration("REFRESH_TOKEN_TTL", 7*24*time.Hour),
		RememberMeTTL:     getEnvDuration("REMEMBER_ME_TTL", 30*24*time.Hour),
		ReadTimeout:       getEnvDuration("READ_TIMEOUT", 15*time.Second),
		WriteTimeout:      getEnvDuration("WRITE_TIMEOUT", 30*time.Second),
		IdleTimeout:       getEnvDuration("IDLE_TIMEOUT", 60*time.Second),
		SchedulingEnabled: getEnvBool("SCHEDULING_ENABLED", appEnv != "test"),
		SeedAdminEnabled:  getEnvBool("SEED_ADMIN_ENABLED", appEnv == "local"),
		SeedAdminEmail:    getEnv("SEED_ADMIN_EMAIL", "admin@paysplit.ng"),
		SeedAdminPassword: getEnv("SEED_ADMIN_PASSWORD", "AdminPaySplit123!"),
		Paystack: PaystackConfig{
			BaseURL:       getEnv("PAYSTACK_BASE_URL", "https://api.paystack.co"),
			SecretKey:     getEnv("PAYSTACK_SECRET_KEY", ""),
			WebhookSecret: getEnv("PAYSTACK_WEBHOOK_SECRET", ""),
		},
		Dojah: DojahConfig{
			BaseURL:       getEnv("DOJAH_BASE_URL", "https://sandbox.dojah.io"),
			AppID:         getEnv("DOJAH_APP_ID", ""),
			SecretKey:     getEnv("DOJAH_SECRET_KEY", ""),
			WebhookSecret: getEnv("DOJAH_WEBHOOK_SECRET", ""),
		},
		Brevo: BrevoConfig{
			BaseURL:     getEnv("BREVO_BASE_URL", "https://api.brevo.com"),
			APIKey:      getEnv("BREVO_API_KEY", ""),
			SenderEmail: getEnv("BREVO_SENDER_EMAIL", ""),
			SenderName:  getEnv("BREVO_SENDER_NAME", "PaySplit"),
		},
		Resend: ResendConfig{
			APIKey:    getEnv("RESEND_API_KEY", ""),
			FromEmail: getEnv("RESEND_FROM_EMAIL", ""),
		},
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks structural and security invariants on Config.
func (c Config) Validate() error {
	if c.Port <= 0 || c.Port > 65535 {
		return fmt.Errorf("invalid PORT: %d", c.Port)
	}
	if strings.TrimSpace(c.DatabaseURL) == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	if c.DBMaxConns < 1 || c.DBMinConns < 0 || c.DBMinConns > c.DBMaxConns {
		return fmt.Errorf("invalid DB pool bounds: min=%d max=%d", c.DBMinConns, c.DBMaxConns)
	}
	if len(c.JWTSecret) < 32 {
		return fmt.Errorf("JWT_SECRET must be at least 32 characters")
	}
	if c.AppEnv == "prod" && strings.Contains(c.JWTSecret, "placeholder") {
		return fmt.Errorf("JWT_SECRET must not use placeholder value in prod")
	}
	if c.AccessTokenTTL <= 0 || c.RefreshTokenTTL <= 0 || c.RememberMeTTL < c.RefreshTokenTTL {
		return fmt.Errorf("invalid token TTL configuration")
	}
	return nil
}

func defaultLogFormat(appEnv string) string {
	if appEnv == "prod" {
		return "json"
	}
	return "text"
}

func getEnv(key, fallback string) string {
	if val, ok := os.LookupEnv(key); ok {
		return strings.TrimSpace(val)
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	val, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(val) == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(val))
	if err != nil {
		return fallback
	}
	return parsed
}

func getEnvBool(key string, fallback bool) bool {
	val, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(val) == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(strings.TrimSpace(val))
	if err != nil {
		return fallback
	}
	return parsed
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	val, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(val) == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(strings.TrimSpace(val))
	if err != nil {
		return fallback
	}
	return parsed
}

func parseCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
