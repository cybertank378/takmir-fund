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

	// ListTenants returns a paginated list of tenants across the platform (SUPER_ADMIN only).
	ListTenants(ctx context.Context, filter entity.TenantListFilter) (*entity.TenantListResult, error)

	// GetTenantByID returns a single tenant configuration by tenant UUID (enforces RLS via tenantID).
	GetTenantByID(ctx context.Context, tenantID uuid.UUID) (*entity.TenantConfig, error)

	// UpdateTenantStatus updates a tenant's operational status (ACTIVE / SUSPENDED / PENDING).
	UpdateTenantStatus(ctx context.Context, tenantID uuid.UUID, status entity.TenantStatus) (*entity.TenantConfig, error)

	// UpsertMosqueMetadata idempotently syncs master mosque metadata from TakmirDigital into tenant_configs.
	UpsertMosqueMetadata(ctx context.Context, meta entity.MosqueMetadata) (*entity.TenantConfig, error)

	// GetAdoptionStats aggregates non-financial mosque/musholla adoption statistics by region.
	GetAdoptionStats(ctx context.Context) ([]entity.RegionAdoptionStat, error)

	// CreateSubscriptionUpgradeRequest records a tenant's plan upgrade request and writes an outbox event.
	CreateSubscriptionUpgradeRequest(ctx context.Context, req entity.SubscriptionUpgradeRequest, eventPayload []byte) (*entity.SubscriptionUpgradeRequest, error)
}
