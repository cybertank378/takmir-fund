package notifier

import (
	"context"
	"errors"
	"time"

	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/waha"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/application/port"
)

// WAHAAdapter implements port.NotificationPort using the self-hosted WAHA gateway (`takmir-waha-gateway:4008`).
type WAHAAdapter struct {
	client *waha.Client
}

func NewWAHAAdapter(client *waha.Client) *WAHAAdapter {
	return &WAHAAdapter{client: client}
}

func (a *WAHAAdapter) Channel() port.NotificationChannel {
	return port.ChannelWhatsApp
}

func (a *WAHAAdapter) Send(ctx context.Context, msg port.NotificationMessage) (port.ProviderResponse, error) {
	if a == nil || a.client == nil {
		return port.ProviderResponse{}, errors.New("notifier: WAHA client is not configured")
	}
	if err := a.client.SendText(ctx, msg.Recipient, msg.TextBody); err != nil {
		return port.ProviderResponse{}, err
	}
	return port.ProviderResponse{
		Provider:  "waha_self_hosted",
		RawStatus: "SENT",
		SentAt:    time.Now().UTC(),
	}, nil
}
