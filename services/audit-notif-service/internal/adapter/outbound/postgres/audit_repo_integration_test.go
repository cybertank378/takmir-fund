//go:build integration

package postgres_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/domain/entity"
)

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func TestAuditLogsRLSImmutabilityAndNotifIdempotency(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	appDSN := envOrDefault("AUDIT_DB_URL", "postgresql://app_user:app_password@127.0.0.1:6432/audit_db?sslmode=disable")
	adminDSN := envOrDefault("AUDIT_MIGRATE_URL", "postgresql://saas_admin:REPLACE_PASSWORD@127.0.0.1:6432/audit_db?sslmode=disable")

	appPool, err := database.NewPool(ctx, database.Config{DSN: appDSN, MaxConns: 4, MinConns: 1})
	if err != nil {
		t.Fatalf("connect app pool: %v", err)
	}
	defer appPool.Close()

	adminPool, err := database.NewPool(ctx, database.Config{DSN: adminDSN, MaxConns: 2, MinConns: 1})
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()

	tenantA := uuid.Must(uuid.NewV7())
	tenantB := uuid.Must(uuid.NewV7())

	t.Cleanup(func() {
		bg := context.Background()
		ids := []uuid.UUID{tenantA, tenantB}
		_, _ = adminPool.Exec(bg, "ALTER TABLE audit_logs DISABLE TRIGGER trg_prevent_audit_log_mutation")
		_, _ = adminPool.Exec(bg, "DELETE FROM audit_logs WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM notification_logs WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "ALTER TABLE audit_logs ENABLE TRIGGER trg_prevent_audit_log_mutation")
	})

	txMgr := database.NewTxManagerFromPool(appPool)
	repo := postgres.NewAuditRepository(txMgr)

	ctxA := tenantctx.WithTenantID(ctx, tenantA)
	ctxB := tenantctx.WithTenantID(ctx, tenantB)

	logID := uuid.Must(uuid.NewV7())
	if err := repo.InsertAuditLog(ctxA, entity.AuditLog{
		ID:           logID,
		TenantID:     tenantA,
		ActorRole:    "OWNER",
		ServiceName:  "ledger-service",
		Action:       "JOURNAL_POSTED",
		ResourceType: "journal_entry",
		AfterData:    []byte(`{"amount":500000}`),
	}); err != nil {
		t.Fatalf("InsertAuditLog: %v", err)
	}

	// 1. Cross-tenant RLS isolation.
	logsA, err := repo.ListAuditLogs(ctxA, 10, 0)
	if err != nil || len(logsA) != 1 {
		t.Fatalf("Tenant A audit logs = %d (err=%v), want 1", len(logsA), err)
	}
	logsB, err := repo.ListAuditLogs(ctxB, 10, 0)
	if err != nil || len(logsB) != 0 {
		t.Fatalf("Tenant B saw %d audit logs (err=%v), want 0", len(logsB), err)
	}

	// 2. Immutability trigger blocks UPDATE and DELETE on audit_logs.
	err = txMgr.WithTenantTx(ctxA, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE audit_logs SET action = 'TAMPERED' WHERE id = $1", logID)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "Immutable audit log violation") {
		t.Fatalf("expected immutability trigger on UPDATE audit_logs, got: %v", err)
	}

	err = txMgr.WithTenantTx(ctxA, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM audit_logs WHERE id = $1", logID)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "Immutable audit log violation") {
		t.Fatalf("expected immutability trigger on DELETE audit_logs, got: %v", err)
	}

	// 3. Notification idempotency guard prevents duplicate WhatsApp sends.
	_, reserved1, err := repo.ReserveNotification(ctxA, tenantA, "wa:don:1", "WHATSAPP", entity.MaskPhone("081234567890"), "masjidfin.donation.paid")
	if err != nil || !reserved1 {
		t.Fatalf("ReserveNotification #1 = (%v, %v), want (true, nil)", reserved1, err)
	}
	_, reserved2, err := repo.ReserveNotification(ctxA, tenantA, "wa:don:1", "WHATSAPP", entity.MaskPhone("081234567890"), "masjidfin.donation.paid")
	if err != nil || reserved2 {
		t.Fatalf("ReserveNotification #2 (duplicate) = (%v, %v), want (false, nil)", reserved2, err)
	}
}
