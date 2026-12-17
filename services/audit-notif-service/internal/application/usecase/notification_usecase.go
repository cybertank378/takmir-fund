package usecase

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	htmltemplate "html/template"
	"log/slog"
	texttemplate "text/template"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/notifier"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/application/port"
)

var defaultTextTemplates = map[string]string{
	"donation_receipt":         "Assalamu'alaikum {{.donor_name}}, terima kasih atas donasi Anda sebesar {{.amount_formatted}} untuk {{.campaign_title}}.",
	"expense_approval_request": "Persetujuan pengeluaran diperlukan: {{.description}} sebesar {{.amount_formatted}} (Ref: {{.entry_number}}).",
}

var defaultHTMLTemplates = map[string]string{
	"donation_receipt":         `<h2>Kuitansi Donasi Masjid</h2><p>Assalamu'alaikum <strong>{{.donor_name}}</strong>,</p><p>Donasi Anda sebesar <strong>{{.amount_formatted}}</strong> untuk <em>{{.campaign_title}}</em> telah kami terima.</p>`,
	"expense_approval_request": `<h2>Permintaan Persetujuan Pengeluaran</h2><p>Uraian: <strong>{{.description}}</strong></p><p>Nominal: <strong>{{.amount_formatted}}</strong> (No: {{.entry_number}})</p>`,
}

// NotificationUseCase renders notification templates and dispatches messages through
// NotificationFactory with exponential-backoff retry (max 3 attempts).
type NotificationUseCase struct {
	repo       port.NotificationRepository
	factory    *notifier.NotificationFactory
	log        *slog.Logger
	maxRetries int
	baseDelay  time.Duration
}

func NewNotificationUseCase(
	repo port.NotificationRepository,
	factory *notifier.NotificationFactory,
	log *slog.Logger,
) *NotificationUseCase {
	if log == nil {
		log = slog.Default()
	}
	return &NotificationUseCase{
		repo:       repo,
		factory:    factory,
		log:        log,
		maxRetries: 3,
		baseDelay:  100 * time.Millisecond,
	}
}

// SetRetryConfig overrides retry parameters (useful in unit tests).
func (uc *NotificationUseCase) SetRetryConfig(maxRetries int, baseDelay time.Duration) {
	if maxRetries > 0 {
		uc.maxRetries = maxRetries
	}
	if baseDelay > 0 {
		uc.baseDelay = baseDelay
	}
}

// ProcessNotification fetches a notification by ID, renders its template from JSONB payload,
// sends via the channel adapter with up to 3 attempts, and updates DB status to SENT or FAILED.
func (uc *NotificationUseCase) ProcessNotification(ctx context.Context, notificationID uuid.UUID) (port.ProviderResponse, error) {
	rec, err := uc.repo.GetNotificationByID(ctx, notificationID)
	if err != nil {
		return port.ProviderResponse{}, err
	}

	adapter, err := uc.factory.ForChannel(rec.Channel)
	if err != nil {
		_ = uc.repo.MarkNotificationFailed(ctx, rec.ID, err.Error())
		return port.ProviderResponse{}, err
	}

	vars := make(map[string]any)
	if len(rec.Payload) > 0 {
		if err := json.Unmarshal(rec.Payload, &vars); err != nil {
			_ = uc.repo.MarkNotificationFailed(ctx, rec.ID, fmt.Sprintf("invalid payload json: %v", err))
			return port.ProviderResponse{}, err
		}
	}

	textBody, htmlBody, err := renderTemplates(rec.TemplateName, vars)
	if err != nil {
		_ = uc.repo.MarkNotificationFailed(ctx, rec.ID, err.Error())
		return port.ProviderResponse{}, err
	}

	msg := port.NotificationMessage{
		Channel:   rec.Channel,
		Recipient: rec.Recipient,
		Subject:   rec.Subject,
		TextBody:  textBody,
		HTMLBody:  htmlBody,
	}

	var lastErr error
	for attempt := 0; attempt < uc.maxRetries; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(uc.baseDelay * (1 << (attempt - 1)))
			select {
			case <-ctx.Done():
				timer.Stop()
				_ = uc.repo.MarkNotificationFailed(ctx, rec.ID, ctx.Err().Error())
				return port.ProviderResponse{}, ctx.Err()
			case <-timer.C:
			}
		}

		resp, sendErr := adapter.Send(ctx, msg)
		if sendErr == nil {
			if err := uc.repo.MarkNotificationSentWithResponse(ctx, rec.ID, resp); err != nil {
				return resp, err
			}
			return resp, nil
		}
		lastErr = sendErr
		uc.log.Warn("notification send attempt failed",
			slog.String("notification_id", rec.ID.String()),
			slog.String("channel", string(rec.Channel)),
			slog.Int("attempt", attempt+1),
			slog.String("error", sendErr.Error()),
		)
	}

	_ = uc.repo.MarkNotificationFailed(ctx, rec.ID, lastErr.Error())
	return port.ProviderResponse{}, lastErr
}

func renderTemplates(templateName string, data map[string]any) (textBody, htmlBody string, err error) {
	if rawText, ok := defaultTextTemplates[templateName]; ok {
		tpl, err := texttemplate.New(templateName).Parse(rawText)
		if err != nil {
			return "", "", fmt.Errorf("parse text template: %w", err)
		}
		var buf bytes.Buffer
		if err := tpl.Execute(&buf, data); err != nil {
			return "", "", fmt.Errorf("execute text template: %w", err)
		}
		textBody = buf.String()
	}

	if rawHTML, ok := defaultHTMLTemplates[templateName]; ok {
		tpl, err := htmltemplate.New(templateName).Parse(rawHTML)
		if err != nil {
			return "", "", fmt.Errorf("parse html template: %w", err)
		}
		var buf bytes.Buffer
		if err := tpl.Execute(&buf, data); err != nil {
			return "", "", fmt.Errorf("execute html template: %w", err)
		}
		htmlBody = buf.String()
	}

	if textBody == "" && htmlBody == "" {
		if fallback, ok := data["message"].(string); ok {
			textBody = fallback
		}
	}
	return textBody, htmlBody, nil
}
