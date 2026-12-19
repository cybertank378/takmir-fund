package domain

import "errors"

var (
	ErrCampaignNotFound     = errors.New("campaign not found")
	ErrCampaignInactive     = errors.New("campaign is not active")
	ErrSlugAlreadyUsed      = errors.New("campaign slug already used")
	ErrInvalidSlug          = errors.New("invalid campaign slug")
	ErrInvalidAmount        = errors.New("donation amount must be greater than zero")
	ErrDonationNotFound       = errors.New("donation not found")
	ErrInvalidStateTransition = errors.New("illegal donation status transition; manual reconciliation required")
	ErrInvalidExternalID      = errors.New("invalid donation external_id format")
	ErrInvalidSignature     = errors.New("invalid webhook signature")
	ErrUnsupportedProvider      = errors.New("unsupported payment provider")
	ErrUnsupportedPaymentMethod = errors.New("unsupported payment method")
	ErrGatewayUnavailable       = errors.New("payment gateway temporarily unavailable")
	ErrGatewayRejected          = errors.New("payment gateway rejected request")
	ErrMissingIdempotency   = errors.New("idempotency key is required")
	ErrTenantNotFound       = errors.New("tenant not found")
	ErrTenantSuspended      = errors.New("tenant is suspended")
	ErrForbiddenRole        = errors.New("insufficient finance role permission")
	ErrMissingTenantID      = errors.New("missing tenant_id in context")
	ErrMissingUserID        = errors.New("missing user_id in context")
	ErrInvalidPledgeInput   = errors.New("invalid donation pledge input")
	ErrDonationNotPaid      = errors.New("receipt is only available for PAID donations")
	ErrPlanUpgradeRequired  = errors.New("fitur ini memerlukan paket PRO atau ENTERPRISE")
)
