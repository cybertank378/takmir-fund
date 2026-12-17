package payment_test

import (
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"net/http"
	"testing"

	"github.com/masjidfin/backend/services/donation-service/internal/adapter/outbound/payment"
	"github.com/masjidfin/backend/services/donation-service/internal/domain"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

func TestXenditSignatureVerification(t *testing.T) {
	p := payment.NewXenditProvider("xnd_callback_secret_123")
	body := []byte(`{"id":"evt-1","external_id":"don:a:b","status":"PAID","fees_paid_amount":1500}`)

	badHeaders := http.Header{"X-Callback-Token": []string{"wrong"}}
	if _, err := p.VerifyAndParseWebhook(badHeaders, body); !errors.Is(err, domain.ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature, got %v", err)
	}

	goodHeaders := http.Header{}
	goodHeaders.Set("x-callback-token", "xnd_callback_secret_123")
	ev, err := p.VerifyAndParseWebhook(goodHeaders, body)
	if err != nil {
		t.Fatalf("VerifyAndParseWebhook: %v", err)
	}
	if ev.Status != entity.DonationPaid || ev.EventID != "evt-1" || ev.AdminFee != 1500 {
		t.Fatalf("unexpected event: %+v", ev)
	}
}

func TestMidtransSignatureVerification(t *testing.T) {
	serverKey := "SB-Mid-server-secret"
	p := payment.NewMidtransProvider(serverKey)

	orderID := "don:111:222"
	statusCode := "200"
	grossAmount := "50000.00"
	sum := sha512.Sum512([]byte(orderID + statusCode + grossAmount + serverKey))
	sig := hex.EncodeToString(sum[:])

	body := []byte(`{"transaction_id":"tx-99","order_id":"` + orderID + `","status_code":"200","gross_amount":"50000.00","transaction_status":"settlement","signature_key":"` + sig + `"}`)
	ev, err := p.VerifyAndParseWebhook(http.Header{}, body)
	if err != nil {
		t.Fatalf("VerifyAndParseWebhook midtrans: %v", err)
	}
	if ev.Status != entity.DonationPaid || ev.EventID != "tx-99" {
		t.Fatalf("unexpected midtrans event: %+v", ev)
	}

	badBody := []byte(`{"transaction_id":"tx-99","order_id":"` + orderID + `","status_code":"200","gross_amount":"50000.00","transaction_status":"settlement","signature_key":"deadbeef"}`)
	if _, err := p.VerifyAndParseWebhook(http.Header{}, badBody); !errors.Is(err, domain.ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for bad midtrans sig, got %v", err)
	}
}
