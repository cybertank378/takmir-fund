//go:build integration

package messaging_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/pkg/tenantctx"
)

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func TestNATSJetStreamPublishConsumeAndNakRetry(t *testing.T) {
	natsURL := envOrDefault("NATS_URL", "nats://127.0.0.1:4222")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	client, err := messaging.Connect(ctx, messaging.Config{
		URL:  natsURL,
		Name: "pkg-messaging-integration-test",
	}, slog.Default())
	if err != nil {
		t.Fatalf("Connect NATS: %v", err)
	}
	defer client.Close()

	if _, err := client.EnsureDefaultStream(ctx); err != nil {
		t.Fatalf("EnsureDefaultStream: %v", err)
	}

	suffix := uuid.NewString()[:8]
	subject := "masjidfin.test." + suffix
	durable := "test-consumer-" + suffix

	var attempts atomic.Int32
	received := make(chan []byte, 1)

	cc, err := client.Consume(ctx, messaging.ConsumerConfig{
		StreamName:    messaging.DefaultStreamName,
		DurableName:   durable,
		FilterSubject: subject,
		MaxDeliver:    3,
		NakDelay:      100 * time.Millisecond,
	}, func(_ context.Context, msg jetstream.Msg) error {
		if attempts.Add(1) == 1 {
			return errors.New("transient failure to verify Nak retry")
		}
		received <- append([]byte(nil), msg.Data()...)
		return nil
	})
	if err != nil {
		t.Fatalf("Consume: %v", err)
	}
	defer cc.Stop()
	t.Cleanup(func() {
		_ = client.JetStream().DeleteConsumer(context.Background(), messaging.DefaultStreamName, durable)
	})

	want := []byte(`{"event":"donation.paid","amount":100000}`)
	msgID := "test-dedup-" + suffix

	// Publish twice with identical msgID to verify Nats-Msg-Id deduplication.
	if err := client.Publish(ctx, subject, want, msgID); err != nil {
		t.Fatalf("Publish #1: %v", err)
	}
	if err := client.Publish(ctx, subject, want, msgID); err != nil {
		t.Fatalf("Publish #2 (duplicate msgID): %v", err)
	}

	select {
	case got := <-received:
		if string(got) != string(want) {
			t.Fatalf("received payload = %q, want %q", string(got), string(want))
		}
	case <-ctx.Done():
		t.Fatalf("timed out waiting for NATS JetStream message: %v", ctx.Err())
	}

	if attempts.Load() != 2 {
		t.Fatalf("expected 2 delivery attempts (1 Nak + 1 Ack), got %d", attempts.Load())
	}
}

func TestPostgresOutboxRelayEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	adminDSN := envOrDefault(
		"LEDGER_MIGRATE_URL",
		"postgresql://saas_admin:REPLACE_PASSWORD@127.0.0.1:6432/ledger_db?sslmode=disable",
	)
	natsURL := envOrDefault("NATS_URL", "nats://127.0.0.1:4222")

	pool, err := database.NewPool(ctx, database.Config{DSN: adminDSN, MaxConns: 4, MinConns: 1})
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	defer pool.Close()

	// Ensure outbox_events table exists (do NOT drop it in cleanup since ledger-service owns it).
	const createTableSQL = `
		CREATE TABLE IF NOT EXISTS outbox_events (
			id UUID PRIMARY KEY,
			tenant_id UUID NOT NULL,
			aggregate_type VARCHAR(64) NOT NULL,
			aggregate_id UUID NOT NULL,
			event_type VARCHAR(128) NOT NULL,
			payload JSONB NOT NULL,
			published_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`
	if _, err := pool.Exec(ctx, createTableSQL); err != nil {
		t.Fatalf("create outbox_events: %v", err)
	}

	client, err := messaging.Connect(ctx, messaging.Config{
		URL:  natsURL,
		Name: "outbox-e2e-test",
	}, slog.Default())
	if err != nil {
		t.Fatalf("connect nats: %v", err)
	}
	defer client.Close()

	if _, err := client.EnsureDefaultStream(ctx); err != nil {
		t.Fatalf("EnsureDefaultStream: %v", err)
	}

	suffix := uuid.NewString()[:8]
	subject := "masjidfin.outbox.e2e." + suffix
	durable := "outbox-e2e-" + suffix

	received := make(chan []byte, 1)
	cc, err := client.Consume(ctx, messaging.ConsumerConfig{
		StreamName:    messaging.DefaultStreamName,
		DurableName:   durable,
		FilterSubject: subject,
	}, func(_ context.Context, msg jetstream.Msg) error {
		received <- append([]byte(nil), msg.Data()...)
		return nil
	})
	if err != nil {
		t.Fatalf("Consume: %v", err)
	}
	defer cc.Stop()
	t.Cleanup(func() {
		_ = client.JetStream().DeleteConsumer(context.Background(), messaging.DefaultStreamName, durable)
	})

	// Insert outbox event inside a tenant transaction.
	txMgr := database.NewTxManagerFromPool(pool)
	tenantID := uuid.Must(uuid.NewV7())
	aggID := uuid.Must(uuid.NewV7())
	tenantCtx := tenantctx.WithTenantID(ctx, tenantID)
	payload := []byte(`{"journal_id":"jrn-001","amount":250000}`)

	var eventID uuid.UUID
	if err := txMgr.WithTenantTx(tenantCtx, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		eventID, err = messaging.InsertOutboxEvent(ctx, tx, messaging.OutboxEvent{
			TenantID:      tenantID,
			AggregateType: "journal_entry",
			AggregateID:   aggID,
			EventType:     subject,
			Payload:       payload,
		})
		return err
	}); err != nil {
		t.Fatalf("InsertOutboxEvent: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM outbox_events WHERE id = $1", eventID)
	})

	relay, err := messaging.NewOutboxRelay(pool, client, messaging.OutboxRelayConfig{
		BatchSize: 50,
	}, slog.Default())
	if err != nil {
		t.Fatalf("NewOutboxRelay: %v", err)
	}

	published, err := relay.ProcessBatch(ctx)
	if err != nil {
		t.Fatalf("ProcessBatch: %v", err)
	}
	if published < 1 {
		t.Fatalf("published = %d, want >= 1", published)
	}

	// Verify NATS received the message (PostgreSQL JSONB may normalize key order/whitespace).
	select {
	case got := <-received:
		var parsed struct {
			JournalID string `json:"journal_id"`
			Amount    int64  `json:"amount"`
		}
		if err := json.Unmarshal(got, &parsed); err != nil {
			t.Fatalf("unmarshal relayed payload %q: %v", string(got), err)
		}
		if parsed.JournalID != "jrn-001" || parsed.Amount != 250000 {
			t.Fatalf("received payload = %+v, want {JournalID:jrn-001 Amount:250000}", parsed)
		}
	case <-ctx.Done():
		t.Fatalf("timed out waiting for relayed outbox message: %v", ctx.Err())
	}

	// Verify published_at was updated in PostgreSQL.
	var publishedAt *time.Time
	if err := pool.QueryRow(ctx, "SELECT published_at FROM outbox_events WHERE id = $1", eventID).Scan(&publishedAt); err != nil {
		t.Fatalf("query published_at: %v", err)
	}
	if publishedAt == nil {
		t.Fatalf("expected published_at to be set for event %s, got nil", eventID)
	}
}
