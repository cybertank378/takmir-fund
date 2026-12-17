package port

import (
	"context"
	"net/http"
	"time"

	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

// PaymentRequest is the provider-agnostic input for creating a QRIS or Virtual Account payment.
type PaymentRequest struct {
	ReferenceID   string // Format: don:<tenant_uuid>:<donation_uuid>
	Amount        int64  // Exact Rupiah integer (int64, NEVER float)
	PaymentMethod string // QRIS, VA_BCA, VA_MANDIRI, VA_BRI, VA_BNI, VA_BSI
	DonorName     string
	DonorEmail    string
	Description   string
	ExpiresAt     time.Time
}

// PaymentResponse is the provider-agnostic response returned after creating a QRIS or VA.
type PaymentResponse struct {
	Provider             entity.PaymentProviderName
	GatewayTransactionID string
	PaymentURLOrVANumber string // QR string/URL for QRIS, or Virtual Account number for VA
	AdminFee             int64
	ExpiresAt            time.Time
}

// StandardizedWebhookEvent is the normalized webhook event across Xendit and Midtrans.
type StandardizedWebhookEvent struct {
	Provider             entity.PaymentProviderName
	EventID              string
	ReferenceID          string
	GatewayTransactionID string
	Status               entity.DonationStatus
	Amount               int64
	AdminFee             int64
	RawPayload           []byte
}

// PaymentGatewayPort defines the hexagonal outbound port for Payment Gateway adapters.
type PaymentGatewayPort interface {
	ProviderName() entity.PaymentProviderName
	CreatePayment(ctx context.Context, req PaymentRequest) (PaymentResponse, error)
	VerifyWebhookSignature(headers http.Header, rawBody []byte) (bool, error)
	ParseWebhookPayload(rawBody []byte) (StandardizedWebhookEvent, error)
}
