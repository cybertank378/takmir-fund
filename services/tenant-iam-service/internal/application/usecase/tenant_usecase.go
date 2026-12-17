package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/port"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

const (
	// DefaultApprovalThreshold is Rp 1.000.000 (stored as integer Rupiah).
	DefaultApprovalThreshold int64 = 1_000_000
	// DefaultTimezone is Asia/Jakarta (WIB).
	DefaultTimezone = "Asia/Jakarta"
	// EventTenantCreated is published via Transactional Outbox to trigger ledger COA auto-seeding.
	EventTenantCreated = "masjidfin.tenant.created"
)

// ActivateTenantInput holds parameters for onboarding an existing TakmirDigital mosque into TakmirFund.
type ActivateTenantInput struct {
	Slug                      string
	Timezone                  string
	ApprovalThreshold         *int64
	PublicTransparencyEnabled *bool
}

// UpdateTenantConfigInput holds mutable tenant configuration fields.
type UpdateTenantConfigInput struct {
	Timezone                  *string
	ApprovalThreshold         *int64
	PublicTransparencyEnabled *bool
	CustomDomain              *string
}

// UpsertMemberInput holds parameters for assigning a finance role to a user within the tenant.
type UpsertMemberInput struct {
	UserID      uuid.UUID
	FinanceRole entity.FinanceRole
	IsActive    *bool
}

// MembershipVerification represents the result of VerifyMembership (used by gRPC TenantService).
type MembershipVerification struct {
	IsMember    bool
	IsActive    bool
	FinanceRole entity.FinanceRole
}

// TenantUseCase orchestrates tenant financial configuration and RBAC membership operations.
type TenantUseCase struct {
	repo port.TenantRepository
}

// NewTenantUseCase constructs a TenantUseCase.
func NewTenantUseCase(repo port.TenantRepository) *TenantUseCase {
	return &TenantUseCase{repo: repo}
}

// ActivateTenant onboards the mosque (from tenantctx) into TakmirFund, makes the activating user
// the initial OWNER, creates a FREE subscription, and writes `masjidfin.tenant.created` to outbox_events.
func (uc *TenantUseCase) ActivateTenant(ctx context.Context, in ActivateTenantInput) (*entity.TenantConfig, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return nil, domain.ErrMissingTenantID
	}
	userID, ok := tenantctx.UserID(ctx)
	if !ok {
		return nil, domain.ErrMissingUserID
	}

	slug, err := entity.NormalizeAndValidateSlug(in.Slug)
	if err != nil {
		return nil, err
	}

	tz := in.Timezone
	if tz == "" {
		tz = DefaultTimezone
	}

	threshold := DefaultApprovalThreshold
	if in.ApprovalThreshold != nil {
		if *in.ApprovalThreshold < 0 {
			return nil, domain.ErrInvalidThreshold
		}
		threshold = *in.ApprovalThreshold
	}

	publicTransparency := true
	if in.PublicTransparencyEnabled != nil {
		publicTransparency = *in.PublicTransparencyEnabled
	}

	memberID, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate member uuid: %w", err)
	}
	subID, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate subscription uuid: %w", err)
	}

	cfg := entity.TenantConfig{
		TenantID:                  tenantID,
		Slug:                      slug,
		Timezone:                  tz,
		ApprovalThreshold:         threshold,
		PublicTransparencyEnabled: publicTransparency,
		PaymentGatewayConfig:      json.RawMessage(`{}`),
		Status:                    entity.TenantStatusActive,
		ActivatedBy:               userID,
	}

	owner := entity.FinanceMember{
		ID:          memberID,
		TenantID:    tenantID,
		UserID:      userID,
		FinanceRole: entity.FinanceRoleOwner,
		IsActive:    true,
		AssignedBy:  userID,
	}

	sub := entity.Subscription{
		ID:       subID,
		TenantID: tenantID,
		PlanCode: "FREE",
		Status:   "ACTIVE",
	}

	payload, err := json.Marshal(map[string]any{
		"tenant_id":          tenantID.String(),
		"slug":               slug,
		"timezone":           tz,
		"approval_threshold": threshold,
		"activated_by":       userID.String(),
		"activated_at":       time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal tenant.created payload: %w", err)
	}

	return uc.repo.ActivateTenant(ctx, cfg, owner, sub, payload)
}

// GetTenantConfig returns the current tenant's configuration.
func (uc *TenantUseCase) GetTenantConfig(ctx context.Context) (*entity.TenantConfig, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	return uc.repo.GetTenantConfig(ctx)
}

// GetTenantBySlug resolves a public mosque subdomain slug to its tenant configuration.
func (uc *TenantUseCase) GetTenantBySlug(ctx context.Context, rawSlug string) (*entity.TenantConfig, error) {
	slug, err := entity.NormalizeAndValidateSlug(rawSlug)
	if err != nil {
		return nil, err
	}
	return uc.repo.GetTenantBySlug(ctx, slug)
}

// UpdateTenantConfig updates mutable settings for the current tenant.
// Requires finance role OWNER or platform role SUPER_ADMIN.
func (uc *TenantUseCase) UpdateTenantConfig(ctx context.Context, in UpdateTenantConfigInput) (*entity.TenantConfig, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	if err := uc.requireOwnerOrSuperAdmin(ctx); err != nil {
		return nil, err
	}

	current, err := uc.repo.GetTenantConfig(ctx)
	if err != nil {
		return nil, err
	}

	if in.Timezone != nil && *in.Timezone != "" {
		current.Timezone = *in.Timezone
	}
	if in.ApprovalThreshold != nil {
		if *in.ApprovalThreshold < 0 {
			return nil, domain.ErrInvalidThreshold
		}
		current.ApprovalThreshold = *in.ApprovalThreshold
	}
	if in.PublicTransparencyEnabled != nil {
		current.PublicTransparencyEnabled = *in.PublicTransparencyEnabled
	}
	if in.CustomDomain != nil {
		current.CustomDomain = in.CustomDomain
	}

	return uc.repo.UpdateTenantConfig(ctx, *current)
}

// ListMembers returns all finance role assignments for the current tenant.
func (uc *TenantUseCase) ListMembers(ctx context.Context) ([]entity.FinanceMember, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	return uc.repo.ListMembers(ctx)
}

// UpsertMember assigns or updates a user's finance role in the current tenant.
// Requires finance role OWNER or platform role SUPER_ADMIN.
func (uc *TenantUseCase) UpsertMember(ctx context.Context, in UpsertMemberInput) (*entity.FinanceMember, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return nil, domain.ErrMissingTenantID
	}
	actorID, ok := tenantctx.UserID(ctx)
	if !ok {
		return nil, domain.ErrMissingUserID
	}
	if err := uc.requireOwnerOrSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if in.UserID == uuid.Nil {
		return nil, domain.ErrMissingUserID
	}
	if !in.FinanceRole.IsValid() {
		return nil, domain.ErrInvalidFinanceRole
	}

	memberID, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate member uuid: %w", err)
	}
	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}

	return uc.repo.UpsertMember(ctx, entity.FinanceMember{
		ID:          memberID,
		TenantID:    tenantID,
		UserID:      in.UserID,
		FinanceRole: in.FinanceRole,
		IsActive:    isActive,
		AssignedBy:  actorID,
	})
}

// VerifyMembership checks whether userID is an active finance member of tenantID.
func (uc *TenantUseCase) VerifyMembership(ctx context.Context, tenantID, userID uuid.UUID) (*MembershipVerification, error) {
	if tenantID == uuid.Nil {
		return nil, domain.ErrMissingTenantID
	}
	if userID == uuid.Nil {
		return nil, domain.ErrMissingUserID
	}

	scopedCtx := tenantctx.WithTenantID(ctx, tenantID)
	member, err := uc.repo.GetMember(scopedCtx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrMemberNotFound) {
			return &MembershipVerification{IsMember: false, IsActive: false}, nil
		}
		return nil, err
	}

	return &MembershipVerification{
		IsMember:    true,
		IsActive:    member.IsActive,
		FinanceRole: member.FinanceRole,
	}, nil
}

func (uc *TenantUseCase) requireOwnerOrSuperAdmin(ctx context.Context) error {
	if role, ok := tenantctx.Role(ctx); ok && role == tenantctx.RoleSuperAdmin {
		return nil
	}
	userID, ok := tenantctx.UserID(ctx)
	if !ok {
		return domain.ErrMissingUserID
	}
	member, err := uc.repo.GetMember(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrMemberNotFound) {
			return domain.ErrForbiddenRole
		}
		return err
	}
	if !member.IsActive || member.FinanceRole != entity.FinanceRoleOwner {
		return domain.ErrForbiddenRole
	}
	return nil
}
