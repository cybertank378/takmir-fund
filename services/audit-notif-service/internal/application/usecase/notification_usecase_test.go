package usecase_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/notifier"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/waha"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/application/port"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/application/usecase"
)

type memNotifRepo struct {
	records map[uuid.UUID]*port.NotificationRecord
	sent    map[uuid.UUID]port.ProviderResponse
	failed  map[uuid.UUID]string
}

func (r *memNotifRepo) GetNotificationByID(_ context.Context, id uuid.UUID) (*port.NotificationRecord, error) {
	rec, ok := r.records[id]
	if !ok {
		return nil, port.ErrNotificationNotFound
	}
	return rec, nil
}

func (r *memNotifRepo) MarkNotificationSentWithResponse(_ context.Context, id uuid.UUID, resp port.ProviderResponse) error {
	if r.sent == nil {
		r.sent = make(map[uuid.UUID]port.ProviderResponse)
	}
	r.sent[id] = resp
	return nil
}

func (r *memNotifRepo) MarkNotificationFailed(_ context.Context, id uuid.UUID, errMsg string) error {
	if r.failed == nil {
		r.failed = make(map[uuid.UUID]string)
	}
	r.failed[id] = errMsg
	return nil
}

func TestNotificationUseCaseEmailWhatsAppRetryAndFailure(t *testing.T) {
	// 1. Mock SMTP transport.
	var capturedEmail string
	smtpAdapter := notifier.NewSMTPAdapter(notifier.SMTPConfig{
		Host: "smtp.example.com",
		Port: "587",
		From: "noreply@masjidfin.id",
	}, func(_ string, _ smtp.Auth, _ string, _ []string, msg []byte) error {
		capturedEmail = string(msg)
		return nil
	})

	// 2. Mock WAHA HTTP server: fail first 2 attempts with 503, succeed on 3rd.
	var wahaAttempts atomic.Int32
	wahaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wahaAttempts.Add(1) <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"waha-ok"}`))
	}))
	defer wahaSrv.Close()

	wahaClient, err := waha.NewClient(waha.Config{BaseURL: wahaSrv.URL, APIKey: "k", Session: "default"})
	if err != nil {
		t.Fatalf("waha.NewClient: %v", err)
	}
	wahaAdapter := notifier.NewWAHAAdapter(wahaClient)

	factory := notifier.NewNotificationFactory(smtpAdapter, wahaAdapter)

	emailID := uuid.Must(uuid.NewV7())
	waID := uuid.Must(uuid.NewV7())
	badChanID := uuid.Must(uuid.NewV7())

	repo := &memNotifRepo{
		records: map[uuid.UUID]*port.NotificationRecord{
			emailID: {
				ID:           emailID,
				Channel:      port.ChannelEmail,
				Recipient:    "donatur@example.com",
				Subject:      "Kuitansi Donasi Masjid",
				TemplateName: "donation_receipt",
				Payload:      []byte(`{"donor_name":"Budi","amount_formatted":"Rp 500.000","campaign_title":"Renovasi Masjid"}`),
			},
			waID: {
				ID:           waID,
				Channel:      port.ChannelWhatsApp,
				Recipient:    "081234567890",
				Subject:      "Notifikasi Donasi",
				TemplateName: "donation_receipt",
				Payload:      []byte(`{"donor_name":"Siti","amount_formatted":"Rp 250.000","campaign_title":"Zakat Fitrah"}`),
			},
			badChanID: {
				ID:      badChanID,
				Channel: port.ChannelSMS,
			},
		},
	}

	uc := usecase.NewNotificationUseCase(repo, factory, slog.Default())
	uc.SetRetryConfig(3, 5*time.Millisecond)

	// Email HTML rendering + SMTP send.
	if resp, err := uc.ProcessNotification(context.Background(), emailID); err != nil || resp.Provider != "smtp" {
		t.Fatalf("ProcessNotification EMAIL = (%+v, %v)", resp, err)
	}
	if !strings.Contains(capturedEmail, "text/html") || !strings.Contains(capturedEmail, "<strong>Budi</strong>") {
		t.Fatalf("unexpected rendered HTML email: %s", capturedEmail)
	}
	if _, ok := repo.sent[emailID]; !ok {
		t.Fatalf("expected email notification to be marked SENT")
	}

	// WhatsApp via WAHA with 2 retries -> succeeds on 3rd attempt.
	if resp, err := uc.ProcessNotification(context.Background(), waID); err != nil || resp.Provider != "waha_self_hosted" {
		t.Fatalf("ProcessNotification WHATSAPP = (%+v, %v)", resp, err)
	}
	if wahaAttempts.Load() != 3 {
		t.Fatalf("expected 3 WAHA attempts (2 retries), got %d", wahaAttempts.Load())
	}

	// Unsupported channel marks FAILED and returns ErrUnsupportedChannel.
	if _, err := uc.ProcessNotification(context.Background(), badChanID); !errors.Is(err, port.ErrUnsupportedChannel) {
		t.Fatalf("expected ErrUnsupportedChannel, got %v", err)
	}
	if _, ok := repo.failed[badChanID]; !ok {
		t.Fatalf("expected unsupported channel notification to be marked FAILED")
	}
}
