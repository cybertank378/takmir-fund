package event

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/cache"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/reporting-service/internal/domain/entity"
)

const (
	SubjectJournalPosted     = "masjidfin.ledger.journal_posted"
	DurableReportingProjector = "reporting-journal-projector"
)

type JournalPostedConsumer struct {
	repo  *postgres.ReportRepository
	cache *cache.TVSummaryCache
	log   *slog.Logger
}

func NewJournalPostedConsumer(repo *postgres.ReportRepository, tvCache *cache.TVSummaryCache, log *slog.Logger) *JournalPostedConsumer {
	if log == nil {
		log = slog.Default()
	}
	return &JournalPostedConsumer{repo: repo, cache: tvCache, log: log}
}

func (c *JournalPostedConsumer) Start(ctx context.Context, client *messaging.Client) (jetstream.ConsumeContext, error) {
	return client.Consume(ctx, messaging.ConsumerConfig{
		StreamName:    messaging.DefaultStreamName,
		DurableName:   DurableReportingProjector,
		FilterSubject: SubjectJournalPosted,
	}, c.HandleMessage)
}

func (c *JournalPostedConsumer) HandleMessage(ctx context.Context, msg jetstream.Msg) error {
	var ev entity.JournalPostedEvent
	if err := json.Unmarshal(msg.Data(), &ev); err != nil {
		c.log.Error("invalid journal_posted payload", slog.String("error", err.Error()))
		return nil
	}
	if ev.TenantID == uuid.Nil || ev.JournalEntryID == uuid.Nil {
		return nil
	}

	applied, err := c.repo.ApplyJournalPosted(ctx, ev)
	if err != nil {
		return fmt.Errorf("apply journal_posted projection: %w", err)
	}

	if applied && c.cache != nil {
		c.cache.Invalidate(ctx, ev.TenantID)
	}
	return nil
}
