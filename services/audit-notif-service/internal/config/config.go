package config

import "os"

type Config struct {
	HTTPAddr          string
	LogLevel          string
	DBURL             string
	NATSURL           string
	TakmirAuthAPIURL  string
	SessionCookieName string
	WAProvider        string
	WAHABaseURL       string
	WAHAAPIKey        string
	WAHASession       string
	DefaultWAPhone    string
}

func Load() Config {
	return Config{
		HTTPAddr:          envOrDefault("AUDIT_HTTP_ADDR", ":2005"),
		LogLevel:          envOrDefault("LOG_LEVEL", "info"),
		DBURL:             envOrDefault("AUDIT_DB_URL", "postgresql://app_user:app_password@127.0.0.1:6432/audit_db?sslmode=disable"),
		NATSURL:           envOrDefault("NATS_URL", "nats://127.0.0.1:4222"),
		TakmirAuthAPIURL:  envOrDefault("TAKMIR_AUTH_API_URL", "http://localhost:3006"),
		SessionCookieName: envOrDefault("TAKMIR_SESSION_COOKIE_NAME", "takmir_session"),
		WAProvider:        envOrDefault("WA_PROVIDER", "self_hosted"),
		WAHABaseURL:       envOrDefault("WA_SELF_HOSTED_BASE_URL", "http://127.0.0.1:4008"),
		WAHAAPIKey:        os.Getenv("WA_SELF_HOSTED_API_KEY"),
		WAHASession:       envOrDefault("WA_SELF_HOSTED_SESSION", "default"),
		DefaultWAPhone:    os.Getenv("WA_DEFAULT_NOTIFY_PHONE"),
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
