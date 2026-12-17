package messaging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/masjidfin/backend/pkg/telemetry"
)

// OutboxEvent mirrors the `outbox_events` table schema defined in docs/ERD.md.
type OutboxEvent struct {
	ID            uuid.UUID
	TenantID      uuid.UUID
	AggregateType string
	AggregateID   uuid.UUID
	EventType     string // NATS subject, e.g. "masjidfin.donation.paid"
	Payload       []byte // JSONB payload
	PublishedAt   *time.Time
	CreatedAt     time.Time
}

// InsertOutboxEvent inserts an outbox event within an existing PostgreSQL transaction (pgx.Tx).
// If event.ID is uuid.Nil, a new UUIDv7 is automatically generated.
func InsertOutboxEvent(ctx context.Context, tx pgx.Tx, event OutboxEvent) (uuid.UUID, error) {
	if tx == nil {
		return uuid.Nil, errors.New("messaging: pgx.Tx is required")
	}
	if event.TenantID == uuid.Nil {
		return uuid.Nil, errors.New("messaging: outbox event tenant_id is required")
	}
	if event.AggregateType == "" {
		return uuid.Nil, errors.New("messaging: outbox event aggregate_type is required")
	}
	if event.AggregateID == uuid.Nil {
		return uuid.Nil, errors.New("messaging: outbox event aggregate_id is required")
	}
	if event.EventType == "" {
		return uuid.Nil, errors.New("messaging: outbox event event_type is required")
	}
	if len(event.Payload) == 0 {
		return uuid.Nil, errors.New("messaging: outbox event payload is required")
	}

	if event.ID == uuid.Nil {
		id, err := uuid.NewV7()
		if err != nil {
			return uuid.Nil, fmt.Errorf("messaging: generate outbox event uuid: %w", err)
		}
		event.ID = id
	}

	const query = `
		INSERT INTO outbox_events (id, tenant_id, aggregate_type, aggregate_id, event_type, payload)
		VALUES ($1, $2, $3, $4, $5, $6)
	`
	if _, err := tx.Exec(ctx, query,
		event.ID,
		event.TenantID,
		event.AggregateType,
		event.AggregateID,
		event.EventType,
		event.Payload,
	); err != nil {
		return uuid.Nil, fmt.Errorf("messaging: insert outbox event: %w", err)
	}

	return event.ID, nil
}

// OutboxStore abstracts transactional fetching and marking of pending outbox events.
type OutboxStore interface {
	ProcessPending(ctx context.Context, limit int, fn func(ctx context.Context, events []OutboxEvent) ([]uuid.UUID, error)) error
}

// PGOutboxStore implements OutboxStore against PostgreSQL using SELECT ... FOR UPDATE SKIP LOCKED
// so multiple relay workers can safely poll concurrently without duplicate publishing.
type PGOutboxStore struct {
	pool *pgxpool.Pool
}

// NewPGOutboxStore creates a PostgreSQL-backed OutboxStore.
func NewPGOutboxStore(pool *pgxpool.Pool) *PGOutboxStore {
	return &PGOutboxStore{pool: pool}
}

// ProcessPending locks up to limit unpublished outbox rows with FOR UPDATE SKIP LOCKED,
// invokes fn to publish them, and updates published_at = NOW() for all successfully published IDs
// within the same transaction.
func (s *PGOutboxStore) ProcessPending(
	ctx context.Context,
	limit int,
	fn func(ctx context.Context, events []OutboxEvent) ([]uuid.UUID, error),
) error {
	if s == nil || s.pool == nil {
		return errors.New("messaging: nil PGOutboxStore or pool")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("messaging: begin outbox tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	const selectSQL = `
		SELECT id, tenant_id, aggregate_type, aggregate_id, event_type, payload, created_at
		FROM outbox_events
		WHERE published_at IS NULL
		ORDER BY created_at ASC
		LIMIT $1
		FOR UPDATE SKIP LOCKED
	`
	rows, err := tx.Query(ctx, selectSQL, limit)
	if err != nil {
		return fmt.Errorf("messaging: query pending outbox events: %w", err)
	}

	events := make([]OutboxEvent, 0, limit)
	for rows.Next() {
		var ev OutboxEvent
		if err := rows.Scan(
			&ev.ID,
			&ev.TenantID,
			&ev.AggregateType,
			&ev.AggregateID,
			&ev.EventType,
			&ev.Payload,
			&ev.CreatedAt,
		); err != nil {
			rows.Close()
			return fmt.Errorf("messaging: scan outbox event: %w", err)
		}
		events = append(events, ev)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("messaging: iterate outbox events: %w", err)
	}

	if len(events) == 0 {
		return tx.Commit(ctx)
	}

	publishedIDs, fnErr := fn(ctx, events)
	if len(publishedIDs) > 0 {
		const updateSQL = `
			UPDATE outbox_events
			SET published_at = NOW()
			WHERE id = ANY($1)
		`
		if _, err := tx.Exec(ctx, updateSQL, publishedIDs); err != nil {
			return fmt.Errorf("messaging: mark outbox events published: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("messaging: commit outbox tx: %w", err)
	}
	return fnErr
}

// OutboxRelayConfig configures the background outbox relay worker.
type OutboxRelayConfig struct {
	ServiceName  string
	PollInterval time.Duration
	BatchSize    int
}

// OutboxRelay polls unpublished outbox_events and publishes them to NATS JetStream.
type OutboxRelay struct {
	store       OutboxStore
	publisher   Publisher
	log         *slog.Logger
	serviceName string
	interval    time.Duration
	batchSize   int
}

// NewOutboxRelay creates an OutboxRelay backed by a PostgreSQL pool (using FOR UPDATE SKIP LOCKED).
func NewOutboxRelay(pool *pgxpool.Pool, publisher Publisher, cfg OutboxRelayConfig, log *slog.Logger) (*OutboxRelay, error) {
	if pool == nil {
		return nil, errors.New("messaging: pgxpool.Pool is required")
	}
	return NewOutboxRelayWithStore(NewPGOutboxStore(pool), publisher, cfg, log)
}

// NewOutboxRelayWithStore creates an OutboxRelay with a custom OutboxStore (useful for unit tests).
func NewOutboxRelayWithStore(store OutboxStore, publisher Publisher, cfg OutboxRelayConfig, log *slog.Logger) (*OutboxRelay, error) {
	if store == nil {
		return nil, errors.New("messaging: outbox store is required")
	}
	if publisher == nil {
		return nil, errors.New("messaging: publisher is required")
	}
	if log == nil {
		log = slog.Default()
	}

	interval := cfg.PollInterval
	if interval <= 0 {
		interval = 1 * time.Second
	}
	batchSize := cfg.BatchSize
	if batchSize <= 0 {
		batchSize = 50
	}

	serviceName := cfg.ServiceName
	if serviceName == "" {
		serviceName = "outbox-relay"
	}

	return &OutboxRelay{
		store:       store,
		publisher:   publisher,
		log:         log,
		serviceName: serviceName,
		interval:    interval,
		batchSize:   batchSize,
	}, nil
}

// ProcessBatch polls up to BatchSize unpublished events, publishes them with msgID = event.ID,
// and marks successfully published rows with published_at = NOW().
func (r *OutboxRelay) ProcessBatch(ctx context.Context) (int, error) {
	publishedCount := 0
	err := r.store.ProcessPending(ctx, r.batchSize, func(ctx context.Context, events []OutboxEvent) ([]uuid.UUID, error) {
		publishedIDs := make([]uuid.UUID, 0, len(events))
		for _, ev := range events {
			if err := r.publisher.Publish(ctx, ev.EventType, ev.Payload, ev.ID.String()); err != nil {
				r.log.Error("outbox publish failed",
					slog.String("event_id", ev.ID.String()),
					slog.String("tenant_id", ev.TenantID.String()),
					slog.String("event_type", ev.EventType),
					slog.String("error", err.Error()),
				)
				continue
			}
			publishedIDs = append(publishedIDs, ev.ID)
		}
		publishedCount = len(publishedIDs)
		telemetry.SetOutboxPendingEvents(r.serviceName, float64(len(events)-publishedCount))
		return publishedIDs, nil
	})
	return publishedCount, err
}

// Run continuously polls and publishes outbox events until ctx is cancelled.
func (r *OutboxRelay) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		if _, err := r.ProcessBatch(ctx); err != nil && !errors.Is(err, context.Canceled) {
			r.log.Error("outbox relay batch error", slog.String("error", err.Error()))
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
