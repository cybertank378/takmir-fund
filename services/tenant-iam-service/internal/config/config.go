package config

import (
	"os"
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
	TakmirAuthAPIURL   string
	SessionCookieName  string
	SessionCacheTTL    time.Duration
	OutboxPollInterval time.Duration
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
		TakmirAuthAPIURL:   envOrDefault("TAKMIR_AUTH_API_URL", "http://localhost:3006"),
		SessionCookieName:  envOrDefault("TAKMIR_SESSION_COOKIE_NAME", "takmir_session"),
		SessionCacheTTL:    30 * time.Second,
		OutboxPollInterval: 1 * time.Second,
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
