package payment

import (
	"context"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/masjidfin/backend/services/donation-service/internal/application/port"
	"github.com/masjidfin/backend/services/donation-service/internal/domain"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

// MidtransConfig configures the Midtrans Core API QRIS & Bank Transfer VA adapter.
type MidtransConfig struct {
	BaseURL    string // Sandbox: https://api.sandbox.midtrans.com | Prod: https://api.midtrans.com
	ServerKey  string
	HTTPClient *http.Client
	Retry      RetryConfig
}

// MidtransAdapter implements port.PaymentGatewayPort for Midtrans Core API.
type MidtransAdapter struct {
	baseURL   string
	serverKey string
	http      *retryHTTPClient
}

func NewMidtransAdapter(cfg MidtransConfig) *MidtransAdapter {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = "https://api.sandbox.midtrans.com"
	}
	return &MidtransAdapter{
		baseURL:   baseURL,
		serverKey: cfg.ServerKey,
		http:      newRetryHTTPClient(cfg.HTTPClient, cfg.Retry),
	}
}

func (a *MidtransAdapter) ProviderName() entity.PaymentProviderName {
	return entity.ProviderMidtrans
}

func (a *MidtransAdapter) CreatePayment(ctx context.Context, req port.PaymentRequest) (port.PaymentResponse, error) {
	if req.Amount <= 0 {
		return port.PaymentResponse{}, domain.ErrInvalidAmount
	}
	expiresAt := req.ExpiresAt
	if expiresAt.IsZero() {
		expiresAt = time.Now().UTC().Add(24 * time.Hour)
	}

	body := map[string]any{
		"transaction_details": map[string]any{
			"order_id":     req.ReferenceID,
			"gross_amount": req.Amount,
		},
		"customer_details": map[string]any{
			"first_name": req.DonorName,
			"email":      req.DonorEmail,
		},
	}

	method := strings.ToUpper(strings.TrimSpace(req.PaymentMethod))
	switch method {
	case "QRIS":
		body["payment_type"] = "qris"
		body["qris"] = map[string]any{"acquirer": "gopay"}
	case "VA_BCA", "VA_BRI", "VA_BNI":
		bank := strings.ToLower(strings.TrimPrefix(method, "VA_"))
		body["payment_type"] = "bank_transfer"
		body["bank_transfer"] = map[string]any{"bank": bank}
	case "VA_MANDIRI":
		body["payment_type"] = "echannel"
		body["echannel"] = map[string]any{
			"bill_info1": "Donasi Masjid",
			"bill_info2": req.ReferenceID,
		}
	default:
		return port.PaymentResponse{}, fmt.Errorf("%w: %s", domain.ErrUnsupportedPaymentMethod, req.PaymentMethod)
	}

	var resp struct {
		StatusCode    string `json:"status_code"`
		StatusMessage string `json:"status_message"`
		TransactionID string `json:"transaction_id"`
		QRString      string `json:"qr_string"`
		BillKey       string `json:"bill_key"`
		BillerCode    string `json:"biller_code"`
		VANumbers     []struct {
			Bank     string `json:"bank"`
			VANumber string `json:"va_number"`
		} `json:"va_numbers"`
		Actions []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"actions"`
	}

	if err := a.http.doJSON(ctx, http.MethodPost, a.baseURL+"/v2/charge", a.serverKey, nil, body, &resp); err != nil {
		return port.PaymentResponse{}, err
	}
	if resp.StatusCode != "" && !strings.HasPrefix(resp.StatusCode, "2") {
		return port.PaymentResponse{}, fmt.Errorf("%w: midtrans code %s: %s", domain.ErrGatewayRejected, resp.StatusCode, resp.StatusMessage)
	}

	payTarget := resp.QRString
	if payTarget == "" && len(resp.VANumbers) > 0 {
		payTarget = resp.VANumbers[0].VANumber
	}
	if payTarget == "" && resp.BillKey != "" {
		payTarget = resp.BillerCode + "-" + resp.BillKey
	}
	if payTarget == "" {
		for _, act := range resp.Actions {
			if act.Name == "generate-qr-code" {
				payTarget = act.URL
				break
			}
		}
	}

	return port.PaymentResponse{
		Provider:             entity.ProviderMidtrans,
		GatewayTransactionID: resp.TransactionID,
		PaymentURLOrVANumber: payTarget,
		ExpiresAt:            expiresAt,
	}, nil
}

func (a *MidtransAdapter) VerifyWebhookSignature(_ http.Header, rawBody []byte) (bool, error) {
	if a.serverKey == "" {
		return false, domain.ErrInvalidSignature
	}
	var p struct {
		OrderID      string `json:"order_id"`
		StatusCode   string `json:"status_code"`
		GrossAmount  string `json:"gross_amount"`
		SignatureKey string `json:"signature_key"`
	}
	if err := json.Unmarshal(rawBody, &p); err != nil {
		return false, domain.ErrInvalidSignature
	}
	raw := p.OrderID + p.StatusCode + p.GrossAmount + a.serverKey
	sum := sha512.Sum512([]byte(raw))
	expected := hex.EncodeToString(sum[:])

	if subtle.ConstantTimeCompare([]byte(strings.ToLower(p.SignatureKey)), []byte(expected)) != 1 {
		return false, domain.ErrInvalidSignature
	}
	return true, nil
}

func (a *MidtransAdapter) ParseWebhookPayload(rawBody []byte) (port.StandardizedWebhookEvent, error) {
	var p struct {
		TransactionID     string `json:"transaction_id"`
		OrderID           string `json:"order_id"`
		GrossAmount       string `json:"gross_amount"`
		TransactionStatus string `json:"transaction_status"`
	}
	if err := json.Unmarshal(rawBody, &p); err != nil {
		return port.StandardizedWebhookEvent{}, fmt.Errorf("parse midtrans webhook: %w", err)
	}

	// Parse Rupiah integer from Midtrans decimal string (e.g. "150000.00" -> 150000) without float64.
	amountStr := p.GrossAmount
	if dot := strings.Index(amountStr, "."); dot >= 0 {
		amountStr = amountStr[:dot]
	}
	amount, _ := strconv.ParseInt(amountStr, 10, 64)

	eventID := p.TransactionID
	if eventID == "" {
		eventID = p.OrderID + ":" + p.TransactionStatus
	}

	return port.StandardizedWebhookEvent{
		Provider:             entity.ProviderMidtrans,
		EventID:              eventID,
		ReferenceID:          p.OrderID,
		GatewayTransactionID: p.TransactionID,
		Status:               mapStatus(p.TransactionStatus),
		Amount:               amount,
		RawPayload:           rawBody,
	}, nil
}
