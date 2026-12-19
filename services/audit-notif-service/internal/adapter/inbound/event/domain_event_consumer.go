package event

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/waha"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/domain/entity"
)

const DurableAuditAllEvents = "audit-notif-domain-events"

type DomainEventConsumer struct {
	repo           *postgres.AuditRepository
	wahaClient     *waha.Client
	defaultWAPhone string
	log            *slog.Logger
}

func NewDomainEventConsumer(repo *postgres.AuditRepository, wahaClient *waha.Client, defaultWAPhone string, log *slog.Logger) *DomainEventConsumer {
	if log == nil {
		log = slog.Default()
	}
	return &DomainEventConsumer{
		repo:           repo,
		wahaClient:     wahaClient,
		defaultWAPhone: defaultWAPhone,
		log:            log,
	}
}

func (c *DomainEventConsumer) Start(ctx context.Context, client *messaging.Client) (jetstream.ConsumeContext, error) {
	return client.Consume(ctx, messaging.ConsumerConfig{
		StreamName:    messaging.DefaultStreamName,
		DurableName:   DurableAuditAllEvents,
		FilterSubject: messaging.DefaultStreamSubject,
	}, c.HandleMessage)
}

func (c *DomainEventConsumer) HandleMessage(ctx context.Context, msg jetstream.Msg) error {
	var raw map[string]any
	if err := json.Unmarshal(msg.Data(), &raw); err != nil {
		return nil // ignore malformed JSON
	}

	tenantIDStr, _ := raw["tenant_id"].(string)
	tenantID, err := uuid.Parse(tenantIDStr)
	if err != nil || tenantID == uuid.Nil {
		return nil // non-tenant event
	}

	scopedCtx := tenantctx.WithTenantID(ctx, tenantID)
	subject := msg.Subject()
	serviceName, action, resourceType := parseSubjectMetadata(subject)

	var resourceID *uuid.UUID
	for _, key := range []string{"journal_entry_id", "donation_id", "tenant_id"} {
		if s, ok := raw[key].(string); ok {
			if id, err := uuid.Parse(s); err == nil && id != uuid.Nil {
				resourceID = &id
				break
			}
		}
	}

	var actorID *uuid.UUID
	for _, key := range []string{"approved_by", "created_by", "activated_by"} {
		if s, ok := raw[key].(string); ok {
			if id, err := uuid.Parse(s); err == nil && id != uuid.Nil {
				actorID = &id
				break
			}
		}
	}

	if err := c.repo.InsertAuditLog(scopedCtx, entity.AuditLog{
		TenantID:     tenantID,
		ActorID:      actorID,
		ActorRole:    "SYSTEM",
		ServiceName:  serviceName,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		AfterData:    msg.Data(),
	}); err != nil {
		return fmt.Errorf("persist audit log for %s: %w", subject, err)
	}

	// Optional WhatsApp notification via WAHA Self-Hosted for key financial events.
	if c.wahaClient != nil && c.defaultWAPhone != "" && subject == "masjidfin.donation.paid" {
		idemKey := "wa:" + subject + ":" + tenantID.String()
		if resourceID != nil {
			idemKey = "wa:" + subject + ":" + resourceID.String()
		}
		notifID, reserved, err := c.repo.ReserveNotification(scopedCtx, tenantID, idemKey, "WHATSAPP", entity.MaskPhone(c.defaultWAPhone), subject)
		if err == nil && reserved {
			donorName, _ := raw["donor_name"].(string)
			text := fmt.Sprintf("Assalamu'alaikum, donasi baru dari %s telah diterima dan tercatat otomatis di pembukuan masjid.\n— TakmirAmanah", donorName)
			if sendErr := c.wahaClient.SendText(scopedCtx, c.defaultWAPhone, text); sendErr != nil {
				_ = c.repo.MarkNotificationFailed(scopedCtx, notifID, sendErr.Error())
				c.log.Warn("waha notification failed", slog.String("error", sendErr.Error()))
			} else {
				_ = c.repo.MarkNotificationSent(scopedCtx, notifID)
			}
		}
	}

	return nil
}

func parseSubjectMetadata(subject string) (serviceName, action, resourceType string) {
	parts := strings.Split(subject, ".")
	if len(parts) >= 3 {
		return parts[1] + "-service", strings.ToUpper(parts[1] + "_" + parts[2]), parts[1]
	}
	return "unknown-service", strings.ToUpper(strings.ReplaceAll(subject, ".", "_")), "event"
}
