package port

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrNotificationNotFound = errors.New("notification not found")
	ErrUnsupportedChannel   = errors.New("unsupported notification channel")
)

type NotificationChannel string

const (
	ChannelEmail    NotificationChannel = "EMAIL"
	ChannelWhatsApp NotificationChannel = "WHATSAPP"
	ChannelSMS      NotificationChannel = "SMS"
)

// NotificationMessage is the rendered provider-agnostic message payload.
type NotificationMessage struct {
	Channel   NotificationChannel
	Recipient string
	Subject   string
	TextBody  string
	HTMLBody  string
}

// ProviderResponse captures delivery metadata returned by an external provider.
type ProviderResponse struct {
	Provider  string    `json:"provider"`
	MessageID string    `json:"message_id,omitempty"`
	RawStatus string    `json:"raw_status"`
	SentAt    time.Time `json:"sent_at"`
}

// NotificationPort is the hexagonal outbound port implemented by Email/WhatsApp adapters.
type NotificationPort interface {
	Channel() NotificationChannel
	Send(ctx context.Context, msg NotificationMessage) (ProviderResponse, error)
}

// NotificationRecord represents a queued notification row in audit_db.
type NotificationRecord struct {
	ID           uuid.UUID
	TenantID     uuid.UUID
	Channel      NotificationChannel
	Recipient    string // Actual delivery target (never logged plain-text)
	Subject      string
	TemplateName string
	Payload      json.RawMessage
	Status       string
}

// NotificationRepository abstracts notification persistence for NotificationUseCase.
type NotificationRepository interface {
	GetNotificationByID(ctx context.Context, id uuid.UUID) (*NotificationRecord, error)
	MarkNotificationSentWithResponse(ctx context.Context, id uuid.UUID, resp ProviderResponse) error
	MarkNotificationFailed(ctx context.Context, id uuid.UUID, errMsg string) error
}
