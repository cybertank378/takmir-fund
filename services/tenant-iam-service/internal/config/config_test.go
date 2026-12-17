package config_test

import (
	"testing"

	"github.com/masjidfin/backend/services/tenant-iam-service/internal/config"
)

func TestLoadDefaultsAndOverrides(t *testing.T) {
	t.Setenv("TENANT_IAM_HTTP_ADDR", "")
	t.Setenv("TENANT_IAM_GRPC_ADDR", "")
	cfg := config.Load()
	if cfg.HTTPAddr != ":2001" || cfg.GRPCAddr != ":2006" {
		t.Fatalf("defaults = (%q, %q), want (:2001, :2006)", cfg.HTTPAddr, cfg.GRPCAddr)
	}

	t.Setenv("TENANT_IAM_HTTP_ADDR", ":2010")
	t.Setenv("TENANT_IAM_GRPC_ADDR", ":2009")
	cfg2 := config.Load()
	if cfg2.HTTPAddr != ":2010" || cfg2.GRPCAddr != ":2009" {
		t.Fatalf("overrides = (%q, %q)", cfg2.HTTPAddr, cfg2.GRPCAddr)
	}
}
