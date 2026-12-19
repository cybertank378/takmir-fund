//go:build integration

package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/donation-service/internal/adapter/outbound/payment"
	"github.com/masjidfin/backend/services/donation-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/donation-service/internal/application/port"
	"github.com/masjidfin/backend/services/donation-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/donation-service/internal/domain"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

type stubTenantClient struct {
	tenants map[string]port.ResolvedTenant
}

func (s stubTenantClient) GetTenantBySlug(_ context.Context, slug string) (port.ResolvedTenant, error) {
	t, ok := s.tenants[slug]
	if !ok {
		return port.ResolvedTenant{}, domain.ErrTenantNotFound
	}
	return t, nil
}

func (s stubTenantClient) GetTenantPlan(_ context.Context, _ uuid.UUID) (port.TenantPlan, error) {
	return port.TenantPlan{PlanCode: "PRO", SubscriptionStatus: "ACTIVE"}, nil
}

func (s stubTenantClient) VerifyMembership(_ context.Context, _, _ uuid.UUID) (port.FinanceMembership, error) {
	return port.FinanceMembership{IsMember: true, IsActive: true, FinanceRole: "OWNER"}, nil
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func TestDonationRLSWebhookReplayAndOutboxRelay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	appDSN := envOrDefault(
		"DONATION_DB_URL",
		"postgresql://app_user:app_password@127.0.0.1:6432/donation_db?sslmode=disable",
	)
	adminDSN := envOrDefault(
		"DONATION_MIGRATE_URL",
		"postgresql://saas_admin:REPLACE_PASSWORD@127.0.0.1:6432/donation_db?sslmode=disable",
	)
	natsURL := envOrDefault("NATS_URL", "nats://127.0.0.1:4222")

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
	userA := uuid.Must(uuid.NewV7())
	fundA := uuid.Must(uuid.NewV7())
	slugA := "masjid-don-a-" + tenantA.String()[24:]

	t.Cleanup(func() {
		bg := context.Background()
		ids := []uuid.UUID{tenantA, tenantB}
		_, _ = adminPool.Exec(bg, "DELETE FROM outbox_events WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM payment_webhook_logs WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM donations WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM campaigns WHERE tenant_id = ANY($1)", ids)
	})

	repo := postgres.NewDonationRepository(database.NewTxManagerFromPool(appPool))
	mockSecret := "test-mock-secret"
	providers := map[entity.PaymentProviderName]payment.Provider{
		entity.ProviderMock: payment.NewMockProvider(mockSecret),
	}
	tc := stubTenantClient{
		tenants: map[string]port.ResolvedTenant{
			slugA: {TenantID: tenantA, Slug: slugA, Status: "ACTIVE"},
		},
	}
	uc := usecase.NewDonationUseCase(repo, tc, providers, entity.ProviderMock)

	ctxA := tenantctx.WithUserID(tenantctx.WithTenantID(ctx, tenantA), userA)
	ctxB := tenantctx.WithUserID(tenantctx.WithTenantID(ctx, tenantB), uuid.Must(uuid.NewV7()))

	// 1. Create Campaign for Tenant A.
	camp, err := uc.CreateCampaign(ctxA, usecase.CreateCampaignInput{
		FundID:       fundA,
		Title:        "Renovasi Tempat Wudhu",
		Slug:         "renovasi-wudhu",
		TargetAmount: 10_000_000,
	})
	if err != nil {
		t.Fatalf("CreateCampaign: %v", err)
	}

	// 2. Cross-tenant RLS isolation: Tenant B MUST see 0 campaigns.
	campsB, err := uc.ListCampaigns(ctxB)
	if err != nil || len(campsB) != 0 {
		t.Fatalf("Tenant B saw %d campaigns (err=%v), want 0", len(campsB), err)
	}

	// 3. Initiate Public Donation (with idempotency check).
	don1, err := uc.InitiatePublicDonation(ctx, usecase.InitiateDonationInput{
		TenantSlug:     slugA,
		IdempotencyKey: "pub-don-1",
		CampaignID:     &camp.ID,
		DonorName:      "Budi Santoso",
		Amount:         500_000,
		PaymentMethod:  "QRIS",
	})
	if err != nil {
		t.Fatalf("InitiatePublicDonation: %v", err)
	}
	donDup, err := uc.InitiatePublicDonation(ctx, usecase.InitiateDonationInput{
		TenantSlug:     slugA,
		IdempotencyKey: "pub-don-1",
		CampaignID:     &camp.ID,
		DonorName:      "Budi Santoso",
		Amount:         500_000,
		PaymentMethod:  "QRIS",
	})
	if err != nil || donDup.ID != don1.ID {
		t.Fatalf("idempotent InitiatePublicDonation returned (%v, %v), want %v", donDup, err, don1.ID)
	}

	// 4. Webhook with invalid signature MUST fail with ErrInvalidSignature.
	webhookBody, _ := json.Marshal(map[string]any{
		"event_id":    "mock-evt-" + uuid.NewString(),
		"external_id": don1.ExternalID,
		"status":      "PAID",
		"admin_fee":   2500,
	})
	if _, err := uc.HandlePaymentWebhook(ctx, entity.ProviderMock, http.Header{"X-Mock-Signature": []string{"wrong"}}, webhookBody); !errors.Is(err, domain.ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature, got %v", err)
	}

	// 5. Valid Webhook PAID updates donation, increments collected_amount, and writes outbox_events.
	goodHeaders := http.Header{}
	goodHeaders.Set("X-Mock-Signature", mockSecret)

	res1, err := uc.HandlePaymentWebhook(ctx, entity.ProviderMock, goodHeaders, webhookBody)
	if err != nil || res1.Duplicate || res1.Status != entity.DonationPaid {
		t.Fatalf("HandlePaymentWebhook #1 = (%+v, %v), want non-duplicate PAID", res1, err)
	}

	// 6. Replay Attack: sending exact same webhook event_id MUST be ignored as duplicate.
	res2, err := uc.HandlePaymentWebhook(ctx, entity.ProviderMock, goodHeaders, webhookBody)
	if err != nil || !res2.Duplicate {
		t.Fatalf("HandlePaymentWebhook replay #2 = (%+v, %v), want Duplicate=true", res2, err)
	}

	updatedCamp, err := repo.GetCampaign(ctxA, camp.ID)
	if err != nil {
		t.Fatalf("GetCampaign: %v", err)
	}
	if updatedCamp.CollectedAmount != 500_000 {
		t.Fatalf("collected_amount = %d, want 500000 (replay must not double count)", updatedCamp.CollectedAmount)
	}

	// 7. OutboxRelay publishes `masjidfin.donation.paid` to real NATS JetStream.
	natsClient, err := messaging.Connect(ctx, messaging.Config{URL: natsURL, Name: "donation-test"}, slog.Default())
	if err != nil {
		t.Fatalf("connect NATS: %v", err)
	}
	defer natsClient.Close()
	if _, err := natsClient.EnsureDefaultStream(ctx); err != nil {
		t.Fatalf("EnsureDefaultStream: %v", err)
	}

	relay, err := messaging.NewOutboxRelay(adminPool, natsClient, messaging.OutboxRelayConfig{BatchSize: 10}, slog.Default())
	if err != nil {
		t.Fatalf("NewOutboxRelay: %v", err)
	}
	published, err := relay.ProcessBatch(ctx)
	if err != nil || published < 1 {
		t.Fatalf("OutboxRelay.ProcessBatch = (%d, %v), want >= 1", published, err)
	}

	// 8. State Machine Guard: EXPIRED donation receiving late PAID webhook MUST fail with ErrInvalidStateTransition
	//    and log processing_status='FAILED' without incrementing collected_amount.
	donExp, err := uc.InitiatePublicDonation(ctx, usecase.InitiateDonationInput{
		TenantSlug:     slugA,
		IdempotencyKey: "pub-don-expired-1",
		CampaignID:     &camp.ID,
		DonorName:      "Late Payer",
		Amount:         300_000,
		PaymentMethod:  "VA_BCA",
	})
	if err != nil {
		t.Fatalf("InitiatePublicDonation expired case: %v", err)
	}
	expireBody, _ := json.Marshal(map[string]any{
		"event_id":    "mock-exp-" + uuid.NewString(),
		"external_id": donExp.ExternalID,
		"status":      "EXPIRED",
	})
	if resExp, err := uc.HandlePaymentWebhook(ctx, entity.ProviderMock, goodHeaders, expireBody); err != nil || resExp.Status != entity.DonationExpired {
		t.Fatalf("expire webhook = (%+v, %v), want EXPIRED", resExp, err)
	}

	latePaidEventID := "mock-late-paid-" + uuid.NewString()
	latePaidBody, _ := json.Marshal(map[string]any{
		"event_id":    latePaidEventID,
		"external_id": donExp.ExternalID,
		"status":      "PAID",
	})
	if _, err := uc.HandlePaymentWebhook(ctx, entity.ProviderMock, goodHeaders, latePaidBody); !errors.Is(err, domain.ErrInvalidStateTransition) {
		t.Fatalf("late PAID on EXPIRED donation = %v, want ErrInvalidStateTransition", err)
	}

	var procStatus string
	if err := adminPool.QueryRow(ctx, "SELECT processing_status FROM payment_webhook_logs WHERE event_id = $1", latePaidEventID).Scan(&procStatus); err != nil {
		t.Fatalf("query webhook_logs processing_status: %v", err)
	}
	if procStatus != "FAILED" {
		t.Fatalf("late payment webhook processing_status = %q, want FAILED", procStatus)
	}

	afterLateCamp, err := repo.GetCampaign(ctxA, camp.ID)
	if err != nil || afterLateCamp.CollectedAmount != 500_000 {
		t.Fatalf("collected_amount after rejected late payment = %d (err=%v), want 500000", afterLateCamp.CollectedAmount, err)
	}
}

func TestConcurrentWebhookRaceCondition(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	appDSN := envOrDefault("DONATION_DB_URL", "postgresql://app_user:app_password@127.0.0.1:6432/donation_db?sslmode=disable")
	adminDSN := envOrDefault("DONATION_MIGRATE_URL", "postgresql://saas_admin:REPLACE_PASSWORD@127.0.0.1:6432/donation_db?sslmode=disable")

	appPool, err := database.NewPool(ctx, database.Config{DSN: appDSN, MaxConns: 10, MinConns: 2})
	if err != nil {
		t.Fatalf("connect app pool: %v", err)
	}
	defer appPool.Close()

	adminPool, err := database.NewPool(ctx, database.Config{DSN: adminDSN, MaxConns: 2, MinConns: 1})
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()

	tenantID := uuid.Must(uuid.NewV7())
	userID := uuid.Must(uuid.NewV7())
	fundID := uuid.Must(uuid.NewV7())
	slug := "masjid-race-" + tenantID.String()[24:]

	t.Cleanup(func() {
		bg := context.Background()
		_, _ = adminPool.Exec(bg, "DELETE FROM outbox_events WHERE tenant_id = $1", tenantID)
		_, _ = adminPool.Exec(bg, "DELETE FROM payment_webhook_logs WHERE tenant_id = $1", tenantID)
		_, _ = adminPool.Exec(bg, "DELETE FROM donations WHERE tenant_id = $1", tenantID)
		_, _ = adminPool.Exec(bg, "DELETE FROM campaigns WHERE tenant_id = $1", tenantID)
	})

	repo := postgres.NewDonationRepository(database.NewTxManagerFromPool(appPool))
	mockSecret := "race-secret"
	uc := usecase.NewDonationUseCase(
		repo,
		stubTenantClient{tenants: map[string]port.ResolvedTenant{slug: {TenantID: tenantID, Slug: slug, Status: "ACTIVE"}}},
		map[entity.PaymentProviderName]payment.Provider{entity.ProviderMock: payment.NewMockProvider(mockSecret)},
		entity.ProviderMock,
	)

	scopedCtx := tenantctx.WithUserID(tenantctx.WithTenantID(ctx, tenantID), userID)
	camp, err := uc.CreateCampaign(scopedCtx, usecase.CreateCampaignInput{
		FundID:       fundID,
		Title:        "Concurrency Test Campaign",
		Slug:         "concurrency-test",
		TargetAmount: 5_000_000,
	})
	if err != nil {
		t.Fatalf("CreateCampaign: %v", err)
	}

	don, err := uc.InitiatePublicDonation(ctx, usecase.InitiateDonationInput{
		TenantSlug:     slug,
		IdempotencyKey: "race-don-1",
		CampaignID:     &camp.ID,
		DonorName:      "Concurrent Donor",
		Amount:         250_000,
		PaymentMethod:  "QRIS",
	})
	if err != nil {
		t.Fatalf("InitiatePublicDonation: %v", err)
	}

	headers := http.Header{}
	headers.Set("X-Mock-Signature", mockSecret)
	body, _ := json.Marshal(map[string]any{
		"event_id":    "race-evt-identical",
		"external_id": don.ExternalID,
		"status":      "PAID",
		"admin_fee":   1750,
	})

	// Fire 5 identical webhooks concurrently!
	const concurrency = 5
	startGate := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startGate
			_, err := uc.HandlePaymentWebhook(ctx, entity.ProviderMock, headers, body)
			if err != nil {
				errCh <- err
			}
		}()
	}
	close(startGate)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent webhook returned error: %v", err)
	}

	// Verify campaign collected_amount incremented EXACTLY ONCE (250,000).
	updatedCamp, err := repo.GetCampaign(scopedCtx, camp.ID)
	if err != nil {
		t.Fatalf("GetCampaign: %v", err)
	}
	if updatedCamp.CollectedAmount != 250_000 {
		t.Fatalf("collected_amount = %d, want 250000 (must increment exactly once)", updatedCamp.CollectedAmount)
	}

	// Verify outbox_events contains EXACTLY 1 record for this donation.
	var outboxCount int
	if err := adminPool.QueryRow(ctx, "SELECT COUNT(*) FROM outbox_events WHERE tenant_id = $1 AND aggregate_id = $2", tenantID, don.ID).Scan(&outboxCount); err != nil {
		t.Fatalf("query outbox_events count: %v", err)
	}
	if outboxCount != 1 {
		t.Fatalf("outbox_events count = %d, want 1", outboxCount)
	}
}
