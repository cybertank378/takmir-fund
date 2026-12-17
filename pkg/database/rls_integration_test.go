//go:build integration

package database_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/tenantctx"
)

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func TestWithTenantTxRLSIsolation(t *testing.T) {
	ctx := context.Background()

	adminDSN := envOrDefault(
		"LEDGER_MIGRATE_URL",
		"postgresql://saas_admin:REPLACE_PASSWORD@127.0.0.1:6432/ledger_db?sslmode=disable",
	)
	appDSN := envOrDefault(
		"LEDGER_DB_URL",
		"postgresql://app_user:app_password@127.0.0.1:6432/ledger_db?sslmode=disable",
	)

	adminPool, err := database.NewPool(ctx, database.Config{DSN: adminDSN, MaxConns: 2, MinConns: 1})
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()

	// Create temporary RLS-protected table owned by saas_admin.
	setupSQL := `
		DROP TABLE IF EXISTS _rls_smoke_test;
		CREATE TABLE _rls_smoke_test (
			id UUID PRIMARY KEY,
			tenant_id UUID NOT NULL,
			label TEXT NOT NULL
		);
		ALTER TABLE _rls_smoke_test ENABLE ROW LEVEL SECURITY;
		ALTER TABLE _rls_smoke_test FORCE ROW LEVEL SECURITY;
		CREATE POLICY tenant_isolation_policy ON _rls_smoke_test
			USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
			WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);
	`
	if _, err := adminPool.Exec(ctx, setupSQL); err != nil {
		t.Fatalf("setup RLS smoke table: %v", err)
	}
	t.Cleanup(func() {
		_, _ = adminPool.Exec(context.Background(), "DROP TABLE IF EXISTS _rls_smoke_test;")
	})

	appPool, err := database.NewPool(ctx, database.Config{DSN: appDSN, MaxConns: 4, MinConns: 1})
	if err != nil {
		t.Fatalf("connect app_user pool: %v", err)
	}
	defer appPool.Close()

	txMgr := database.NewTxManagerFromPool(appPool)

	tenantA := uuid.Must(uuid.NewV7())
	tenantB := uuid.Must(uuid.NewV7())
	ctxA := tenantctx.WithTenantID(ctx, tenantA)
	ctxB := tenantctx.WithTenantID(ctx, tenantB)

	rowA := uuid.Must(uuid.NewV7())
	rowB := uuid.Must(uuid.NewV7())

	// 1. Tenant A inserts its own row.
	if err := txMgr.WithTenantTx(ctxA, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO _rls_smoke_test (id, tenant_id, label) VALUES ($1, $2, $3)", rowA, tenantA, "Masjid Al-Ikhlas")
		return err
	}); err != nil {
		t.Fatalf("insert tenant A row: %v", err)
	}

	// 2. Tenant B inserts its own row.
	if err := txMgr.WithTenantTx(ctxB, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO _rls_smoke_test (id, tenant_id, label) VALUES ($1, $2, $3)", rowB, tenantB, "Masjid An-Nur")
		return err
	}); err != nil {
		t.Fatalf("insert tenant B row: %v", err)
	}

	// 3. Tenant A MUST only see Tenant A's row.
	if err := txMgr.WithTenantReadTx(ctxA, func(ctx context.Context, tx pgx.Tx) error {
		var count int
		var label string
		if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM _rls_smoke_test").Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			t.Fatalf("tenant A sees %d rows, want 1", count)
		}
		if err := tx.QueryRow(ctx, "SELECT label FROM _rls_smoke_test").Scan(&label); err != nil {
			return err
		}
		if label != "Masjid Al-Ikhlas" {
			t.Fatalf("tenant A saw label %q, want %q", label, "Masjid Al-Ikhlas")
		}
		return nil
	}); err != nil {
		t.Fatalf("read tenant A rows: %v", err)
	}

	// 4. Tenant B MUST only see Tenant B's row.
	if err := txMgr.WithTenantReadTx(ctxB, func(ctx context.Context, tx pgx.Tx) error {
		var count int
		var label string
		if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM _rls_smoke_test").Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			t.Fatalf("tenant B sees %d rows, want 1", count)
		}
		if err := tx.QueryRow(ctx, "SELECT label FROM _rls_smoke_test").Scan(&label); err != nil {
			return err
		}
		if label != "Masjid An-Nur" {
			t.Fatalf("tenant B saw label %q, want %q", label, "Masjid An-Nur")
		}
		return nil
	}); err != nil {
		t.Fatalf("read tenant B rows: %v", err)
	}

	// 5. Tenant A MUST NOT be able to insert a row for Tenant B (WITH CHECK violation).
	err = txMgr.WithTenantTx(ctxA, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO _rls_smoke_test (id, tenant_id, label) VALUES ($1, $2, $3)", uuid.Must(uuid.NewV7()), tenantB, "Spoofed")
		return err
	})
	if err == nil {
		t.Fatal("expected RLS WITH CHECK error when Tenant A inserts Tenant B row, got nil")
	}

	// 6. Tenant A MUST NOT be able to delete Tenant B's row (0 rows affected).
	if err := txMgr.WithTenantTx(ctxA, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM _rls_smoke_test WHERE id = $1", rowB)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 0 {
			t.Fatalf("tenant A deleted %d rows belonging to tenant B, want 0", tag.RowsAffected())
		}
		return nil
	}); err != nil {
		t.Fatalf("cross-tenant delete check: %v", err)
	}
}
