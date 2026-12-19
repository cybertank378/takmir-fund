package port

import (
	"context"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

// ResolvedTenant holds public tenant metadata returned by tenant-iam-service GetTenantBySlug.
type ResolvedTenant struct {
	TenantID uuid.UUID
	Slug     string
	Status   string
}

// FinanceMembership represents a user's finance role from tenant-iam-service.
type FinanceMembership struct {
	IsMember    bool
	IsActive    bool
	FinanceRole string
}

// TenantPlan represents the SaaS subscription plan & status from tenant-iam-service.
type TenantPlan struct {
	PlanCode           string // FREE, PRO, ENTERPRISE
	SubscriptionStatus string // ACTIVE, TRIAL, PAST_DUE, CANCELED
}

// TenantClient calls tenant-iam-service over gRPC.
type TenantClient interface {
	GetTenantBySlug(ctx context.Context, slug string) (ResolvedTenant, error)
	GetTenantPlan(ctx context.Context, tenantID uuid.UUID) (TenantPlan, error)
	VerifyMembership(ctx context.Context, tenantID, userID uuid.UUID) (FinanceMembership, error)
}

// ProcessWebhookParams holds parameters for atomic idempotent webhook processing.
type ProcessWebhookParams struct {
	Provider        entity.PaymentProviderName
	EventID         string
	ExternalID      string
	Status          entity.DonationStatus
	AdminFee        int64
	RawPayload      []byte
	OutboxEventType string
}

// ProcessWebhookResult reports whether a webhook event was newly applied or skipped as duplicate.
type ProcessWebhookResult struct {
	Duplicate  bool
	DonationID uuid.UUID
	Status     entity.DonationStatus
}

// DonationRepository defines RLS-enforced persistence operations on donation_db.
type DonationRepository interface {
	CreateCampaign(ctx context.Context, c entity.Campaign) (*entity.Campaign, error)
	ListCampaigns(ctx context.Context, activeOnly bool) ([]entity.Campaign, error)
	GetCampaign(ctx context.Context, campaignID uuid.UUID) (*entity.Campaign, error)

	// CreateDonation idempotently inserts a PENDING donation (returns existing if idempotency_key matches).
	CreateDonation(ctx context.Context, d entity.Donation) (*entity.Donation, error)

	// GetDonationByID returns a single donation (RLS-enforced) with optional campaign title for receipt generation.
	GetDonationByID(ctx context.Context, donationID uuid.UUID) (*entity.Donation, string, error)

	// ProcessPaymentWebhook atomically logs payment_webhook_logs (ON CONFLICT DO NOTHING),
	// locks donations FOR UPDATE, updates status & campaigns.collected_amount, and writes
	// `masjidfin.donation.paid` into outbox_events when transitioning to PAID.
	ProcessPaymentWebhook(ctx context.Context, params ProcessWebhookParams) (ProcessWebhookResult, error)

	// Recurring donation pledges (RLS-enforced).
	ListPledges(ctx context.Context, status string) ([]entity.DonationPledge, error)
	CreatePledge(ctx context.Context, p entity.DonationPledge) (*entity.DonationPledge, error)
}
