package event

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/usecase"
)

const (
	SubjectTenantCreated = "masjidfin.tenant.created"
	DurableTenantSeeder  = "ledger-tenant-isak35-seeder"
)

type tenantCreatedPayload struct {
	TenantID string `json:"tenant_id"`
	Slug     string `json:"slug"`
}

// TenantCreatedConsumer listens to `masjidfin.tenant.created` and idempotently seeds
// default ISAK 35 funds and Chart of Accounts for the newly activated mosque.
type TenantCreatedConsumer struct {
	uc              *usecase.LedgerUseCase
	log             *slog.Logger
	demoModeEnabled bool
}

func NewTenantCreatedConsumer(uc *usecase.LedgerUseCase, log *slog.Logger) *TenantCreatedConsumer {
	if log == nil {
		log = slog.Default()
	}
	return &TenantCreatedConsumer{uc: uc, log: log}
}

// WithDemoMode enables automatic seeding of sample demo journals when the active demo tenant is created.
func (c *TenantCreatedConsumer) WithDemoMode(enabled bool) *TenantCreatedConsumer {
	c.demoModeEnabled = enabled
	return c
}

func (c *TenantCreatedConsumer) Start(ctx context.Context, client *messaging.Client) (jetstream.ConsumeContext, error) {
	return client.Consume(ctx, messaging.ConsumerConfig{
		StreamName:    messaging.DefaultStreamName,
		DurableName:   DurableTenantSeeder,
		FilterSubject: SubjectTenantCreated,
	}, c.HandleMessage)
}

func (c *TenantCreatedConsumer) HandleMessage(ctx context.Context, msg jetstream.Msg) error {
	var payload tenantCreatedPayload
	if err := json.Unmarshal(msg.Data(), &payload); err != nil {
		c.log.Error("invalid tenant.created payload, acknowledging poison message", slog.String("error", err.Error()))
		return nil // don't infinite-retry malformed JSON
	}

	tenantID, err := uuid.Parse(payload.TenantID)
	if err != nil || tenantID == uuid.Nil {
		c.log.Error("invalid tenant_id in tenant.created payload", slog.String("tenant_id", payload.TenantID))
		return nil
	}

	if err := c.uc.SeedDefaultISAK35(ctx, tenantID); err != nil {
		return fmt.Errorf("seed default ISAK 35 for tenant %s: %w", tenantID, err)
	}

	if c.demoModeEnabled && tenantID == usecase.DemoActiveTenantID {
		if err := c.uc.SeedDemoTransactions(ctx, tenantID); err != nil {
			return fmt.Errorf("seed demo transactions for tenant %s: %w", tenantID, err)
		}
	}

	c.log.Info("seeded default ISAK 35 funds and COA",
		slog.String("tenant_id", tenantID.String()),
		slog.String("slug", payload.Slug),
	)
	return nil
}
