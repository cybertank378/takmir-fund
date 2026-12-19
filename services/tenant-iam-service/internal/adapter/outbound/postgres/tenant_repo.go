package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/pkg/tenantctx"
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
			SELECT tc.tenant_id, tc.slug, tc.custom_domain, tc.custom_domain_status,
			       tc.custom_domain_verify_token, tc.custom_domain_verified_at,
			       tc.timezone, tc.approval_threshold,
			       tc.public_transparency_enabled, tc.payment_gateway_config, tc.status,
			       tc.activated_by, COALESCE(s.plan_code, 'FREE'), COALESCE(s.status, 'ACTIVE'),
			       tc.created_at, tc.updated_at
			FROM tenant_configs tc
			LEFT JOIN subscriptions s ON s.tenant_id = tc.tenant_id
			LIMIT 1
		`
		err := tx.QueryRow(ctx, query).Scan(
			&cfg.TenantID,
			&cfg.Slug,
			&cfg.CustomDomain,
			&cfg.CustomDomainStatus,
			&cfg.CustomDomainVerifyToken,
			&cfg.CustomDomainVerifiedAt,
			&cfg.Timezone,
			&cfg.ApprovalThreshold,
			&cfg.PublicTransparencyEnabled,
			&cfg.PaymentGatewayConfig,
			&cfg.Status,
			&cfg.ActivatedBy,
			&cfg.PlanCode,
			&cfg.SubscriptionStatus,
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
			       public_transparency_enabled, status, payment_gateway_config,
			       mosque_name, mosque_code, mosque_type, region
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
			&cfg.MosqueName,
			&cfg.MosqueCode,
			&cfg.MosqueType,
			&cfg.Region,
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

func (r *TenantRepository) GetTenantByCustomDomain(ctx context.Context, customDomain string) (*entity.TenantConfig, error) {
	var cfg entity.TenantConfig

	err := r.txMgr.WithSystemTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			SELECT tenant_id, slug, timezone, approval_threshold,
			       public_transparency_enabled, status, payment_gateway_config,
			       mosque_name, mosque_code, mosque_type, region,
			       plan_code, subscription_status
			FROM resolve_tenant_by_custom_domain($1)
		`
		err := tx.QueryRow(ctx, query, customDomain).Scan(
			&cfg.TenantID,
			&cfg.Slug,
			&cfg.Timezone,
			&cfg.ApprovalThreshold,
			&cfg.PublicTransparencyEnabled,
			&cfg.Status,
			&cfg.PaymentGatewayConfig,
			&cfg.MosqueName,
			&cfg.MosqueCode,
			&cfg.MosqueType,
			&cfg.Region,
			&cfg.PlanCode,
			&cfg.SubscriptionStatus,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrDomainNotVerified
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	d := strings.ToLower(strings.TrimSpace(customDomain))
	cfg.CustomDomain = &d
	cfg.CustomDomainStatus = string(entity.CustomDomainVerified)
	return &cfg, nil
}

func (r *TenantRepository) UpdateCustomDomainState(
	ctx context.Context,
	tenantID uuid.UUID,
	customDomain *string,
	status string,
	verifyToken *string,
	verifiedAt *time.Time,
) (*entity.TenantConfig, error) {
	var updated entity.TenantConfig

	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			UPDATE tenant_configs
			SET custom_domain = $1,
			    custom_domain_status = $2,
			    custom_domain_verify_token = $3,
			    custom_domain_verified_at = $4,
			    updated_at = NOW()
			WHERE tenant_id = $5
			RETURNING tenant_id, slug, custom_domain, custom_domain_status,
			          custom_domain_verify_token, custom_domain_verified_at,
			          timezone, approval_threshold, public_transparency_enabled,
			          payment_gateway_config, status, activated_by, created_at, updated_at
		`
		err := tx.QueryRow(ctx, query,
			customDomain,
			status,
			verifyToken,
			verifiedAt,
			tenantID,
		).Scan(
			&updated.TenantID,
			&updated.Slug,
			&updated.CustomDomain,
			&updated.CustomDomainStatus,
			&updated.CustomDomainVerifyToken,
			&updated.CustomDomainVerifiedAt,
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
		return mapUniqueViolation(err)
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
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

func (r *TenantRepository) ListTenants(ctx context.Context, filter entity.TenantListFilter) (*entity.TenantListResult, error) {
	if filter.Page <= 0 {
		filter.Page = 1
	}
	if filter.Limit <= 0 {
		filter.Limit = 20
	}
	if filter.Limit > 100 {
		filter.Limit = 100
	}
	offset := (filter.Page - 1) * filter.Limit

	res := &entity.TenantListResult{
		Items: []entity.TenantConfig{},
		Page:  filter.Page,
		Limit: filter.Limit,
	}

	err := r.txMgr.WithSystemTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT admin_count_tenants($1, $2)`, filter.Search, filter.Status).Scan(&res.Total); err != nil {
			return fmt.Errorf("count tenants: %w", err)
		}

		const query = `
			SELECT tenant_id, slug, custom_domain, custom_domain_status,
			       custom_domain_verify_token, custom_domain_verified_at,
			       timezone, approval_threshold,
			       public_transparency_enabled, payment_gateway_config, status, activated_by,
			       mosque_name, mosque_code, mosque_type, address, region, latitude, longitude, synced_at,
			       plan_code, subscription_status, created_at, updated_at
			FROM admin_list_tenants($1, $2, $3, $4)
		`
		rows, err := tx.Query(ctx, query, filter.Search, filter.Status, filter.Limit, offset)
		if err != nil {
			return fmt.Errorf("list tenants: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var cfg entity.TenantConfig
			var statusStr string
			if err := rows.Scan(
				&cfg.TenantID, &cfg.Slug, &cfg.CustomDomain, &cfg.CustomDomainStatus,
				&cfg.CustomDomainVerifyToken, &cfg.CustomDomainVerifiedAt,
				&cfg.Timezone, &cfg.ApprovalThreshold,
				&cfg.PublicTransparencyEnabled, &cfg.PaymentGatewayConfig, &statusStr, &cfg.ActivatedBy,
				&cfg.MosqueName, &cfg.MosqueCode, &cfg.MosqueType, &cfg.Address, &cfg.Region,
				&cfg.Latitude, &cfg.Longitude, &cfg.SyncedAt,
				&cfg.PlanCode, &cfg.SubscriptionStatus, &cfg.CreatedAt, &cfg.UpdatedAt,
			); err != nil {
				return err
			}
			cfg.Status = entity.TenantStatus(statusStr)
			res.Items = append(res.Items, cfg)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}

	if res.Total > 0 {
		res.TotalPages = int((res.Total + int64(res.Limit) - 1) / int64(res.Limit))
	} else {
		res.TotalPages = 1
	}
	return res, nil
}

func (r *TenantRepository) GetTenantByID(ctx context.Context, tenantID uuid.UUID) (*entity.TenantConfig, error) {
	var cfg entity.TenantConfig
	scopedCtx := tenantctx.WithTenantID(ctx, tenantID)

	err := r.txMgr.WithTenantReadTx(scopedCtx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			SELECT tc.tenant_id, tc.slug, tc.custom_domain, tc.custom_domain_status,
			       tc.custom_domain_verify_token, tc.custom_domain_verified_at,
			       tc.timezone, tc.approval_threshold,
			       tc.public_transparency_enabled, tc.payment_gateway_config, tc.status, tc.activated_by,
			       tc.mosque_name, tc.mosque_code, tc.mosque_type, tc.address, tc.region,
			       tc.latitude, tc.longitude, tc.synced_at,
			       COALESCE(s.plan_code, 'FREE'), COALESCE(s.status, 'INACTIVE'),
			       tc.created_at, tc.updated_at
			FROM tenant_configs tc
			LEFT JOIN subscriptions s ON s.tenant_id = tc.tenant_id
			WHERE tc.tenant_id = $1
			LIMIT 1
		`
		var statusStr string
		err := tx.QueryRow(ctx, query, tenantID).Scan(
			&cfg.TenantID, &cfg.Slug, &cfg.CustomDomain, &cfg.CustomDomainStatus,
			&cfg.CustomDomainVerifyToken, &cfg.CustomDomainVerifiedAt,
			&cfg.Timezone, &cfg.ApprovalThreshold,
			&cfg.PublicTransparencyEnabled, &cfg.PaymentGatewayConfig, &statusStr, &cfg.ActivatedBy,
			&cfg.MosqueName, &cfg.MosqueCode, &cfg.MosqueType, &cfg.Address, &cfg.Region,
			&cfg.Latitude, &cfg.Longitude, &cfg.SyncedAt,
			&cfg.PlanCode, &cfg.SubscriptionStatus,
			&cfg.CreatedAt, &cfg.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrTenantNotFound
		}
		if err != nil {
			return err
		}
		cfg.Status = entity.TenantStatus(statusStr)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (r *TenantRepository) UpdateTenantStatus(ctx context.Context, tenantID uuid.UUID, status entity.TenantStatus) (*entity.TenantConfig, error) {
	var updated entity.TenantConfig
	scopedCtx := tenantctx.WithTenantID(ctx, tenantID)

	err := r.txMgr.WithTenantTx(scopedCtx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			UPDATE tenant_configs
			SET status = $1, updated_at = NOW()
			WHERE tenant_id = $2
			RETURNING tenant_id, slug, custom_domain, timezone, approval_threshold,
			          public_transparency_enabled, payment_gateway_config, status, activated_by,
			          mosque_name, mosque_code, mosque_type, address, region,
			          latitude, longitude, synced_at, created_at, updated_at
		`
		var statusStr string
		err := tx.QueryRow(ctx, query, string(status), tenantID).Scan(
			&updated.TenantID, &updated.Slug, &updated.CustomDomain, &updated.Timezone, &updated.ApprovalThreshold,
			&updated.PublicTransparencyEnabled, &updated.PaymentGatewayConfig, &statusStr, &updated.ActivatedBy,
			&updated.MosqueName, &updated.MosqueCode, &updated.MosqueType, &updated.Address, &updated.Region,
			&updated.Latitude, &updated.Longitude, &updated.SyncedAt, &updated.CreatedAt, &updated.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrTenantNotFound
		}
		if err != nil {
			return err
		}
		updated.Status = entity.TenantStatus(statusStr)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (r *TenantRepository) UpsertMosqueMetadata(ctx context.Context, meta entity.MosqueMetadata) (*entity.TenantConfig, error) {
	var saved entity.TenantConfig
	scopedCtx := tenantctx.WithTenantID(ctx, meta.TenantID)

	err := r.txMgr.WithTenantTx(scopedCtx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			INSERT INTO tenant_configs (
				tenant_id, slug, timezone, approval_threshold, public_transparency_enabled,
				payment_gateway_config, status, activated_by,
				mosque_name, mosque_code, mosque_type, address, region, latitude, longitude, synced_at
			)
			VALUES (
				$1, $2, 'Asia/Jakarta', 1000000, TRUE,
				'{}'::jsonb, 'PENDING', $3,
				$4, $5, $6, $7, $8, $9, $10, NOW()
			)
			ON CONFLICT (tenant_id) DO UPDATE SET
				mosque_name = EXCLUDED.mosque_name,
				mosque_code = COALESCE(EXCLUDED.mosque_code, tenant_configs.mosque_code),
				mosque_type = EXCLUDED.mosque_type,
				address     = EXCLUDED.address,
				region      = EXCLUDED.region,
				latitude    = COALESCE(EXCLUDED.latitude, tenant_configs.latitude),
				longitude   = COALESCE(EXCLUDED.longitude, tenant_configs.longitude),
				synced_at   = NOW(),
				updated_at  = NOW()
			RETURNING tenant_id, slug, custom_domain, timezone, approval_threshold,
			          public_transparency_enabled, payment_gateway_config, status, activated_by,
			          mosque_name, mosque_code, mosque_type, address, region,
			          latitude, longitude, synced_at, created_at, updated_at
		`
		var statusStr string
		err := tx.QueryRow(ctx, query,
			meta.TenantID, meta.Slug, meta.SyncedBy,
			meta.MosqueName, meta.MosqueCode, meta.MosqueType, meta.Address, meta.Region,
			meta.Latitude, meta.Longitude,
		).Scan(
			&saved.TenantID, &saved.Slug, &saved.CustomDomain, &saved.Timezone, &saved.ApprovalThreshold,
			&saved.PublicTransparencyEnabled, &saved.PaymentGatewayConfig, &statusStr, &saved.ActivatedBy,
			&saved.MosqueName, &saved.MosqueCode, &saved.MosqueType, &saved.Address, &saved.Region,
			&saved.Latitude, &saved.Longitude, &saved.SyncedAt, &saved.CreatedAt, &saved.UpdatedAt,
		)
		if err != nil {
			return mapUniqueViolation(err)
		}
		saved.Status = entity.TenantStatus(statusStr)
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

func (r *TenantRepository) GetAdoptionStats(ctx context.Context) ([]entity.RegionAdoptionStat, error) {
	var out []entity.RegionAdoptionStat
	err := r.txMgr.WithSystemTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT region, total_tenants, masjid_count, musholla_count,
			       active_count, pending_count, suspended_count, public_transparency_count
			FROM admin_adoption_stats()
		`)
		if err != nil {
			return fmt.Errorf("query admin_adoption_stats: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var s entity.RegionAdoptionStat
			if err := rows.Scan(
				&s.Region, &s.TotalTenants, &s.MasjidCount, &s.MushollaCount,
				&s.ActiveCount, &s.PendingCount, &s.SuspendedCount, &s.PublicTransparencyCount,
			); err != nil {
				return err
			}
			out = append(out, s)
		}
		return rows.Err()
	})
	return out, err
}

func (r *TenantRepository) CreateSubscriptionUpgradeRequest(
	ctx context.Context,
	req entity.SubscriptionUpgradeRequest,
	eventPayload []byte,
) (*entity.SubscriptionUpgradeRequest, error) {
	var saved entity.SubscriptionUpgradeRequest
	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO subscription_upgrade_requests (
				id, tenant_id, current_plan, target_plan, contact_name, contact_phone, notes, status, requested_by
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING id, tenant_id, current_plan, target_plan, contact_name, contact_phone, notes, status, requested_by, created_at, updated_at
		`, req.ID, req.TenantID, req.CurrentPlan, req.TargetPlan, req.ContactName, req.ContactPhone, req.Notes, req.Status, req.RequestedBy).Scan(
			&saved.ID, &saved.TenantID, &saved.CurrentPlan, &saved.TargetPlan,
			&saved.ContactName, &saved.ContactPhone, &saved.Notes, &saved.Status,
			&saved.RequestedBy, &saved.CreatedAt, &saved.UpdatedAt,
		)
		if err != nil {
			return err
		}

		if len(eventPayload) > 0 {
			if _, err := messaging.InsertOutboxEvent(ctx, tx, messaging.OutboxEvent{
				TenantID:      req.TenantID,
				AggregateType: "subscription_upgrade_request",
				AggregateID:   saved.ID,
				EventType:     usecase.EventSubscriptionUpgradeRequested,
				Payload:       eventPayload,
			}); err != nil {
				return fmt.Errorf("insert subscription upgrade outbox event: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

func (r *TenantRepository) ListMySubscriptionUpgrades(ctx context.Context) ([]entity.SubscriptionUpgradeRequest, error) {
	var out []entity.SubscriptionUpgradeRequest
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, current_plan, target_plan, contact_name, contact_phone,
			       notes, status, requested_by, reviewed_by, reviewed_at, review_notes, created_at, updated_at
			FROM subscription_upgrade_requests
			ORDER BY created_at DESC
		`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item entity.SubscriptionUpgradeRequest
			if err := rows.Scan(
				&item.ID, &item.TenantID, &item.CurrentPlan, &item.TargetPlan,
				&item.ContactName, &item.ContactPhone, &item.Notes, &item.Status,
				&item.RequestedBy, &item.ReviewedBy, &item.ReviewedAt, &item.ReviewNotes,
				&item.CreatedAt, &item.UpdatedAt,
			); err != nil {
				return err
			}
			out = append(out, item)
		}
		return rows.Err()
	})
	return out, err
}

func (r *TenantRepository) ListSubscriptionUpgrades(ctx context.Context, status string, page, limit int) (*entity.SubscriptionUpgradeListResult, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	offset := (page - 1) * limit
	res := &entity.SubscriptionUpgradeListResult{
		Items: []entity.SubscriptionUpgradeRequest{},
		Page:  page,
		Limit: limit,
	}

	err := r.txMgr.WithSystemTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT admin_count_subscription_upgrades($1)`, status).Scan(&res.Total); err != nil {
			return fmt.Errorf("count subscription upgrades: %w", err)
		}
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, mosque_name, slug, current_plan, target_plan,
			       contact_name, contact_phone, notes, status, requested_by,
			       reviewed_by, reviewed_at, review_notes, created_at, updated_at
			FROM admin_list_subscription_upgrades($1, $2, $3)
		`, status, limit, offset)
		if err != nil {
			return fmt.Errorf("list subscription upgrades: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var item entity.SubscriptionUpgradeRequest
			if err := rows.Scan(
				&item.ID, &item.TenantID, &item.MosqueName, &item.Slug,
				&item.CurrentPlan, &item.TargetPlan, &item.ContactName, &item.ContactPhone,
				&item.Notes, &item.Status, &item.RequestedBy,
				&item.ReviewedBy, &item.ReviewedAt, &item.ReviewNotes,
				&item.CreatedAt, &item.UpdatedAt,
			); err != nil {
				return err
			}
			res.Items = append(res.Items, item)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	if res.Total > 0 {
		res.TotalPages = int((res.Total + int64(res.Limit) - 1) / int64(res.Limit))
	} else {
		res.TotalPages = 1
	}
	return res, nil
}

func (r *TenantRepository) ReviewSubscriptionUpgrade(
	ctx context.Context,
	requestID uuid.UUID,
	action string,
	reviewerID uuid.UUID,
	notes string,
) (*entity.SubscriptionUpgradeRequest, error) {
	var updated entity.SubscriptionUpgradeRequest
	err := r.txMgr.WithSystemTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT id, tenant_id, mosque_name, slug, current_plan, target_plan,
			       contact_name, contact_phone, notes, status, requested_by,
			       reviewed_by, reviewed_at, review_notes, created_at, updated_at
			FROM admin_review_subscription_upgrade($1, $2, $3, $4)
		`, requestID, action, reviewerID, notes).Scan(
			&updated.ID, &updated.TenantID, &updated.MosqueName, &updated.Slug,
			&updated.CurrentPlan, &updated.TargetPlan, &updated.ContactName, &updated.ContactPhone,
			&updated.Notes, &updated.Status, &updated.RequestedBy,
			&updated.ReviewedBy, &updated.ReviewedAt, &updated.ReviewNotes,
			&updated.CreatedAt, &updated.UpdatedAt,
		)
		if err != nil {
			msg := err.Error()
			switch {
			case strings.Contains(msg, "UPGRADE_REQUEST_NOT_FOUND"):
				return domain.ErrUpgradeRequestNotFound
			case strings.Contains(msg, "UPGRADE_ALREADY_REVIEWED"):
				return domain.ErrUpgradeAlreadyReviewed
			case strings.Contains(msg, "INVALID_REVIEW_ACTION"):
				return domain.ErrInvalidReviewAction
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (r *TenantRepository) UpsertTenantSubscription(ctx context.Context, sub entity.Subscription) (*entity.Subscription, error) {
	var saved entity.Subscription
	err := r.txMgr.WithSystemTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT id, tenant_id, plan_code, status, current_period_end, created_at, updated_at
			FROM admin_upsert_tenant_subscription($1, $2, $3, $4)
		`, sub.TenantID, sub.PlanCode, sub.Status, sub.CurrentPeriodEnd).Scan(
			&saved.ID, &saved.TenantID, &saved.PlanCode, &saved.Status,
			&saved.CurrentPeriodEnd, &saved.CreatedAt, &saved.UpdatedAt,
		)
		if err != nil {
			if strings.Contains(err.Error(), "TENANT_NOT_FOUND") {
				return domain.ErrTenantNotFound
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &saved, nil
}
