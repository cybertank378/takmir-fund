package payment

import (
	"context"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/masjidfin/backend/services/donation-service/internal/domain"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

// CreateInvoiceRequest holds parameters to create a payment invoice/QRIS at a PG.
type CreateInvoiceRequest struct {
	ExternalID    string
	Amount        int64
	DonorName     string
	PaymentMethod string
	Description   string
}

// CreateInvoiceResponse holds payment checkout details returned by a PG.
type CreateInvoiceResponse struct {
	PaymentURL string
	AdminFee   int64
}

// WebhookEvent is the normalized payment status update extracted after signature verification.
type WebhookEvent struct {
	EventID    string
	ExternalID string
	Status     entity.DonationStatus
	AdminFee   int64
	RawPayload []byte
}

// Provider abstracts Payment Gateway integrations (Xendit, Midtrans, Mock).
type Provider interface {
	Name() entity.PaymentProviderName
	CreateInvoice(ctx context.Context, req CreateInvoiceRequest) (CreateInvoiceResponse, error)
	VerifyAndParseWebhook(headers http.Header, body []byte) (WebhookEvent, error)
}

// -----------------------------------------------------------------------------
// MockProvider (Development Only)
// -----------------------------------------------------------------------------

type MockProvider struct {
	secret string
}

func NewMockProvider(secret string) *MockProvider {
	if secret == "" {
		secret = "dev-mock-webhook-secret"
	}
	return &MockProvider{secret: secret}
}

func (p *MockProvider) Name() entity.PaymentProviderName { return entity.ProviderMock }

func (p *MockProvider) CreateInvoice(_ context.Context, req CreateInvoiceRequest) (CreateInvoiceResponse, error) {
	return CreateInvoiceResponse{
		PaymentURL: fmt.Sprintf("http://localhost:8083/mock-pay/%s", req.ExternalID),
		AdminFee:   0,
	}, nil
}

func (p *MockProvider) VerifyAndParseWebhook(headers http.Header, body []byte) (WebhookEvent, error) {
	sig := headers.Get("X-Mock-Signature")
	if subtle.ConstantTimeCompare([]byte(sig), []byte(p.secret)) != 1 {
		return WebhookEvent{}, domain.ErrInvalidSignature
	}
	var payload struct {
		EventID    string `json:"event_id"`
		ExternalID string `json:"external_id"`
		Status     string `json:"status"`
		AdminFee   int64  `json:"admin_fee"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return WebhookEvent{}, fmt.Errorf("decode mock webhook: %w", err)
	}
	return WebhookEvent{
		EventID:    payload.EventID,
		ExternalID: payload.ExternalID,
		Status:     mapStatus(payload.Status),
		AdminFee:   payload.AdminFee,
		RawPayload: body,
	}, nil
}

// -----------------------------------------------------------------------------
// XenditProvider (x-callback-token constant-time verification)
// -----------------------------------------------------------------------------

type XenditProvider struct {
	callbackToken string
}

func NewXenditProvider(callbackToken string) *XenditProvider {
	return &XenditProvider{callbackToken: callbackToken}
}

func (p *XenditProvider) Name() entity.PaymentProviderName { return entity.ProviderXendit }

func (p *XenditProvider) CreateInvoice(_ context.Context, req CreateInvoiceRequest) (CreateInvoiceResponse, error) {
	return CreateInvoiceResponse{
		PaymentURL: fmt.Sprintf("https://checkout.xendit.co/web/%s", req.ExternalID),
		AdminFee:   0,
	}, nil
}

func (p *XenditProvider) VerifyAndParseWebhook(headers http.Header, body []byte) (WebhookEvent, error) {
	token := headers.Get("x-callback-token")
	if p.callbackToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(p.callbackToken)) != 1 {
		return WebhookEvent{}, domain.ErrInvalidSignature
	}
	var payload struct {
		ID         string `json:"id"`
		ExternalID string `json:"external_id"`
		Status     string `json:"status"`
		FeesPaid   int64  `json:"fees_paid_amount"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return WebhookEvent{}, fmt.Errorf("decode xendit webhook: %w", err)
	}
	return WebhookEvent{
		EventID:    payload.ID,
		ExternalID: payload.ExternalID,
		Status:     mapStatus(payload.Status),
		AdminFee:   payload.FeesPaid,
		RawPayload: body,
	}, nil
}

// -----------------------------------------------------------------------------
// MidtransProvider (SHA-512 constant-time signature verification)
// -----------------------------------------------------------------------------

type MidtransProvider struct {
	serverKey string
}

func NewMidtransProvider(serverKey string) *MidtransProvider {
	return &MidtransProvider{serverKey: serverKey}
}

func (p *MidtransProvider) Name() entity.PaymentProviderName { return entity.ProviderMidtrans }

func (p *MidtransProvider) CreateInvoice(_ context.Context, req CreateInvoiceRequest) (CreateInvoiceResponse, error) {
	return CreateInvoiceResponse{
		PaymentURL: fmt.Sprintf("https://app.midtrans.com/snap/v2/vtweb/%s", req.ExternalID),
		AdminFee:   0,
	}, nil
}

func (p *MidtransProvider) VerifyAndParseWebhook(_ http.Header, body []byte) (WebhookEvent, error) {
	var payload struct {
		TransactionID     string `json:"transaction_id"`
		OrderID           string `json:"order_id"`
		StatusCode        string `json:"status_code"`
		GrossAmount       string `json:"gross_amount"`
		SignatureKey      string `json:"signature_key"`
		TransactionStatus string `json:"transaction_status"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return WebhookEvent{}, fmt.Errorf("decode midtrans webhook: %w", err)
	}
	if p.serverKey == "" {
		return WebhookEvent{}, domain.ErrInvalidSignature
	}

	raw := payload.OrderID + payload.StatusCode + payload.GrossAmount + p.serverKey
	sum := sha512.Sum512([]byte(raw))
	expected := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(payload.SignatureKey)), []byte(expected)) != 1 {
		return WebhookEvent{}, domain.ErrInvalidSignature
	}

	eventID := payload.TransactionID
	if eventID == "" {
		eventID = payload.OrderID + ":" + payload.TransactionStatus
	}
	return WebhookEvent{
		EventID:    eventID,
		ExternalID: payload.OrderID,
		Status:     mapStatus(payload.TransactionStatus),
		RawPayload: body,
	}, nil
}

func mapStatus(raw string) entity.DonationStatus {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "PAID", "SETTLED", "SETTLEMENT", "CAPTURE", "SUCCEEDED", "COMPLETED":
		return entity.DonationPaid
	case "EXPIRED", "EXPIRE":
		return entity.DonationExpired
	case "FAILED", "DENY", "CANCEL":
		return entity.DonationFailed
	default:
		return entity.DonationPending
	}
}
