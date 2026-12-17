package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

// TenantRepository implements port.TenantRepository using pgx/v5 and RLS-enforced TxManager.
type TenantRepository struct {
	txMgr *database.TxManager
}

// NewTenantRepository creates a PostgreSQL-backed TenantRepository.
func NewTenantRepository(txMgr *database.TxManager) *TenantRepository {
	return &TenantRepository{txMgr: txMgr}
}

func (r *TenantRepository) ActivateTenant(
	ctx context.Context,
	cfg entity.TenantConfig,
	owner entity.FinanceMember,
	sub entity.Subscription,
	eventPayload []byte,
) (*entity.TenantConfig, error) {
	var created entity.TenantConfig

	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		const insertCfgSQL = `
			INSERT INTO tenant_configs (
				tenant_id, slug, custom_domain, timezone, approval_threshold,
				public_transparency_enabled, payment_gateway_config, status, activated_by
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING tenant_id, slug, custom_domain, timezone, approval_threshold,
			          public_transparency_enabled, payment_gateway_config, status,
			          activated_by, created_at, updated_at
		`
		err := tx.QueryRow(ctx, insertCfgSQL,
			cfg.TenantID,
			cfg.Slug,
			cfg.CustomDomain,
			cfg.Timezone,
			cfg.ApprovalThreshold,
			cfg.PublicTransparencyEnabled,
			cfg.PaymentGatewayConfig,
			string(cfg.Status),
			cfg.ActivatedBy,
		).Scan(
			&created.TenantID,
			&created.Slug,
			&created.CustomDomain,
			&created.Timezone,
			&created.ApprovalThreshold,
			&created.PublicTransparencyEnabled,
			&created.PaymentGatewayConfig,
			&created.Status,
			&created.ActivatedBy,
			&created.CreatedAt,
			&created.UpdatedAt,
		)
		if err != nil {
			return mapUniqueViolation(err)
		}

		const insertMemberSQL = `
			INSERT INTO tenant_finance_roles (id, tenant_id, user_id, finance_role, is_active, assigned_by)
			VALUES ($1, $2, $3, $4, $5, $6)
		`
		if _, err := tx.Exec(ctx, insertMemberSQL,
			owner.ID,
			owner.TenantID,
			owner.UserID,
			string(owner.FinanceRole),
			owner.IsActive,
			owner.AssignedBy,
		); err != nil {
			return fmt.Errorf("insert initial owner role: %w", err)
		}

		const insertSubSQL = `
			INSERT INTO subscriptions (id, tenant_id, plan_code, status, current_period_end)
			VALUES ($1, $2, $3, $4, $5)
		`
		if _, err := tx.Exec(ctx, insertSubSQL,
			sub.ID,
			sub.TenantID,
			sub.PlanCode,
			sub.Status,
			sub.CurrentPeriodEnd,
		); err != nil {
			return fmt.Errorf("insert default subscription: %w", err)
		}

		if _, err := messaging.InsertOutboxEvent(ctx, tx, messaging.OutboxEvent{
			TenantID:      cfg.TenantID,
			AggregateType: "tenant",
			AggregateID:   cfg.TenantID,
			EventType:     usecase.EventTenantCreated,
			Payload:       eventPayload,
		}); err != nil {
			return fmt.Errorf("insert tenant.created outbox event: %w", err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &created, nil
}

func (r *TenantRepository) GetTenantConfig(ctx context.Context) (*entity.TenantConfig, error) {
	var cfg entity.TenantConfig

	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			SELECT tenant_id, slug, custom_domain, timezone, approval_threshold,
			       public_transparency_enabled, payment_gateway_config, status,
			       activated_by, created_at, updated_at
			FROM tenant_configs
			LIMIT 1
		`
		err := tx.QueryRow(ctx, query).Scan(
			&cfg.TenantID,
			&cfg.Slug,
			&cfg.CustomDomain,
			&cfg.Timezone,
			&cfg.ApprovalThreshold,
			&cfg.PublicTransparencyEnabled,
			&cfg.PaymentGatewayConfig,
			&cfg.Status,
			&cfg.ActivatedBy,
			&cfg.CreatedAt,
			&cfg.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrTenantNotFound
		}
		return err
	})
	if err != nil {
		return nil, err
	}

	return &cfg, nil
}

func (r *TenantRepository) GetTenantBySlug(ctx context.Context, slug string) (*entity.TenantConfig, error) {
	var cfg entity.TenantConfig

	err := r.txMgr.WithSystemTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			SELECT tenant_id, slug, timezone, approval_threshold,
			       public_transparency_enabled, status, payment_gateway_config
			FROM resolve_tenant_by_slug($1)
		`
		err := tx.QueryRow(ctx, query, slug).Scan(
			&cfg.TenantID,
			&cfg.Slug,
			&cfg.Timezone,
			&cfg.ApprovalThreshold,
			&cfg.PublicTransparencyEnabled,
			&cfg.Status,
			&cfg.PaymentGatewayConfig,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrTenantNotFound
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (r *TenantRepository) UpdateTenantConfig(ctx context.Context, cfg entity.TenantConfig) (*entity.TenantConfig, error) {
	var updated entity.TenantConfig

	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			UPDATE tenant_configs
			SET timezone = $1,
			    approval_threshold = $2,
			    public_transparency_enabled = $3,
			    custom_domain = $4,
			    updated_at = NOW()
			WHERE tenant_id = $5
			RETURNING tenant_id, slug, custom_domain, timezone, approval_threshold,
			          public_transparency_enabled, payment_gateway_config, status,
			          activated_by, created_at, updated_at
		`
		err := tx.QueryRow(ctx, query,
			cfg.Timezone,
			cfg.ApprovalThreshold,
			cfg.PublicTransparencyEnabled,
			cfg.CustomDomain,
			cfg.TenantID,
		).Scan(
			&updated.TenantID,
			&updated.Slug,
			&updated.CustomDomain,
			&updated.Timezone,
			&updated.ApprovalThreshold,
			&updated.PublicTransparencyEnabled,
			&updated.PaymentGatewayConfig,
			&updated.Status,
			&updated.ActivatedBy,
			&updated.CreatedAt,
			&updated.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrTenantNotFound
		}
		return err
	})
	if err != nil {
		return nil, err
	}

	return &updated, nil
}

func (r *TenantRepository) ListMembers(ctx context.Context) ([]entity.FinanceMember, error) {
	var members []entity.FinanceMember

	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			SELECT id, tenant_id, user_id, finance_role, is_active, assigned_by, created_at, updated_at
			FROM tenant_finance_roles
			ORDER BY created_at ASC
		`
		rows, err := tx.Query(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()

		for rows.Next() {
			var m entity.FinanceMember
			var role string
			if err := rows.Scan(
				&m.ID, &m.TenantID, &m.UserID, &role, &m.IsActive,
				&m.AssignedBy, &m.CreatedAt, &m.UpdatedAt,
			); err != nil {
				return err
			}
			m.FinanceRole = entity.FinanceRole(role)
			members = append(members, m)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}

	return members, nil
}

func (r *TenantRepository) GetMember(ctx context.Context, userID uuid.UUID) (*entity.FinanceMember, error) {
	var m entity.FinanceMember

	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			SELECT id, tenant_id, user_id, finance_role, is_active, assigned_by, created_at, updated_at
			FROM tenant_finance_roles
			WHERE user_id = $1
		`
		var role string
		err := tx.QueryRow(ctx, query, userID).Scan(
			&m.ID, &m.TenantID, &m.UserID, &role, &m.IsActive,
			&m.AssignedBy, &m.CreatedAt, &m.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrMemberNotFound
		}
		if err != nil {
			return err
		}
		m.FinanceRole = entity.FinanceRole(role)
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &m, nil
}

func (r *TenantRepository) UpsertMember(ctx context.Context, member entity.FinanceMember) (*entity.FinanceMember, error) {
	var saved entity.FinanceMember

	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			INSERT INTO tenant_finance_roles (id, tenant_id, user_id, finance_role, is_active, assigned_by)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (tenant_id, user_id)
			DO UPDATE SET
				finance_role = EXCLUDED.finance_role,
				is_active    = EXCLUDED.is_active,
				assigned_by  = EXCLUDED.assigned_by,
				updated_at   = NOW()
			RETURNING id, tenant_id, user_id, finance_role, is_active, assigned_by, created_at, updated_at
		`
		var role string
		err := tx.QueryRow(ctx, query,
			member.ID,
			member.TenantID,
			member.UserID,
			string(member.FinanceRole),
			member.IsActive,
			member.AssignedBy,
		).Scan(
			&saved.ID, &saved.TenantID, &saved.UserID, &role, &saved.IsActive,
			&saved.AssignedBy, &saved.CreatedAt, &saved.UpdatedAt,
		)
		if err != nil {
			return err
		}
		saved.FinanceRole = entity.FinanceRole(role)
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &saved, nil
}

func mapUniqueViolation(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		if pgErr.ConstraintName == "tenant_configs_slug_key" {
			return domain.ErrSlugAlreadyUsed
		}
		return domain.ErrTenantAlreadyActive
	}
	return fmt.Errorf("insert tenant_configs: %w", err)
}
