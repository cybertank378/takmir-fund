package config

import (
	"os"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr          string
	LogLevel          string
	DBURL             string
	WorkerDBURL       string
	StorageDir        string
	StoragePublicURL  string
	RedisAddr         string
	RedisPassword     string
	TVCacheTTL        time.Duration
	NATSURL           string
	TenantIAMGRPCAddr string
	TakmirAuthAPIURL  string
	SessionCookieName string
	DemoModeEnabled          bool
	DemoSessionSecret        string
	DemoSessionTTL           time.Duration
	KemenagSIHATAPIURL       string
	KemenagSIHATAPIToken     string
	KemenagMyQuranAPIURL     string
	KemenagDefaultWilayahBPS string
	KemenagDefaultCityID     string
}

func Load() Config {
	return Config{
		HTTPAddr:          envOrDefault("REPORTING_HTTP_ADDR", ":2004"),
		LogLevel:          envOrDefault("LOG_LEVEL", "info"),
		DBURL:             envOrDefault("REPORTING_DB_URL", "postgresql://app_user:app_password@127.0.0.1:6432/reporting_db?sslmode=disable"),
		WorkerDBURL:       os.Getenv("REPORTING_MIGRATE_URL"),
		StorageDir:        envOrDefault("REPORT_STORAGE_DIR", "./storage"),
		StoragePublicURL:  envOrDefault("REPORT_STORAGE_PUBLIC_URL", "http://localhost:2004/files"),
		RedisAddr:         envOrDefault("REDIS_ADDR", "127.0.0.1:6379"),
		RedisPassword:     os.Getenv("REDIS_PASSWORD"),
		TVCacheTTL:        60 * time.Second,
		NATSURL:           envOrDefault("NATS_URL", "nats://127.0.0.1:4222"),
		TenantIAMGRPCAddr: envOrDefault("TENANT_IAM_GRPC_ADDR", "127.0.0.1:2006"),
		TakmirAuthAPIURL:  envOrDefault("TAKMIR_AUTH_API_URL", "http://localhost:3006"),
		SessionCookieName: envOrDefault("TAKMIR_SESSION_COOKIE_NAME", "takmir_session"),
		DemoModeEnabled:          strings.EqualFold(strings.TrimSpace(os.Getenv("DEMO_MODE_ENABLED")), "true"),
		DemoSessionSecret:        os.Getenv("DEMO_SESSION_SECRET"),
		DemoSessionTTL:           parseDurationOrDefault("DEMO_SESSION_TTL", 2*time.Hour),
		KemenagSIHATAPIURL:       envOrDefault("KEMENAG_SIHAT_API_URL", "https://sihat.kemenag.go.id"),
		KemenagSIHATAPIToken:     strings.TrimSpace(os.Getenv("KEMENAG_SIHAT_API_TOKEN")),
		KemenagMyQuranAPIURL:     envOrDefault("KEMENAG_MYQURAN_API_URL", "https://api.myquran.com/v3"),
		KemenagDefaultWilayahBPS: envOrDefault("KEMENAG_DEFAULT_WILAYAH_BPS", "3671"),
		KemenagDefaultCityID:     strings.TrimSpace(os.Getenv("KEMENAG_DEFAULT_CITY_ID")),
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
