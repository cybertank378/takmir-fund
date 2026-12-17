package config_test

import (
	"testing"

	"github.com/masjidfin/backend/services/api-gateway/internal/config"
)

func TestLoadDefaultsAndOverrides(t *testing.T) {
	t.Setenv("GATEWAY_HTTP_ADDR", "")
	t.Setenv("TENANT_IAM_GRPC_ADDR", "")
	t.Setenv("TENANT_IAM_HTTP_URL", "")
	t.Setenv("LEDGER_HTTP_URL", "")
	t.Setenv("DONATION_HTTP_URL", "")
	t.Setenv("REPORTING_HTTP_URL", "")
	t.Setenv("AUDIT_HTTP_URL", "")
	t.Setenv("CORS_ALLOWED_ORIGINS", "")

	cfg := config.Load()
	if cfg.HTTPAddr != ":2000" {
		t.Fatalf("HTTPAddr = %q, want :2000", cfg.HTTPAddr)
	}
	if cfg.TenantIAMGRPCAddr != "127.0.0.1:2006" {
		t.Fatalf("TenantIAMGRPCAddr = %q, want 127.0.0.1:2006", cfg.TenantIAMGRPCAddr)
	}
	if cfg.TenantIAMHTTPURL != "http://127.0.0.1:2001" || cfg.LedgerHTTPURL != "http://127.0.0.1:2002" ||
		cfg.DonationHTTPURL != "http://127.0.0.1:2003" || cfg.ReportingHTTPURL != "http://127.0.0.1:2004" ||
		cfg.AuditNotifHTTPURL != "http://127.0.0.1:2005" {
		t.Fatalf("unexpected default upstream URLs: %+v", cfg)
	}
	if len(cfg.CORSAllowedOrigins) == 0 {
		t.Fatal("expected default CORS origins")
	}

	t.Setenv("GATEWAY_HTTP_ADDR", ":2010")
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://a.masjidfin.id, , https://b.masjidfin.id")
	cfg2 := config.Load()
	if cfg2.HTTPAddr != ":2010" || len(cfg2.CORSAllowedOrigins) != 2 {
		t.Fatalf("override failed: %+v", cfg2)
	}
}
