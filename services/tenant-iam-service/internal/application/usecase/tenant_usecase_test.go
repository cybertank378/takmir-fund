package usecase_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

type memRepo struct {
	configs map[uuid.UUID]entity.TenantConfig
	members map[uuid.UUID]map[uuid.UUID]entity.FinanceMember
	events  [][]byte
}

func newMemRepo() *memRepo {
	return &memRepo{
		configs: make(map[uuid.UUID]entity.TenantConfig),
		members: make(map[uuid.UUID]map[uuid.UUID]entity.FinanceMember),
	}
}

func (r *memRepo) ActivateTenant(ctx context.Context, cfg entity.TenantConfig, owner entity.FinanceMember, _ entity.Subscription, payload []byte) (*entity.TenantConfig, error) {
	if _, exists := r.configs[cfg.TenantID]; exists {
		return nil, domain.ErrTenantAlreadyActive
	}
	r.configs[cfg.TenantID] = cfg
	r.members[cfg.TenantID] = map[uuid.UUID]entity.FinanceMember{owner.UserID: owner}
	r.events = append(r.events, payload)
	cp := cfg
	return &cp, nil
}

func (r *memRepo) GetTenantConfig(ctx context.Context) (*entity.TenantConfig, error) {
	tid, _ := tenantctx.TenantID(ctx)
	cfg, ok := r.configs[tid]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	return &cfg, nil
}

func (r *memRepo) GetTenantBySlug(_ context.Context, slug string) (*entity.TenantConfig, error) {
	for _, cfg := range r.configs {
		if cfg.Slug == slug {
			cp := cfg
			return &cp, nil
		}
	}
	return nil, domain.ErrTenantNotFound
}

func (r *memRepo) UpdateTenantConfig(ctx context.Context, cfg entity.TenantConfig) (*entity.TenantConfig, error) {
	r.configs[cfg.TenantID] = cfg
	cp := cfg
	return &cp, nil
}

func (r *memRepo) ListMembers(ctx context.Context) ([]entity.FinanceMember, error) {
	tid, _ := tenantctx.TenantID(ctx)
	var out []entity.FinanceMember
	for _, m := range r.members[tid] {
		out = append(out, m)
	}
	return out, nil
}

func (r *memRepo) GetMember(ctx context.Context, userID uuid.UUID) (*entity.FinanceMember, error) {
	tid, _ := tenantctx.TenantID(ctx)
	m, ok := r.members[tid][userID]
	if !ok {
		return nil, domain.ErrMemberNotFound
	}
	return &m, nil
}

func (r *memRepo) UpsertMember(ctx context.Context, member entity.FinanceMember) (*entity.FinanceMember, error) {
	if r.members[member.TenantID] == nil {
		r.members[member.TenantID] = make(map[uuid.UUID]entity.FinanceMember)
	}
	r.members[member.TenantID][member.UserID] = member
	cp := member
	return &cp, nil
}

func TestTenantUseCaseLifecycleAndRBAC(t *testing.T) {
	repo := newMemRepo()
	uc := usecase.NewTenantUseCase(repo)

	tenantID := uuid.Must(uuid.NewV7())
	ownerID := uuid.Must(uuid.NewV7())
	treasurerID := uuid.Must(uuid.NewV7())

	ownerCtx := tenantctx.WithRole(tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), ownerID), tenantctx.RolePengurusMasjid)
	treasurerCtx := tenantctx.WithRole(tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), treasurerID), tenantctx.RolePengurusMasjid)

	// Invalid slug rejected.
	if _, err := uc.ActivateTenant(ownerCtx, usecase.ActivateTenantInput{Slug: "ab"}); !errors.Is(err, domain.ErrInvalidSlug) {
		t.Fatalf("expected ErrInvalidSlug, got %v", err)
	}

	// Negative threshold rejected.
	neg := int64(-100)
	if _, err := uc.ActivateTenant(ownerCtx, usecase.ActivateTenantInput{Slug: "masjid-al-ikhlas", ApprovalThreshold: &neg}); !errors.Is(err, domain.ErrInvalidThreshold) {
		t.Fatalf("expected ErrInvalidThreshold, got %v", err)
	}

	// Valid activation creates config, OWNER role, and outbox payload.
	cfg, err := uc.ActivateTenant(ownerCtx, usecase.ActivateTenantInput{Slug: "Masjid-Al-Ikhlas"})
	if err != nil {
		t.Fatalf("ActivateTenant: %v", err)
	}
	if cfg.Slug != "masjid-al-ikhlas" || cfg.ApprovalThreshold != usecase.DefaultApprovalThreshold {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}
	if len(repo.events) != 1 {
		t.Fatalf("expected 1 outbox event payload, got %d", len(repo.events))
	}

	// Owner assigns Treasurer.
	if _, err := uc.UpsertMember(ownerCtx, usecase.UpsertMemberInput{
		UserID:      treasurerID,
		FinanceRole: entity.FinanceRoleTreasurer,
	}); err != nil {
		t.Fatalf("UpsertMember treasurer: %v", err)
	}

	// Treasurer MUST NOT be allowed to update tenant config (OWNER only).
	newThreshold := int64(5_000_000)
	if _, err := uc.UpdateTenantConfig(treasurerCtx, usecase.UpdateTenantConfigInput{ApprovalThreshold: &newThreshold}); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole for treasurer updating config, got %v", err)
	}

	// Owner CAN update approval_threshold.
	updated, err := uc.UpdateTenantConfig(ownerCtx, usecase.UpdateTenantConfigInput{ApprovalThreshold: &newThreshold})
	if err != nil {
		t.Fatalf("UpdateTenantConfig by owner: %v", err)
	}
	if updated.ApprovalThreshold != 5_000_000 {
		t.Fatalf("approval_threshold = %d, want 5000000", updated.ApprovalThreshold)
	}

	// VerifyMembership returns true for treasurer and false for random user.
	res, err := uc.VerifyMembership(context.Background(), tenantID, treasurerID)
	if err != nil || !res.IsMember || !res.IsActive || res.FinanceRole != entity.FinanceRoleTreasurer {
		t.Fatalf("VerifyMembership treasurer = (%+v, %v)", res, err)
	}
	unknown, err := uc.VerifyMembership(context.Background(), tenantID, uuid.Must(uuid.NewV7()))
	if err != nil || unknown.IsMember {
		t.Fatalf("VerifyMembership unknown = (%+v, %v), want IsMember=false", unknown, err)
	}
}
