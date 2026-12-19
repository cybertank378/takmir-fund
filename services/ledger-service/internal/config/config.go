package config

import (
	"os"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr           string
	GRPCAddr           string
	LogLevel           string
	DBURL              string // Non-superuser app_user DSN (RLS enforced)
	WorkerDBURL        string // System DSN for outbox_events cross-tenant relay
	NATSURL            string
	TenantIAMGRPCAddr  string
	TakmirAuthAPIURL   string
	SessionCookieName  string
	SessionCacheTTL    time.Duration
	ThresholdCacheTTL  time.Duration
	OutboxPollInterval time.Duration
	DemoModeEnabled    bool
	DemoSessionSecret  string
	DemoSessionTTL     time.Duration
}

func Load() Config {
	return Config{
		HTTPAddr:           envOrDefault("LEDGER_HTTP_ADDR", ":2002"),
		GRPCAddr:           envOrDefault("LEDGER_GRPC_ADDR", ":2007"),
		LogLevel:           envOrDefault("LOG_LEVEL", "info"),
		DBURL:              envOrDefault("LEDGER_DB_URL", "postgresql://app_user:app_password@127.0.0.1:6432/ledger_db?sslmode=disable"),
		WorkerDBURL:        os.Getenv("LEDGER_MIGRATE_URL"),
		NATSURL:            envOrDefault("NATS_URL", "nats://127.0.0.1:4222"),
		TenantIAMGRPCAddr:  envOrDefault("TENANT_IAM_GRPC_ADDR", "127.0.0.1:2006"),
		TakmirAuthAPIURL:   envOrDefault("TAKMIR_AUTH_API_URL", "http://localhost:3006"),
		SessionCookieName:  envOrDefault("TAKMIR_SESSION_COOKIE_NAME", "takmir_session"),
		SessionCacheTTL:    30 * time.Second,
		ThresholdCacheTTL:  5 * time.Minute,
		OutboxPollInterval: 1 * time.Second,
		DemoModeEnabled:    strings.EqualFold(strings.TrimSpace(os.Getenv("DEMO_MODE_ENABLED")), "true"),
		DemoSessionSecret:  os.Getenv("DEMO_SESSION_SECRET"),
		DemoSessionTTL:     parseDurationOrDefault("DEMO_SESSION_TTL", 2*time.Hour),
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
