//go:build integration

package event_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/ledger-service/internal/adapter/inbound/event"
	"github.com/masjidfin/backend/services/ledger-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
)

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func TestDonationPaidConsumerAutoRecordsJournal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	appDSN := envOrDefault("LEDGER_DB_URL", "postgresql://app_user:app_password@127.0.0.1:6432/ledger_db?sslmode=disable")
	adminDSN := envOrDefault("LEDGER_MIGRATE_URL", "postgresql://saas_admin:REPLACE_PASSWORD@127.0.0.1:6432/ledger_db?sslmode=disable")
	natsURL := envOrDefault("NATS_URL", "nats://127.0.0.1:4222")

	appPool, err := database.NewPool(ctx, database.Config{DSN: appDSN, MaxConns: 4, MinConns: 1})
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
	donationID := uuid.Must(uuid.NewV7())

	t.Cleanup(func() {
		bg := context.Background()
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_lines DISABLE TRIGGER trg_prevent_posted_journal_line_mutation")
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_lines DISABLE TRIGGER trg_enforce_balanced_journal")
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_entries DISABLE TRIGGER trg_prevent_posted_journal_mutation")
		_, _ = adminPool.Exec(bg, "DELETE FROM outbox_events WHERE tenant_id = $1", tenantID)
		_, _ = adminPool.Exec(bg, "DELETE FROM journal_lines WHERE tenant_id = $1", tenantID)
		_, _ = adminPool.Exec(bg, "DELETE FROM journal_entries WHERE tenant_id = $1", tenantID)
		_, _ = adminPool.Exec(bg, "DELETE FROM accounts WHERE tenant_id = $1", tenantID)
		_, _ = adminPool.Exec(bg, "DELETE FROM funds WHERE tenant_id = $1", tenantID)
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_entries ENABLE TRIGGER trg_prevent_posted_journal_mutation")
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_lines ENABLE TRIGGER trg_enforce_balanced_journal")
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_lines ENABLE TRIGGER trg_prevent_posted_journal_line_mutation")
	})

	repo := postgres.NewLedgerRepository(database.NewTxManagerFromPool(appPool))
	uc := usecase.NewLedgerUseCase(repo, nil)

	if err := uc.SeedDefaultISAK35(ctx, tenantID); err != nil {
		t.Fatalf("SeedDefaultISAK35: %v", err)
	}

	scopedCtx := tenantctx.WithTenantID(ctx, tenantID)
	funds, err := uc.ListFunds(scopedCtx)
	if err != nil {
		t.Fatalf("ListFunds: %v", err)
	}
	var pmbFundID uuid.UUID
	for _, f := range funds {
		if f.Code == "PMB" {
			pmbFundID = f.ID
			break
		}
	}

	natsClient, err := messaging.Connect(ctx, messaging.Config{URL: natsURL, Name: "ledger-donation-test"}, slog.Default())
	if err != nil {
		t.Fatalf("connect NATS: %v", err)
	}
	defer natsClient.Close()
	if _, err := natsClient.EnsureDefaultStream(ctx); err != nil {
		t.Fatalf("EnsureDefaultStream: %v", err)
	}

	consumer := event.NewDonationPaidConsumer(uc, slog.Default())
	subject := "masjidfin.donation.paid.test." + uuid.NewString()[24:]
	durable := "ledger-don-test-" + uuid.NewString()[24:]

	done := make(chan struct{}, 1)
	cc, err := natsClient.Consume(ctx, messaging.ConsumerConfig{
		StreamName:    messaging.DefaultStreamName,
		DurableName:   durable,
		FilterSubject: subject,
	}, func(ctx context.Context, msg jetstream.Msg) error {
		if err := consumer.HandleMessage(ctx, msg); err != nil {
			return err
		}
		select {
		case done <- struct{}{}:
		default:
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Consume: %v", err)
	}
	defer cc.Stop()
	t.Cleanup(func() {
		_ = natsClient.JetStream().DeleteConsumer(context.Background(), messaging.DefaultStreamName, durable)
	})

	payload, _ := json.Marshal(map[string]any{
		"donation_id":    donationID.String(),
		"tenant_id":      tenantID.String(),
		"fund_id":        pmbFundID.String(),
		"campaign_title": "Renovasi Kubah",
		"donor_name":     "Hamba Allah",
		"amount":         750_000,
		"payment_method": "QRIS",
		"paid_at":        time.Now().UTC().Format(time.RFC3339),
	})
	if err := natsClient.Publish(ctx, subject, payload, donationID.String()); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	select {
	case <-done:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for DonationPaidConsumer")
	}

	journals, err := uc.ListJournals(scopedCtx, 10, 0)
	if err != nil || len(journals) != 1 {
		t.Fatalf("journals = %d (err=%v), want 1", len(journals), err)
	}
	if journals[0].SourceType != entity.SourceDonation || journals[0].Status != entity.StatusPosted || journals[0].IdempotencyKey != "donation:"+donationID.String() {
		t.Fatalf("unexpected auto-recorded journal: %+v", journals[0])
	}
}
