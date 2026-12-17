package messaging_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/messaging"
)

type fakeOutboxStore struct {
	mu        sync.Mutex
	events    []messaging.OutboxEvent
	published map[uuid.UUID]bool
	err       error
}

func (s *fakeOutboxStore) ProcessPending(
	ctx context.Context,
	limit int,
	fn func(ctx context.Context, events []messaging.OutboxEvent) ([]uuid.UUID, error),
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	if s.published == nil {
		s.published = make(map[uuid.UUID]bool)
	}

	pending := make([]messaging.OutboxEvent, 0, limit)
	for _, ev := range s.events {
		if !s.published[ev.ID] {
			pending = append(pending, ev)
			if len(pending) >= limit {
				break
			}
		}
	}
	if len(pending) == 0 {
		return nil
	}

	ids, err := fn(ctx, pending)
	for _, id := range ids {
		s.published[id] = true
	}
	return err
}

type publishedRecord struct {
	subject string
	payload []byte
	msgID   string
}

type fakePublisher struct {
	mu        sync.Mutex
	records   []publishedRecord
	failOnSub string
}

func (p *fakePublisher) Publish(_ context.Context, subject string, payload []byte, msgID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failOnSub != "" && subject == p.failOnSub {
		return errors.New("simulated nats publish failure")
	}
	p.records = append(p.records, publishedRecord{
		subject: subject,
		payload: append([]byte(nil), payload...),
		msgID:   msgID,
	})
	return nil
}

func TestInsertOutboxEventValidation(t *testing.T) {
	_, err := messaging.InsertOutboxEvent(context.Background(), nil, messaging.OutboxEvent{})
	if err == nil {
		t.Fatal("expected error for nil pgx.Tx, got nil")
	}
}

func TestOutboxRelayProcessBatch(t *testing.T) {
	ev1ID := uuid.Must(uuid.NewV7())
	ev2ID := uuid.Must(uuid.NewV7())
	ev3ID := uuid.Must(uuid.NewV7())
	tenantID := uuid.Must(uuid.NewV7())
	aggID := uuid.Must(uuid.NewV7())

	store := &fakeOutboxStore{
		events: []messaging.OutboxEvent{
			{
				ID:            ev1ID,
				TenantID:      tenantID,
				AggregateType: "donation",
				AggregateID:   aggID,
				EventType:     "masjidfin.donation.paid",
				Payload:       []byte(`{"amount":50000}`),
			},
			{
				ID:            ev2ID,
				TenantID:      tenantID,
				AggregateType: "journal",
				AggregateID:   aggID,
				EventType:     "masjidfin.ledger.journal_posted",
				Payload:       []byte(`{"journal_id":"j-1"}`),
			},
			{
				ID:            ev3ID,
				TenantID:      tenantID,
				AggregateType: "journal",
				AggregateID:   aggID,
				EventType:     "masjidfin.fail.subject",
				Payload:       []byte(`{}`),
			},
		},
	}
	pub := &fakePublisher{failOnSub: "masjidfin.fail.subject"}

	var logBuf bytes.Buffer
	relay, err := messaging.NewOutboxRelayWithStore(store, pub, messaging.OutboxRelayConfig{
		PollInterval: 50 * time.Millisecond,
		BatchSize:    10,
	}, logger.New(&logBuf, slog.LevelDebug))
	if err != nil {
		t.Fatalf("NewOutboxRelayWithStore: %v", err)
	}

	count, err := relay.ProcessBatch(context.Background())
	if err != nil {
		t.Fatalf("ProcessBatch error: %v", err)
	}
	if count != 2 {
		t.Fatalf("published count = %d, want 2", count)
	}
	if len(pub.records) != 2 {
		t.Fatalf("publisher records = %d, want 2", len(pub.records))
	}
	if pub.records[0].msgID != ev1ID.String() {
		t.Errorf("record[0].msgID = %q, want %q", pub.records[0].msgID, ev1ID.String())
	}
	if !store.published[ev1ID] || !store.published[ev2ID] {
		t.Errorf("expected ev1 and ev2 to be marked published")
	}
	if store.published[ev3ID] {
		t.Errorf("expected failed event ev3 to remain unpublished for retry")
	}
}

func TestOutboxRelayRunStopsOnCancel(t *testing.T) {
	store := &fakeOutboxStore{}
	pub := &fakePublisher{}

	relay, err := messaging.NewOutboxRelayWithStore(store, pub, messaging.OutboxRelayConfig{
		PollInterval: 10 * time.Millisecond,
	}, slog.Default())
	if err != nil {
		t.Fatalf("NewOutboxRelayWithStore: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer cancel()

	if err := relay.Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run() error = %v, want context.DeadlineExceeded", err)
	}
}
