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
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/notifier"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/application/port"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/domain/entity"
)

const (
	SubjectDonationPaid      = "masjidfin.donation.paid"
	DurableDonationNotif     = "audit-notif-donation-paid"
)

// NotificationReserver abstracts idempotent reservation & status updates in notification_logs.
type NotificationReserver interface {
	ReserveNotification(ctx context.Context, tenantID uuid.UUID, idempotencyKey, channel, maskedRecipient, subject string) (uuid.UUID, bool, error)
	MarkNotificationSent(ctx context.Context, id uuid.UUID) error
	MarkNotificationFailed(ctx context.Context, id uuid.UUID, errMsg string) error
}

type donationPaidEvent struct {
	DonationID    string `json:"donation_id"`
	TenantID      string `json:"tenant_id"`
	CampaignTitle string `json:"campaign_title"`
	DonorName     string `json:"donor_name"`
	DonorEmail    string `json:"donor_email"`
	DonorPhone    string `json:"donor_phone"`
	Amount        int64  `json:"amount"`
	PaymentMethod string `json:"payment_method"`
}

// DonationNotificationConsumer listens to `masjidfin.donation.paid` and idempotently dispatches
// Email receipt + WhatsApp (WAHA) thank-you notifications without duplicating on broker redelivery.
type DonationNotificationConsumer struct {
	repo           NotificationReserver
	factory        *notifier.NotificationFactory
	defaultWAPhone string
	log            *slog.Logger
}

func NewDonationNotificationConsumer(
	repo NotificationReserver,
	factory *notifier.NotificationFactory,
	defaultWAPhone string,
	log *slog.Logger,
) *DonationNotificationConsumer {
	if log == nil {
		log = slog.Default()
	}
	return &DonationNotificationConsumer{
		repo:           repo,
		factory:        factory,
		defaultWAPhone: defaultWAPhone,
		log:            log,
	}
}

func (c *DonationNotificationConsumer) Start(ctx context.Context, client *messaging.Client) (jetstream.ConsumeContext, error) {
	return client.Consume(ctx, messaging.ConsumerConfig{
		StreamName:    messaging.DefaultStreamName,
		DurableName:   DurableDonationNotif,
		FilterSubject: SubjectDonationPaid,
	}, c.HandleMessage)
}

func (c *DonationNotificationConsumer) HandleMessage(ctx context.Context, msg jetstream.Msg) error {
	return c.ProcessPayload(ctx, msg.Data())
}

// ProcessPayload decodes a `masjidfin.donation.paid` JSON payload and dispatches idempotent notifications.
func (c *DonationNotificationConsumer) ProcessPayload(ctx context.Context, data []byte) error {
	var ev donationPaidEvent
	if err := json.Unmarshal(data, &ev); err != nil {
		c.log.Error("invalid donation.paid payload", slog.String("error", err.Error()))
		return nil // ack malformed poison payload
	}

	tenantID, err := uuid.Parse(ev.TenantID)
	if err != nil || tenantID == uuid.Nil {
		return nil
	}
	if ev.DonationID == "" {
		return nil
	}

	scopedCtx := tenantctx.WithTenantID(ctx, tenantID)
	amountFormatted := formatRupiah(ev.Amount)
	donorName := ev.DonorName
	if donorName == "" {
		donorName = "Hamba Allah"
	}

	// 1. Email receipt (idempotent by "email:donation.paid:<donation_id>").
	if email := strings.TrimSpace(ev.DonorEmail); email != "" && c.factory != nil {
		if adapter, err := c.factory.ForChannel(port.ChannelEmail); err == nil {
			idemKey := "email:donation.paid:" + ev.DonationID
			notifID, reserved, err := c.repo.ReserveNotification(scopedCtx, tenantID, idemKey, "EMAIL", maskEmail(email), "Kuitansi Donasi Masjid — TakmirAmanah")
			if err != nil {
				return fmt.Errorf("reserve email notification: %w", err)
			}
			if reserved {
				htmlBody := fmt.Sprintf(
					`<h2>Kuitansi Donasi Masjid — TakmirAmanah</h2><p>Assalamu'alaikum <strong>%s</strong>,</p><p>Donasi Anda sebesar <strong>%s</strong> untuk <em>%s</em> telah kami terima.</p><p><small>Dikirim otomatis oleh TakmirAmanah — Transparansi Keuangan Masjid &amp; Musholla (ISAK 35).</small></p>`,
					donorName, amountFormatted, ev.CampaignTitle,
				)
				if _, sendErr := adapter.Send(scopedCtx, port.NotificationMessage{
					Channel:   port.ChannelEmail,
					Recipient: email,
					Subject:   "Kuitansi Donasi Masjid — TakmirAmanah",
					HTMLBody:  htmlBody,
				}); sendErr != nil {
					_ = c.repo.MarkNotificationFailed(scopedCtx, notifID, sendErr.Error())
					return fmt.Errorf("send donation email: %w", sendErr)
				}
				_ = c.repo.MarkNotificationSent(scopedCtx, notifID)
			}
		}
	}

	// 2. WhatsApp thank-you via WAHA (idempotent by "wa:donation.paid:<donation_id>").
	targetPhone := strings.TrimSpace(ev.DonorPhone)
	if targetPhone == "" {
		targetPhone = strings.TrimSpace(c.defaultWAPhone)
	}
	if targetPhone != "" && c.factory != nil {
		if adapter, err := c.factory.ForChannel(port.ChannelWhatsApp); err == nil {
			idemKey := "wa:donation.paid:" + ev.DonationID
			notifID, reserved, err := c.repo.ReserveNotification(scopedCtx, tenantID, idemKey, "WHATSAPP", entity.MaskPhone(targetPhone), SubjectDonationPaid)
			if err != nil {
				return fmt.Errorf("reserve whatsapp notification: %w", err)
			}
			if reserved {
				text := fmt.Sprintf(
					"Assalamu'alaikum %s, terima kasih atas donasi Anda sebesar %s untuk %s (%s). Semoga menjadi amal jariyah.\n— TakmirAmanah",
					donorName, amountFormatted, ev.CampaignTitle, ev.PaymentMethod,
				)
				if _, sendErr := adapter.Send(scopedCtx, port.NotificationMessage{
					Channel:   port.ChannelWhatsApp,
					Recipient: targetPhone,
					Subject:   "Terima Kasih Donasi Masjid — TakmirAmanah",
					TextBody:  text,
				}); sendErr != nil {
					_ = c.repo.MarkNotificationFailed(scopedCtx, notifID, sendErr.Error())
					return fmt.Errorf("send donation whatsapp: %w", sendErr)
				}
				_ = c.repo.MarkNotificationSent(scopedCtx, notifID)
			}
		}
	}

	return nil
}

func formatRupiah(amount int64) string {
	s := fmt.Sprintf("%d", amount)
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	if s != "" {
		parts = append([]string{s}, parts...)
	}
	return "Rp " + strings.Join(parts, ".")
}

func maskEmail(email string) string {
	at := strings.Index(email, "@")
	if at <= 1 {
		return "****"
	}
	return email[:1] + "***" + email[at:]
}
