package config_test

import (
	"testing"

	"github.com/masjidfin/backend/services/ledger-service/internal/config"
)

func TestLoadDefaultsAndOverrides(t *testing.T) {
	t.Setenv("LEDGER_HTTP_ADDR", "")
	t.Setenv("LEDGER_GRPC_ADDR", "")
	t.Setenv("TENANT_IAM_GRPC_ADDR", "")
	cfg := config.Load()
	if cfg.HTTPAddr != ":2002" || cfg.GRPCAddr != ":2007" || cfg.TenantIAMGRPCAddr != "127.0.0.1:2006" {
		t.Fatalf("defaults = %+v", cfg)
	}

	t.Setenv("LEDGER_HTTP_ADDR", ":2010")
	cfg2 := config.Load()
	if cfg2.HTTPAddr != ":2010" {
		t.Fatalf("override HTTPAddr = %q", cfg2.HTTPAddr)
	}
}
