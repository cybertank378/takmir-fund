package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/domain/entity"
)

type AuditRepository struct {
	txMgr *database.TxManager
}

func NewAuditRepository(txMgr *database.TxManager) *AuditRepository {
	return &AuditRepository{txMgr: txMgr}
}

func (r *AuditRepository) InsertAuditLog(ctx context.Context, logEntry entity.AuditLog) error {
	if logEntry.ID == uuid.Nil {
		logEntry.ID = uuid.Must(uuid.NewV7())
	}
	// Always mask PII recursively before persisting to immutable audit_logs.
	logEntry.BeforeData = entity.MaskJSONPayload(logEntry.BeforeData)
	logEntry.AfterData = entity.MaskJSONPayload(logEntry.AfterData)

	return r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO audit_logs (
				id, tenant_id, actor_id, actor_role, service_name,
				action, resource_type, resource_id, before_data, after_data
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		`, logEntry.ID, logEntry.TenantID, logEntry.ActorID, logEntry.ActorRole, logEntry.ServiceName,
			logEntry.Action, logEntry.ResourceType, logEntry.ResourceID, logEntry.BeforeData, logEntry.AfterData)
		if err != nil {
			return fmt.Errorf("insert audit_logs: %w", err)
		}
		return nil
	})
}

func (r *AuditRepository) ListAuditLogs(ctx context.Context, limit, offset int) ([]entity.AuditLog, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	var out []entity.AuditLog
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, actor_id, actor_role, service_name,
			       action, resource_type, resource_id, before_data, after_data, created_at
			FROM audit_logs
			ORDER BY created_at DESC
			LIMIT $1 OFFSET $2
		`, limit, offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a entity.AuditLog
			if err := rows.Scan(
				&a.ID, &a.TenantID, &a.ActorID, &a.ActorRole, &a.ServiceName,
				&a.Action, &a.ResourceType, &a.ResourceID, &a.BeforeData, &a.AfterData, &a.CreatedAt,
			); err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

// ReserveNotification idempotently reserves a notification slot; returns reserved=false if already sent/queued.
func (r *AuditRepository) ReserveNotification(ctx context.Context, tenantID uuid.UUID, idempotencyKey, channel, maskedRecipient, subject string) (uuid.UUID, bool, error) {
	id := uuid.Must(uuid.NewV7())
	reserved := false
	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO notification_logs (id, tenant_id, idempotency_key, channel, recipient_masked, subject, status)
			VALUES ($1, $2, $3, $4, $5, $6, 'PENDING')
			ON CONFLICT (tenant_id, idempotency_key) DO NOTHING
		`, id, tenantID, idempotencyKey, channel, maskedRecipient, subject)
		if err != nil {
			return err
		}
		reserved = tag.RowsAffected() > 0
		return nil
	})
	return id, reserved, err
}

func (r *AuditRepository) MarkNotificationSent(ctx context.Context, id uuid.UUID) error {
	return r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE notification_logs SET status = 'SENT', sent_at = NOW() WHERE id = $1`, id)
		return err
	})
}

func (r *AuditRepository) MarkNotificationFailed(ctx context.Context, id uuid.UUID, errMsg string) error {
	return r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE notification_logs SET status = 'FAILED', error_message = $1 WHERE id = $2`, errMsg, id)
		return err
	})
}
