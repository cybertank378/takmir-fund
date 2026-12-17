package payment

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/masjidfin/backend/services/donation-service/internal/application/port"
	"github.com/masjidfin/backend/services/donation-service/internal/domain"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

// XenditConfig configures the Xendit QRIS & Virtual Account adapter.
type XenditConfig struct {
	BaseURL       string // Default: https://api.xendit.co
	APIKey        string
	CallbackToken string
	HTTPClient    *http.Client
	Retry         RetryConfig
}

// XenditAdapter implements port.PaymentGatewayPort for Xendit Dynamic QRIS and Closed VA.
type XenditAdapter struct {
	baseURL       string
	apiKey        string
	callbackToken string
	http          *retryHTTPClient
}

func NewXenditAdapter(cfg XenditConfig) *XenditAdapter {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = "https://api.xendit.co"
	}
	return &XenditAdapter{
		baseURL:       baseURL,
		apiKey:        cfg.APIKey,
		callbackToken: cfg.CallbackToken,
		http:          newRetryHTTPClient(cfg.HTTPClient, cfg.Retry),
	}
}

func (a *XenditAdapter) ProviderName() entity.PaymentProviderName {
	return entity.ProviderXendit
}

func (a *XenditAdapter) CreatePayment(ctx context.Context, req port.PaymentRequest) (port.PaymentResponse, error) {
	if req.Amount <= 0 {
		return port.PaymentResponse{}, domain.ErrInvalidAmount
	}
	expiresAt := req.ExpiresAt
	if expiresAt.IsZero() {
		expiresAt = time.Now().UTC().Add(24 * time.Hour)
	}

	method := strings.ToUpper(strings.TrimSpace(req.PaymentMethod))
	switch method {
	case "QRIS":
		return a.createQRIS(ctx, req, expiresAt)
	case "VA_BCA", "VA_MANDIRI", "VA_BRI", "VA_BNI", "VA_BSI":
		bankCode := strings.TrimPrefix(method, "VA_")
		return a.createVirtualAccount(ctx, req, bankCode, expiresAt)
	default:
		return port.PaymentResponse{}, fmt.Errorf("%w: %s", domain.ErrUnsupportedPaymentMethod, req.PaymentMethod)
	}
}

func (a *XenditAdapter) createQRIS(ctx context.Context, req port.PaymentRequest, expiresAt time.Time) (port.PaymentResponse, error) {
	body := map[string]any{
		"reference_id": req.ReferenceID,
		"type":         "DYNAMIC",
		"currency":     "IDR",
		"amount":       req.Amount,
		"expires_at":   expiresAt.UTC().Format(time.RFC3339),
	}

	var resp struct {
		ID       string `json:"id"`
		QRString string `json:"qr_string"`
	}
	headers := map[string]string{"api-version": "2022-07-31"}
	if err := a.http.doJSON(ctx, http.MethodPost, a.baseURL+"/qr_codes", a.apiKey, headers, body, &resp); err != nil {
		return port.PaymentResponse{}, err
	}

	return port.PaymentResponse{
		Provider:             entity.ProviderXendit,
		GatewayTransactionID: resp.ID,
		PaymentURLOrVANumber: resp.QRString,
		ExpiresAt:            expiresAt,
	}, nil
}

func (a *XenditAdapter) createVirtualAccount(ctx context.Context, req port.PaymentRequest, bankCode string, expiresAt time.Time) (port.PaymentResponse, error) {
	donorName := req.DonorName
	if donorName == "" {
		donorName = "Hamba Allah"
	}
	body := map[string]any{
		"external_id":     req.ReferenceID,
		"bank_code":       bankCode,
		"name":            donorName,
		"expected_amount": req.Amount,
		"is_closed":       true,
		"is_single_use":   true,
		"expiration_date": expiresAt.UTC().Format(time.RFC3339),
	}

	var resp struct {
		ID            string `json:"id"`
		AccountNumber string `json:"account_number"`
	}
	if err := a.http.doJSON(ctx, http.MethodPost, a.baseURL+"/callback_virtual_accounts", a.apiKey, nil, body, &resp); err != nil {
		return port.PaymentResponse{}, err
	}

	return port.PaymentResponse{
		Provider:             entity.ProviderXendit,
		GatewayTransactionID: resp.ID,
		PaymentURLOrVANumber: resp.AccountNumber,
		ExpiresAt:            expiresAt,
	}, nil
}

func (a *XenditAdapter) VerifyWebhookSignature(headers http.Header, _ []byte) (bool, error) {
	token := headers.Get("x-callback-token")
	if a.callbackToken == "" || token == "" {
		return false, domain.ErrInvalidSignature
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(a.callbackToken)) != 1 {
		return false, domain.ErrInvalidSignature
	}
	return true, nil
}

func (a *XenditAdapter) ParseWebhookPayload(rawBody []byte) (port.StandardizedWebhookEvent, error) {
	var p struct {
		ID          string `json:"id"`
		PaymentID   string `json:"payment_id"`
		ExternalID  string `json:"external_id"`
		ReferenceID string `json:"reference_id"`
		Status      string `json:"status"`
		Amount      int64  `json:"amount"`
		FeesPaid    int64  `json:"fees_paid_amount"`
	}
	if err := json.Unmarshal(rawBody, &p); err != nil {
		return port.StandardizedWebhookEvent{}, fmt.Errorf("parse xendit webhook: %w", err)
	}

	refID := p.ReferenceID
	if refID == "" {
		refID = p.ExternalID
	}
	eventID := p.PaymentID
	if eventID == "" {
		eventID = p.ID
	}
	status := mapStatus(p.Status)
	if p.Status == "" && p.PaymentID != "" {
		status = entity.DonationPaid // Xendit VA paid callback omits status field
	}

	return port.StandardizedWebhookEvent{
		Provider:             entity.ProviderXendit,
		EventID:              eventID,
		ReferenceID:          refID,
		GatewayTransactionID: p.ID,
		Status:               status,
		Amount:               p.Amount,
		AdminFee:             p.FeesPaid,
		RawPayload:           rawBody,
	}, nil
}
