package config

import (
	"os"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr           string
	LogLevel           string
	BaseDomain         string
	CORSAllowedOrigins []string
	RedisAddr          string
	RedisPassword      string
	TenantIAMGRPCAddr  string
	TakmirAuthAPIURL   string
	TenantIAMHTTPURL   string
	LedgerHTTPURL      string
	DonationHTTPURL    string
	ReportingHTTPURL   string
	AuditNotifHTTPURL  string
	DemoModeEnabled      bool
	DemoSessionSecret    string
	DemoSessionTTL       time.Duration
	DockerControlEnabled bool
	DockerSocketPath     string
}

func Load() Config {
	originsRaw := envOrDefault("CORS_ALLOWED_ORIGINS", "http://localhost:3000,http://localhost:3006,https://takmirdigital.ltmnukotatangerang.com")
	var origins []string
	for _, o := range strings.Split(originsRaw, ",") {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}

	return Config{
		HTTPAddr:           envOrDefault("GATEWAY_HTTP_ADDR", ":2000"),
		LogLevel:           envOrDefault("LOG_LEVEL", "info"),
		BaseDomain:         envOrDefault("GATEWAY_BASE_DOMAIN", "ltmnukotatangerang.com"),
		CORSAllowedOrigins: origins,
		RedisAddr:          envOrDefault("REDIS_ADDR", "127.0.0.1:6379"),
		RedisPassword:      os.Getenv("REDIS_PASSWORD"),
		TenantIAMGRPCAddr:  envOrDefault("TENANT_IAM_GRPC_ADDR", "127.0.0.1:2006"),
		TakmirAuthAPIURL:   envOrDefault("TAKMIR_AUTH_API_URL", "http://localhost:3006"),
		TenantIAMHTTPURL:   envOrDefault("TENANT_IAM_HTTP_URL", "http://127.0.0.1:2001"),
		LedgerHTTPURL:      envOrDefault("LEDGER_HTTP_URL", "http://127.0.0.1:2002"),
		DonationHTTPURL:    envOrDefault("DONATION_HTTP_URL", "http://127.0.0.1:2003"),
		ReportingHTTPURL:   envOrDefault("REPORTING_HTTP_URL", "http://127.0.0.1:2004"),
		AuditNotifHTTPURL:  envOrDefault("AUDIT_HTTP_URL", "http://127.0.0.1:2005"),
		DemoModeEnabled:      strings.EqualFold(strings.TrimSpace(os.Getenv("DEMO_MODE_ENABLED")), "true"),
		DemoSessionSecret:    os.Getenv("DEMO_SESSION_SECRET"),
		DemoSessionTTL:       parseDurationOrDefault("DEMO_SESSION_TTL", 2*time.Hour),
		DockerControlEnabled: envBoolOrDefault("DOCKER_CONTROL_ENABLED", true),
		DockerSocketPath:     envOrDefault("DOCKER_SOCKET_PATH", "/var/run/docker.sock"),
	}
}

func envBoolOrDefault(key string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	return strings.EqualFold(raw, "true") || raw == "1"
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
