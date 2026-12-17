package port

import (
	"context"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

// TenantRepository defines persistence operations for tenant_iam_db.
// All implementations MUST enforce PostgreSQL RLS via database.TxManager.WithTenantTx.
type TenantRepository interface {
	// ActivateTenant atomically inserts tenant_configs, initial OWNER in tenant_finance_roles,
	// default FREE subscription, and the `masjidfin.tenant.created` outbox event.
	ActivateTenant(ctx context.Context, cfg entity.TenantConfig, owner entity.FinanceMember, sub entity.Subscription, eventPayload []byte) (*entity.TenantConfig, error)

	// GetTenantConfig returns the configuration for the tenant in ctx.
	GetTenantConfig(ctx context.Context) (*entity.TenantConfig, error)

	// GetTenantBySlug resolves a public mosque slug to its tenant configuration (RLS-safe lookup).
	GetTenantBySlug(ctx context.Context, slug string) (*entity.TenantConfig, error)

	// UpdateTenantConfig updates mutable fields of tenant_configs for the tenant in ctx.
	UpdateTenantConfig(ctx context.Context, cfg entity.TenantConfig) (*entity.TenantConfig, error)

	// ListMembers returns all finance role assignments for the tenant in ctx.
	ListMembers(ctx context.Context) ([]entity.FinanceMember, error)

	// GetMember returns the finance role assignment for a specific user in the tenant in ctx.
	GetMember(ctx context.Context, userID uuid.UUID) (*entity.FinanceMember, error)

	// UpsertMember creates or updates a finance role assignment for a user in the tenant in ctx.
	UpsertMember(ctx context.Context, member entity.FinanceMember) (*entity.FinanceMember, error)
}
