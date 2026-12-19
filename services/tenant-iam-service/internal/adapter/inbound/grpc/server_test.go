package grpc_test

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/masjidfin/backend/pkg/tenantctx"
	grpcadapter "github.com/masjidfin/backend/services/tenant-iam-service/internal/adapter/inbound/grpc"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

type stubRepo struct {
	configs map[uuid.UUID]entity.TenantConfig
	members map[uuid.UUID]map[uuid.UUID]entity.FinanceMember
}

func (r *stubRepo) ActivateTenant(_ context.Context, cfg entity.TenantConfig, _ entity.FinanceMember, _ entity.Subscription, _ []byte) (*entity.TenantConfig, error) {
	return &cfg, nil
}
func (r *stubRepo) GetTenantConfig(ctx context.Context) (*entity.TenantConfig, error) {
	tid, _ := tenantctx.TenantID(ctx)
	cfg, ok := r.configs[tid]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	return &cfg, nil
}
func (r *stubRepo) GetTenantBySlug(_ context.Context, slug string) (*entity.TenantConfig, error) {
	for _, cfg := range r.configs {
		if cfg.Slug == slug {
			cp := cfg
			return &cp, nil
		}
	}
	return nil, domain.ErrTenantNotFound
}
func (r *stubRepo) GetTenantByCustomDomain(_ context.Context, customDomain string) (*entity.TenantConfig, error) {
	for _, cfg := range r.configs {
		if cfg.CustomDomain != nil && strings.EqualFold(*cfg.CustomDomain, customDomain) && cfg.CustomDomainStatus == string(entity.CustomDomainVerified) {
			cp := cfg
			return &cp, nil
		}
	}
	return nil, domain.ErrDomainNotVerified
}
func (r *stubRepo) UpdateCustomDomainState(_ context.Context, tenantID uuid.UUID, customDomain *string, status string, verifyToken *string, verifiedAt *time.Time) (*entity.TenantConfig, error) {
	cfg, ok := r.configs[tenantID]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	cfg.CustomDomain = customDomain
	cfg.CustomDomainStatus = status
	cfg.CustomDomainVerifyToken = verifyToken
	cfg.CustomDomainVerifiedAt = verifiedAt
	r.configs[tenantID] = cfg
	return &cfg, nil
}
func (r *stubRepo) UpdateTenantConfig(_ context.Context, cfg entity.TenantConfig) (*entity.TenantConfig, error) {
	return &cfg, nil
}
func (r *stubRepo) ListMembers(_ context.Context) ([]entity.FinanceMember, error) { return nil, nil }
func (r *stubRepo) GetMember(ctx context.Context, userID uuid.UUID) (*entity.FinanceMember, error) {
	tid, _ := tenantctx.TenantID(ctx)
	m, ok := r.members[tid][userID]
	if !ok {
		return nil, domain.ErrMemberNotFound
	}
	return &m, nil
}
func (r *stubRepo) UpsertMember(_ context.Context, m entity.FinanceMember) (*entity.FinanceMember, error) {
	return &m, nil
}
func (r *stubRepo) ListTenants(_ context.Context, _ entity.TenantListFilter) (*entity.TenantListResult, error) {
	return &entity.TenantListResult{}, nil
}
func (r *stubRepo) GetTenantByID(_ context.Context, id uuid.UUID) (*entity.TenantConfig, error) {
	cfg, ok := r.configs[id]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	return &cfg, nil
}
func (r *stubRepo) UpdateTenantStatus(_ context.Context, id uuid.UUID, st entity.TenantStatus) (*entity.TenantConfig, error) {
	cfg, ok := r.configs[id]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	cfg.Status = st
	r.configs[id] = cfg
	return &cfg, nil
}
func (r *stubRepo) UpsertMosqueMetadata(_ context.Context, meta entity.MosqueMetadata) (*entity.TenantConfig, error) {
	cfg := entity.TenantConfig{TenantID: meta.TenantID, Slug: meta.Slug, MosqueName: meta.MosqueName, Status: entity.TenantStatusPending}
	r.configs[meta.TenantID] = cfg
	return &cfg, nil
}
func (r *stubRepo) GetAdoptionStats(_ context.Context) ([]entity.RegionAdoptionStat, error) {
	return []entity.RegionAdoptionStat{}, nil
}
func (r *stubRepo) CreateSubscriptionUpgradeRequest(_ context.Context, req entity.SubscriptionUpgradeRequest, _ []byte) (*entity.SubscriptionUpgradeRequest, error) {
	return &req, nil
}
func (r *stubRepo) ListMySubscriptionUpgrades(_ context.Context) ([]entity.SubscriptionUpgradeRequest, error) {
	return nil, nil
}
func (r *stubRepo) ListSubscriptionUpgrades(_ context.Context, _ string, _, _ int) (*entity.SubscriptionUpgradeListResult, error) {
	return &entity.SubscriptionUpgradeListResult{}, nil
}
func (r *stubRepo) ReviewSubscriptionUpgrade(_ context.Context, _ uuid.UUID, _ string, _ uuid.UUID, _ string) (*entity.SubscriptionUpgradeRequest, error) {
	return nil, domain.ErrUpgradeRequestNotFound
}
func (r *stubRepo) UpsertTenantSubscription(_ context.Context, sub entity.Subscription) (*entity.Subscription, error) {
	cfg, ok := r.configs[sub.TenantID]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	cfg.PlanCode = sub.PlanCode
	cfg.SubscriptionStatus = sub.Status
	r.configs[sub.TenantID] = cfg
	return &sub, nil
}

func TestTenantServiceGRPCBufconn(t *testing.T) {
	tenantID := uuid.Must(uuid.NewV7())
	userID := uuid.Must(uuid.NewV7())

	repo := &stubRepo{
		configs: map[uuid.UUID]entity.TenantConfig{
			tenantID: {
				TenantID:                  tenantID,
				Slug:                      "masjid-al-ikhlas",
				Timezone:                  "Asia/Jakarta",
				ApprovalThreshold:         2_000_000,
				PublicTransparencyEnabled: true,
				PaymentGatewayConfig:      json.RawMessage(`{"provider":"xendit"}`),
				Status:                    entity.TenantStatusActive,
				PlanCode:                  "PRO",
				SubscriptionStatus:        "ACTIVE",
			},
		},
		members: map[uuid.UUID]map[uuid.UUID]entity.FinanceMember{
			tenantID: {
				userID: {
					TenantID:    tenantID,
					UserID:      userID,
					FinanceRole: entity.FinanceRoleOwner,
					IsActive:    true,
				},
			},
		},
	}

	uc := usecase.NewTenantUseCase(repo)
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	grpcadapter.RegisterTenantServiceServer(srv, grpcadapter.NewServer(uc))
	go func() { _ = srv.Serve(lis) }()
	defer srv.GracefulStop()

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.CallContentSubtype(grpcadapter.JSONCodecName)),
	)
	if err != nil {
		t.Fatalf("dial bufconn: %v", err)
	}
	defer conn.Close()

	ctx := context.Background()

	t.Run("GetTenantConfig success", func(t *testing.T) {
		var resp grpcadapter.TenantConfigResponse
		if err := conn.Invoke(ctx, "/"+grpcadapter.ServiceName+"/GetTenantConfig", &grpcadapter.GetTenantConfigRequest{
			TenantID: tenantID.String(),
		}, &resp); err != nil {
			t.Fatalf("GetTenantConfig: %v", err)
		}
		if resp.Slug != "masjid-al-ikhlas" || resp.ApprovalThreshold != 2_000_000 || !resp.PublicTransparencyEnabled {
			t.Fatalf("unexpected response: %+v", resp)
		}
	})

	t.Run("GetTenantConfig invalid UUID returns InvalidArgument", func(t *testing.T) {
		var resp grpcadapter.TenantConfigResponse
		err := conn.Invoke(ctx, "/"+grpcadapter.ServiceName+"/GetTenantConfig", &grpcadapter.GetTenantConfigRequest{
			TenantID: "not-a-uuid",
		}, &resp)
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("code = %v, want InvalidArgument", status.Code(err))
		}
	})

	t.Run("GetTenantConfig unknown tenant returns NotFound", func(t *testing.T) {
		var resp grpcadapter.TenantConfigResponse
		err := conn.Invoke(ctx, "/"+grpcadapter.ServiceName+"/GetTenantConfig", &grpcadapter.GetTenantConfigRequest{
			TenantID: uuid.Must(uuid.NewV7()).String(),
		}, &resp)
		if status.Code(err) != codes.NotFound {
			t.Fatalf("code = %v, want NotFound", status.Code(err))
		}
	})

	t.Run("GetTenantBySlug success & NotFound", func(t *testing.T) {
		var resp grpcadapter.TenantConfigResponse
		if err := conn.Invoke(ctx, "/"+grpcadapter.ServiceName+"/GetTenantBySlug", &grpcadapter.GetTenantBySlugRequest{
			Slug: "masjid-al-ikhlas",
		}, &resp); err != nil {
			t.Fatalf("GetTenantBySlug: %v", err)
		}
		if resp.TenantID != tenantID.String() {
			t.Fatalf("tenant_id = %q, want %q", resp.TenantID, tenantID.String())
		}

		err := conn.Invoke(ctx, "/"+grpcadapter.ServiceName+"/GetTenantBySlug", &grpcadapter.GetTenantBySlugRequest{
			Slug: "unknown-masjid",
		}, &resp)
		if status.Code(err) != codes.NotFound {
			t.Fatalf("unknown slug code = %v, want NotFound", status.Code(err))
		}
	})

	t.Run("VerifyMembership member, non-member, and invalid UUID", func(t *testing.T) {
		var resp grpcadapter.VerifyMembershipResponse
		if err := conn.Invoke(ctx, "/"+grpcadapter.ServiceName+"/VerifyMembership", &grpcadapter.VerifyMembershipRequest{
			TenantID: tenantID.String(),
			UserID:   userID.String(),
		}, &resp); err != nil {
			t.Fatalf("VerifyMembership: %v", err)
		}
		if !resp.IsMember || !resp.IsActive || resp.FinanceRole != "OWNER" {
			t.Fatalf("unexpected membership: %+v", resp)
		}

		var nonMember grpcadapter.VerifyMembershipResponse
		if err := conn.Invoke(ctx, "/"+grpcadapter.ServiceName+"/VerifyMembership", &grpcadapter.VerifyMembershipRequest{
			TenantID: tenantID.String(),
			UserID:   uuid.Must(uuid.NewV7()).String(),
		}, &nonMember); err != nil {
			t.Fatalf("VerifyMembership non-member: %v", err)
		}
		if nonMember.IsMember {
			t.Fatalf("expected IsMember=false for unknown user")
		}

		err := conn.Invoke(ctx, "/"+grpcadapter.ServiceName+"/VerifyMembership", &grpcadapter.VerifyMembershipRequest{
			TenantID: tenantID.String(),
			UserID:   "bad-uuid",
		}, &resp)
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("invalid user_id code = %v, want InvalidArgument", status.Code(err))
		}
	})
}
