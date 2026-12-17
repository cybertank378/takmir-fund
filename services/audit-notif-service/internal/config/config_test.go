package config_test

import (
	"testing"

	"github.com/masjidfin/backend/services/audit-notif-service/internal/config"
)

func TestLoadDefaultsAndOverrides(t *testing.T) {
	t.Setenv("AUDIT_HTTP_ADDR", "")
	cfg := config.Load()
	if cfg.HTTPAddr != ":2005" {
		t.Fatalf("HTTPAddr = %q, want :2005", cfg.HTTPAddr)
	}

	t.Setenv("AUDIT_HTTP_ADDR", ":2010")
	cfg2 := config.Load()
	if cfg2.HTTPAddr != ":2010" {
		t.Fatalf("override HTTPAddr = %q", cfg2.HTTPAddr)
	}
}
