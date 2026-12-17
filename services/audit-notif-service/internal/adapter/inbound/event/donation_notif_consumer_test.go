package event_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/inbound/event"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/notifier"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/waha"
)

type memReserver struct {
	keys map[string]bool
	sent int
}

func (m *memReserver) ReserveNotification(_ context.Context, _ uuid.UUID, idemKey, _, _, _ string) (uuid.UUID, bool, error) {
	if m.keys == nil {
		m.keys = make(map[string]bool)
	}
	if m.keys[idemKey] {
		return uuid.Nil, false, nil
	}
	m.keys[idemKey] = true
	return uuid.Must(uuid.NewV7()), true, nil
}
func (m *memReserver) MarkNotificationSent(_ context.Context, _ uuid.UUID) error {
	m.sent++
	return nil
}
func (m *memReserver) MarkNotificationFailed(_ context.Context, _ uuid.UUID, _ string) error {
	return nil
}

func TestDonationNotificationConsumerIdempotency(t *testing.T) {
	var emailSends, waSends atomic.Int32

	smtpAdapter := notifier.NewSMTPAdapter(notifier.SMTPConfig{
		Host: "smtp.local", Port: "587", From: "noreply@masjidfin.id",
	}, func(_ string, _ smtp.Auth, _ string, _ []string, _ []byte) error {
		emailSends.Add(1)
		return nil
	})

	wahaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		waSends.Add(1)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer wahaSrv.Close()

	wahaClient, _ := waha.NewClient(waha.Config{BaseURL: wahaSrv.URL, APIKey: "k", Session: "default"})
	factory := notifier.NewNotificationFactory(smtpAdapter, notifier.NewWAHAAdapter(wahaClient))

	reserver := &memReserver{}
	consumer := event.NewDonationNotificationConsumer(reserver, factory, "", slog.Default())

	payload, _ := json.Marshal(map[string]any{
		"donation_id":    uuid.Must(uuid.NewV7()).String(),
		"tenant_id":      uuid.Must(uuid.NewV7()).String(),
		"campaign_title": "Renovasi Kubah",
		"donor_name":     "Ahmad",
		"donor_email":    "ahmad@example.com",
		"donor_phone":    "081234567890",
		"amount":         500_000,
		"payment_method": "QRIS",
	})

	// Deliver exact same event twice (simulating NATS redelivery).
	if err := consumer.ProcessPayload(context.Background(), payload); err != nil {
		t.Fatalf("ProcessPayload #1: %v", err)
	}
	if err := consumer.ProcessPayload(context.Background(), payload); err != nil {
		t.Fatalf("ProcessPayload #2 (redelivery): %v", err)
	}

	if emailSends.Load() != 1 {
		t.Fatalf("email sends = %d, want 1 (must be idempotent)", emailSends.Load())
	}
	if waSends.Load() != 1 {
		t.Fatalf("whatsapp sends = %d, want 1 (must be idempotent)", waSends.Load())
	}
}
