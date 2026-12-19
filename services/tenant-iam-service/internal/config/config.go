package config

import (
	"os"
	"strings"
	"time"
)

// Config holds runtime settings for tenant-iam-service.
type Config struct {
	HTTPAddr           string
	GRPCAddr           string
	LogLevel           string
	DBURL              string // Non-superuser app_user DSN (RLS enforced)
	WorkerDBURL        string // System DSN for outbox_events cross-tenant relay
	NATSURL            string
	RedisAddr          string
	RedisPassword      string
	TakmirAuthAPIURL       string
	TakmirDigitalPublicURL string
	TakmirUserDBURL        string // Read-only DSN to db_takmir (mosques, districts, sub_districts)
	SessionCookieName  string
	SessionCacheTTL    time.Duration
	OutboxPollInterval time.Duration
	DemoModeEnabled        bool
	DemoSessionSecret      string
	DemoSessionTTL         time.Duration
	CNAMETargetDomain      string
	BaseDomain             string
}

// Load reads configuration from environment variables with local dev defaults.
func Load() Config {
	return Config{
		HTTPAddr:           envOrDefault("TENANT_IAM_HTTP_ADDR", ":2001"),
		GRPCAddr:           envOrDefault("TENANT_IAM_GRPC_ADDR", ":2006"),
		LogLevel:           envOrDefault("LOG_LEVEL", "info"),
		DBURL:              envOrDefault("TENANT_IAM_DB_URL", "postgresql://app_user:app_password@127.0.0.1:6432/tenant_iam_db?sslmode=disable"),
		WorkerDBURL:        os.Getenv("TENANT_IAM_MIGRATE_URL"),
		NATSURL:            envOrDefault("NATS_URL", "nats://127.0.0.1:4222"),
		RedisAddr:          envOrDefault("REDIS_ADDR", "127.0.0.1:6380"),
		RedisPassword:      os.Getenv("REDIS_PASSWORD"),
		TakmirAuthAPIURL:       envOrDefault("TAKMIR_AUTH_API_URL", "http://takmir-digital-app:4000"),
		TakmirDigitalPublicURL: envOrDefault("TAKMIR_DIGITAL_PUBLIC_URL", "https://takmirdigital.ltmnukotatangerang.com"),
		TakmirUserDBURL:        strings.TrimSpace(os.Getenv("TAKMIR_USER_DB_URL")),
		SessionCookieName:  envOrDefault("TAKMIR_SESSION_COOKIE_NAME", "takmir_session"),
		SessionCacheTTL:    30 * time.Second,
		OutboxPollInterval: 1 * time.Second,
		DemoModeEnabled:    strings.EqualFold(strings.TrimSpace(os.Getenv("DEMO_MODE_ENABLED")), "true"),
		DemoSessionSecret:  os.Getenv("DEMO_SESSION_SECRET"),
		DemoSessionTTL:     parseDurationOrDefault("DEMO_SESSION_TTL", 2*time.Hour),
		CNAMETargetDomain:  envOrDefault("CNAME_TARGET_DOMAIN", "cname.ltmnukotatangerang.com"),
		BaseDomain:         envOrDefault("BASE_DOMAIN", "ltmnukotatangerang.com"),
	}
}

func parseDurationOrDefault(key string, fallback time.Duration) time.Duration {
	if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return fallback
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
