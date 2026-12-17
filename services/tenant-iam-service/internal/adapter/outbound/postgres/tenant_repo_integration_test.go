//go:build integration

package postgres_test

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/tenantctx"
	grpcadapter "github.com/masjidfin/backend/services/tenant-iam-service/internal/adapter/inbound/grpc"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func TestTenantIAMRLSIsolationAndGRPC(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	appDSN := envOrDefault(
		"TENANT_IAM_DB_URL",
		"postgresql://app_user:app_password@127.0.0.1:6432/tenant_iam_db?sslmode=disable",
	)
	adminDSN := envOrDefault(
		"TENANT_IAM_MIGRATE_URL",
		"postgresql://saas_admin:REPLACE_PASSWORD@127.0.0.1:6432/tenant_iam_db?sslmode=disable",
	)

	appPool, err := database.NewPool(ctx, database.Config{DSN: appDSN, MaxConns: 4, MinConns: 1})
	if err != nil {
		t.Fatalf("connect app_user pool: %v", err)
	}
	defer appPool.Close()

	adminPool, err := database.NewPool(ctx, database.Config{DSN: adminDSN, MaxConns: 2, MinConns: 1})
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()

	tenantA := uuid.Must(uuid.NewV7())
	tenantB := uuid.Must(uuid.NewV7())
	ownerA := uuid.Must(uuid.NewV7())
	treasurerA := uuid.Must(uuid.NewV7())
	ownerB := uuid.Must(uuid.NewV7())

	t.Cleanup(func() {
		bg := context.Background()
		_, _ = adminPool.Exec(bg, "DELETE FROM outbox_events WHERE tenant_id = ANY($1)", []uuid.UUID{tenantA, tenantB})
		_, _ = adminPool.Exec(bg, "DELETE FROM tenant_configs WHERE tenant_id = ANY($1)", []uuid.UUID{tenantA, tenantB})
	})

	repo := postgres.NewTenantRepository(database.NewTxManagerFromPool(appPool))
	uc := usecase.NewTenantUseCase(repo)

	ctxA := tenantctx.WithRole(tenantctx.WithUserID(tenantctx.WithTenantID(ctx, tenantA), ownerA), tenantctx.RolePengurusMasjid)
	ctxB := tenantctx.WithRole(tenantctx.WithUserID(tenantctx.WithTenantID(ctx, tenantB), ownerB), tenantctx.RolePengurusMasjid)

	// 1. Activate Tenant A & Tenant B.
	thresholdA := int64(2_500_000)
	cfgA, err := uc.ActivateTenant(ctxA, usecase.ActivateTenantInput{
		Slug:              "masjid-a-" + tenantA.String()[:8],
		ApprovalThreshold: &thresholdA,
	})
	if err != nil {
		t.Fatalf("ActivateTenant A: %v", err)
	}
	if cfgA.ApprovalThreshold != thresholdA {
		t.Fatalf("cfgA.ApprovalThreshold = %d, want %d", cfgA.ApprovalThreshold, thresholdA)
	}

	if _, err := uc.ActivateTenant(ctxB, usecase.ActivateTenantInput{
		Slug: "masjid-b-" + tenantB.String()[:8],
	}); err != nil {
		t.Fatalf("ActivateTenant B: %v", err)
	}

	// 2. Add Treasurer to Tenant A.
	if _, err := uc.UpsertMember(ctxA, usecase.UpsertMemberInput{
		UserID:      treasurerA,
		FinanceRole: entity.FinanceRoleTreasurer,
	}); err != nil {
		t.Fatalf("UpsertMember treasurerA: %v", err)
	}

	// 3. Verify Outbox Event was written for Tenant A.
	var outboxCount int
	if err := adminPool.QueryRow(ctx, "SELECT COUNT(*) FROM outbox_events WHERE tenant_id = $1 AND event_type = $2", tenantA, usecase.EventTenantCreated).Scan(&outboxCount); err != nil {
		t.Fatalf("query outbox_events: %v", err)
	}
	if outboxCount != 1 {
		t.Fatalf("outbox_events count for tenantA = %d, want 1", outboxCount)
	}

	// 4. Verify RLS Isolation: Tenant A ONLY sees Tenant A's members (2) and cannot see ownerB.
	membersA, err := uc.ListMembers(ctxA)
	if err != nil {
		t.Fatalf("ListMembers A: %v", err)
	}
	if len(membersA) != 2 {
		t.Fatalf("Tenant A sees %d members, want 2", len(membersA))
	}
	if _, err := repo.GetMember(ctxA, ownerB); err != domain.ErrMemberNotFound {
		t.Fatalf("Tenant A GetMember(ownerB) = %v, want ErrMemberNotFound", err)
	}

	// Tenant B ONLY sees Tenant B's own member (1) and its own config.
	membersB, err := uc.ListMembers(ctxB)
	if err != nil {
		t.Fatalf("ListMembers B: %v", err)
	}
	if len(membersB) != 1 || membersB[0].UserID != ownerB {
		t.Fatalf("Tenant B members = %+v, want only ownerB", membersB)
	}

	// 4b. Explicit cross-tenant RLS checks on subscriptions and cross-tenant UPDATE/DELETE (0 rows affected).
	txMgr := database.NewTxManagerFromPool(appPool)
	if err := txMgr.WithTenantTx(ctxA, func(ctx context.Context, tx pgx.Tx) error {
		var subCount int
		if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM subscriptions").Scan(&subCount); err != nil {
			return err
		}
		if subCount != 1 {
			t.Fatalf("Tenant A sees %d subscriptions, want 1", subCount)
		}
		tagSub, err := tx.Exec(ctx, "UPDATE subscriptions SET plan_code = 'PRO' WHERE tenant_id = $1", tenantB)
		if err != nil {
			return err
		}
		if tagSub.RowsAffected() != 0 {
			t.Fatalf("Tenant A updated %d subscriptions of Tenant B, want 0", tagSub.RowsAffected())
		}
		tagMem, err := tx.Exec(ctx, "DELETE FROM tenant_finance_roles WHERE user_id = $1", ownerB)
		if err != nil {
			return err
		}
		if tagMem.RowsAffected() != 0 {
			t.Fatalf("Tenant A deleted %d finance roles of Tenant B, want 0", tagMem.RowsAffected())
		}
		return nil
	}); err != nil {
		t.Fatalf("cross-tenant subscriptions/members RLS check: %v", err)
	}

	// 5. Verify gRPC TenantService (GetTenantConfig & VerifyMembership).
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen gRPC: %v", err)
	}
	srv := grpc.NewServer()
	grpcadapter.RegisterTenantServiceServer(srv, grpcadapter.NewServer(uc))
	go func() { _ = srv.Serve(lis) }()
	defer srv.GracefulStop()

	conn, err := grpc.NewClient(
		lis.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.CallContentSubtype(grpcadapter.JSONCodecName)),
	)
	if err != nil {
		t.Fatalf("dial gRPC: %v", err)
	}
	defer conn.Close()

	var grpcCfg grpcadapter.TenantConfigResponse
	if err := conn.Invoke(ctx, "/"+grpcadapter.ServiceName+"/GetTenantConfig", &grpcadapter.GetTenantConfigRequest{
		TenantID: tenantA.String(),
	}, &grpcCfg); err != nil {
		t.Fatalf("gRPC GetTenantConfig: %v", err)
	}
	if grpcCfg.ApprovalThreshold != thresholdA || grpcCfg.Status != "ACTIVE" {
		t.Fatalf("unexpected gRPC config: %+v", grpcCfg)
	}

	var grpcMember grpcadapter.VerifyMembershipResponse
	if err := conn.Invoke(ctx, "/"+grpcadapter.ServiceName+"/VerifyMembership", &grpcadapter.VerifyMembershipRequest{
		TenantID: tenantA.String(),
		UserID:   treasurerA.String(),
	}, &grpcMember); err != nil {
		t.Fatalf("gRPC VerifyMembership: %v", err)
	}
	if !grpcMember.IsMember || !grpcMember.IsActive || grpcMember.FinanceRole != "TREASURER" {
		t.Fatalf("unexpected gRPC VerifyMembership: %+v", grpcMember)
	}
}
