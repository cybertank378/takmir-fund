package config

import (
	"os"
	"strings"
)

type Config struct {
	HTTPAddr            string
	LogLevel            string
	BaseDomain          string
	CORSAllowedOrigins  []string
	RedisAddr           string
	RedisPassword       string
	TenantIAMGRPCAddr   string
	TakmirAuthAPIURL    string
	TenantIAMHTTPURL    string
	LedgerHTTPURL       string
	DonationHTTPURL     string
	ReportingHTTPURL    string
	AuditNotifHTTPURL   string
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
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
