package ledger_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/donation-service/internal/adapter/outbound/ledger"
)

func TestBuildDonationJournalPayload(t *testing.T) {
	ev := ledger.DonationPaidEvent{
		DonationID:        uuid.Must(uuid.NewV7()),
		TenantID:          uuid.Must(uuid.NewV7()),
		FundID:            uuid.Must(uuid.NewV7()),
		CampaignTitle:     "Renovasi Atap Masjid",
		LedgerAccountCode: "4202",
		DonorName:         "Hamba Allah",
		GrossAmount:       100_000,
		GatewayFee:        1_500,
		PaymentMethod:     "QRIS",
		PaidAt:            time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC),
	}

	// With gateway fee -> 3 balanced lines (DR 98.500 + DR 1.500 == CR 100.000).
	req, err := ledger.BuildDonationJournalPayload(ev, "1102", "6105")
	if err != nil {
		t.Fatalf("BuildDonationJournalPayload with fee: %v", err)
	}
	if len(req.Lines) != 3 {
		t.Fatalf("lines = %d, want 3", len(req.Lines))
	}
	if req.Lines[0].Debit != 98_500 || req.Lines[1].Debit != 1_500 || req.Lines[2].Credit != 100_000 {
		t.Fatalf("unexpected 3-line amounts: %+v", req.Lines)
	}

	// With zero gateway fee -> 2 balanced lines (DR 100.000 == CR 100.000).
	ev.GatewayFee = 0
	reqNoFee, err := ledger.BuildDonationJournalPayload(ev, "1102", "6105")
	if err != nil || len(reqNoFee.Lines) != 2 {
		t.Fatalf("BuildDonationJournalPayload no fee = (%d lines, %v), want 2", len(reqNoFee.Lines), err)
	}

	// Fee >= gross amount rejected.
	ev.GatewayFee = 100_000
	if _, err := ledger.BuildDonationJournalPayload(ev, "1102", "6105"); !errors.Is(err, ledger.ErrInvalidDonationAmount) {
		t.Fatalf("expected ErrInvalidDonationAmount when fee >= gross, got %v", err)
	}
}

func TestHTTPLedgerPosterRetryAndIdempotency(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Idempotency-Key") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch attempts.Add(1) {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusConflict) // idempotent duplicate
		}
	}))
	defer srv.Close()

	poster := ledger.NewHTTPLedgerPoster(srv.URL, 5, 5*time.Millisecond)
	req := ledger.LedgerJournalRequest{TenantID: uuid.Must(uuid.NewV7()).String(), SourceType: "DONATION"}

	if err := poster.PostJournal(context.Background(), "outbox-evt-1", req); err != nil {
		t.Fatalf("PostJournal with 503 retry failed: %v", err)
	}
	// 409 Conflict must be treated as idempotent success.
	if err := poster.PostJournal(context.Background(), "outbox-evt-1", req); err != nil {
		t.Fatalf("PostJournal 409 Conflict must succeed idempotently, got: %v", err)
	}
}
