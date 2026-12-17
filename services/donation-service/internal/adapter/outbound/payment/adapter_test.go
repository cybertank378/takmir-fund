package payment_test

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masjidfin/backend/services/donation-service/internal/adapter/outbound/payment"
	"github.com/masjidfin/backend/services/donation-service/internal/application/port"
	"github.com/masjidfin/backend/services/donation-service/internal/domain"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

func TestXenditAdapterQRISVAAndRetry(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _, ok := r.BasicAuth()
		if !ok || user != "xnd_dev_key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		switch r.URL.Path {
		case "/qr_codes":
			// Simulate transient 503 on first 2 attempts, succeed on 3rd.
			if attempts.Add(1) <= 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":"temporary"}`))
				return
			}
			if r.Header.Get("api-version") != "2022-07-31" {
				t.Errorf("missing api-version header")
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":        "qr_12345",
				"qr_string": "00020101021226620014ID.CO.QRIS",
			})

		case "/callback_virtual_accounts":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["bank_code"] != "BSI" || body["is_closed"] != true {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":             "va_98765",
				"account_number": "88081234567890",
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	adapter := payment.NewXenditAdapter(payment.XenditConfig{
		BaseURL:       srv.URL,
		APIKey:        "xnd_dev_key",
		CallbackToken: "cb_secret_xyz",
		Retry: payment.RetryConfig{
			Timeout:    2 * time.Second,
			MaxRetries: 3,
			BaseDelay:  10 * time.Millisecond,
		},
	})

	// 1. Dynamic QRIS with 503 retry recovery.
	qrResp, err := adapter.CreatePayment(context.Background(), port.PaymentRequest{
		ReferenceID:   "don:t1:d1",
		Amount:        150_000,
		PaymentMethod: "QRIS",
		DonorName:     "Ahmad",
	})
	if err != nil {
		t.Fatalf("CreatePayment QRIS failed: %v", err)
	}
	if qrResp.GatewayTransactionID != "qr_12345" || qrResp.PaymentURLOrVANumber == "" {
		t.Fatalf("unexpected QRIS response: %+v", qrResp)
	}
	if attempts.Load() != 3 {
		t.Fatalf("expected 3 attempts (2 retries), got %d", attempts.Load())
	}

	// 2. Closed VA BSI.
	vaResp, err := adapter.CreatePayment(context.Background(), port.PaymentRequest{
		ReferenceID:   "don:t1:d2",
		Amount:        500_000,
		PaymentMethod: "VA_BSI",
		DonorName:     "Fatimah",
	})
	if err != nil {
		t.Fatalf("CreatePayment VA_BSI failed: %v", err)
	}
	if vaResp.GatewayTransactionID != "va_98765" || vaResp.PaymentURLOrVANumber != "88081234567890" {
		t.Fatalf("unexpected VA response: %+v", vaResp)
	}

	// 3. Unsupported method returns ErrUnsupportedPaymentMethod.
	if _, err := adapter.CreatePayment(context.Background(), port.PaymentRequest{
		ReferenceID:   "don:t1:d3",
		Amount:        10_000,
		PaymentMethod: "CRYPTO",
	}); !errors.Is(err, domain.ErrUnsupportedPaymentMethod) {
		t.Fatalf("expected ErrUnsupportedPaymentMethod, got %v", err)
	}

	// 4. Webhook signature & payload parsing.
	headers := http.Header{}
	headers.Set("x-callback-token", "cb_secret_xyz")
	ok, err := adapter.VerifyWebhookSignature(headers, nil)
	if err != nil || !ok {
		t.Fatalf("VerifyWebhookSignature = (%v, %v), want (true, nil)", ok, err)
	}
	ev, err := adapter.ParseWebhookPayload([]byte(`{"id":"qr_12345","reference_id":"don:t1:d1","status":"SUCCEEDED","amount":150000,"fees_paid_amount":1050}`))
	if err != nil || ev.ReferenceID != "don:t1:d1" || ev.Amount != 150_000 || ev.AdminFee != 1050 {
		t.Fatalf("ParseWebhookPayload = (%+v, %v)", ev, err)
	}
}

func TestMidtransAdapterCoreAPIRetryAndWebhook(t *testing.T) {
	serverKey := "SB-Mid-server-test"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _, ok := r.BasicAuth()
		if !ok || user != serverKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)

		switch body["payment_type"] {
		case "qris":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status_code":    "201",
				"transaction_id": "mid-qr-001",
				"qr_string":      "000201010212MIDTRANSQR",
			})
		case "bank_transfer":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status_code":    "201",
				"transaction_id": "mid-va-002",
				"va_numbers": []map[string]string{
					{"bank": "bca", "va_number": "12345678901234"},
				},
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	adapter := payment.NewMidtransAdapter(payment.MidtransConfig{
		BaseURL:   srv.URL,
		ServerKey: serverKey,
		Retry:     payment.RetryConfig{Timeout: 2 * time.Second, MaxRetries: 2, BaseDelay: 5 * time.Millisecond},
	})

	// 1. Midtrans QRIS.
	qrResp, err := adapter.CreatePayment(context.Background(), port.PaymentRequest{
		ReferenceID:   "don:t2:d1",
		Amount:        75_000,
		PaymentMethod: "QRIS",
		DonorName:     "Hamba Allah",
	})
	if err != nil || qrResp.GatewayTransactionID != "mid-qr-001" || qrResp.PaymentURLOrVANumber != "000201010212MIDTRANSQR" {
		t.Fatalf("Midtrans QRIS = (%+v, %v)", qrResp, err)
	}

	// 2. Midtrans VA BCA.
	vaResp, err := adapter.CreatePayment(context.Background(), port.PaymentRequest{
		ReferenceID:   "don:t2:d2",
		Amount:        250_000,
		PaymentMethod: "VA_BCA",
		DonorName:     "Siti",
	})
	if err != nil || vaResp.GatewayTransactionID != "mid-va-002" || vaResp.PaymentURLOrVANumber != "12345678901234" {
		t.Fatalf("Midtrans VA_BCA = (%+v, %v)", vaResp, err)
	}

	// 3. Midtrans SHA-512 webhook verification & int64 amount parsing.
	orderID, statusCode, gross := "don:t2:d2", "200", "250000.00"
	sum := sha512.Sum512([]byte(orderID + statusCode + gross + serverKey))
	sig := hex.EncodeToString(sum[:])

	raw := []byte(`{"transaction_id":"mid-va-002","order_id":"` + orderID + `","status_code":"200","gross_amount":"250000.00","transaction_status":"settlement","signature_key":"` + sig + `"}`)
	if ok, err := adapter.VerifyWebhookSignature(http.Header{}, raw); err != nil || !ok {
		t.Fatalf("Midtrans VerifyWebhookSignature = (%v, %v)", ok, err)
	}
	ev, err := adapter.ParseWebhookPayload(raw)
	if err != nil || ev.Status != entity.DonationPaid || ev.Amount != 250_000 {
		t.Fatalf("Midtrans ParseWebhookPayload = (%+v, %v)", ev, err)
	}
}

func TestPaymentGatewayFactoryRouting(t *testing.T) {
	xendit := payment.NewXenditAdapter(payment.XenditConfig{APIKey: "x"})
	midtrans := payment.NewMidtransAdapter(payment.MidtransConfig{ServerKey: "m"})

	routes := payment.ParseRoutingEnv("QRIS=XENDIT,VA_BCA=MIDTRANS")
	factory := payment.NewPaymentGatewayFactory(entity.ProviderXendit, routes, xendit, midtrans)

	pQRIS, err := factory.ForMethod("QRIS")
	if err != nil || pQRIS.ProviderName() != entity.ProviderXendit {
		t.Fatalf("ForMethod(QRIS) = (%v, %v), want XENDIT", pQRIS, err)
	}
	pBCA, err := factory.ForMethod("VA_BCA")
	if err != nil || pBCA.ProviderName() != entity.ProviderMidtrans {
		t.Fatalf("ForMethod(VA_BCA) = (%v, %v), want MIDTRANS", pBCA, err)
	}
	pBSI, err := factory.ForMethod("VA_BSI")
	if err != nil || pBSI.ProviderName() != entity.ProviderXendit {
		t.Fatalf("ForMethod(VA_BSI) fallback = (%v, %v), want default XENDIT", pBSI, err)
	}
	if _, err := factory.ByProvider(entity.ProviderMock); !errors.Is(err, domain.ErrUnsupportedProvider) {
		t.Fatalf("ByProvider(MOCK) = %v, want ErrUnsupportedProvider", err)
	}
}
