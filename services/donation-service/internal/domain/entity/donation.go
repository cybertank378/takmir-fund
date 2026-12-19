package entity

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/donation-service/internal/domain"
)

type CampaignStatus string

const (
	CampaignActive    CampaignStatus = "ACTIVE"
	CampaignCompleted CampaignStatus = "COMPLETED"
	CampaignArchived  CampaignStatus = "ARCHIVED"
)

type DonationStatus string

const (
	DonationPending DonationStatus = "PENDING"
	DonationPaid    DonationStatus = "PAID"
	DonationExpired DonationStatus = "EXPIRED"
	DonationFailed  DonationStatus = "FAILED"
)

// CanTransitionTo enforces the donation State Machine:
// only PENDING may transition to PAID, EXPIRED, or FAILED.
// Terminal states (PAID, EXPIRED, FAILED) cannot transition to another state.
func (s DonationStatus) CanTransitionTo(next DonationStatus) bool {
	if s != DonationPending {
		return false
	}
	switch next {
	case DonationPaid, DonationExpired, DonationFailed:
		return true
	default:
		return false
	}
}

type PaymentProviderName string

const (
	ProviderXendit   PaymentProviderName = "XENDIT"
	ProviderMidtrans PaymentProviderName = "MIDTRANS"
	ProviderMock     PaymentProviderName = "MOCK"
)

var slugRegex = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func NormalizeSlug(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if len(s) < 3 || len(s) > 120 || !slugRegex.MatchString(s) {
		return "", domain.ErrInvalidSlug
	}
	return s, nil
}

// FormatExternalID encodes tenant_id and donation_id into a deterministic PG external_id
// so incoming webhooks can resolve tenant_id before opening an RLS-scoped transaction.
func FormatExternalID(tenantID, donationID uuid.UUID) string {
	return fmt.Sprintf("don:%s:%s", tenantID.String(), donationID.String())
}

// ParseExternalID extracts (tenantID, donationID) from a formatted external_id.
func ParseExternalID(externalID string) (uuid.UUID, uuid.UUID, error) {
	parts := strings.Split(strings.TrimSpace(externalID), ":")
	if len(parts) != 3 || parts[0] != "don" {
		return uuid.Nil, uuid.Nil, domain.ErrInvalidExternalID
	}
	tenantID, err := uuid.Parse(parts[1])
	if err != nil || tenantID == uuid.Nil {
		return uuid.Nil, uuid.Nil, domain.ErrInvalidExternalID
	}
	donationID, err := uuid.Parse(parts[2])
	if err != nil || donationID == uuid.Nil {
		return uuid.Nil, uuid.Nil, domain.ErrInvalidExternalID
	}
	return tenantID, donationID, nil
}

// Campaign represents a mosque fundraising campaign linked to a ledger fund.
type Campaign struct {
	ID              uuid.UUID      `json:"id"`
	TenantID        uuid.UUID      `json:"tenant_id"`
	FundID          uuid.UUID      `json:"fund_id"`
	Title           string         `json:"title"`
	Slug            string         `json:"slug"`
	TargetAmount    int64          `json:"target_amount"`    // Rupiah integer (int64)
	CollectedAmount int64          `json:"collected_amount"` // Rupiah integer (int64)
	StartAt         time.Time      `json:"start_at"`
	EndAt           *time.Time     `json:"end_at,omitempty"`
	Status          CampaignStatus `json:"status"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

// Donation represents a public digital donation (QRIS/VA).
type Donation struct {
	ID              uuid.UUID           `json:"id"`
	TenantID        uuid.UUID           `json:"tenant_id"`
	CampaignID      *uuid.UUID          `json:"campaign_id,omitempty"`
	FundID          uuid.UUID           `json:"fund_id"`
	ExternalID      string              `json:"external_id"`
	IdempotencyKey  string              `json:"idempotency_key"`
	DonorName       string              `json:"donor_name"`
	DonorPhone      *string             `json:"-"` // PII: never serialize publicly or log
	IsAnonymous     bool                `json:"is_anonymous"`
	Amount          int64               `json:"amount"`    // Rupiah integer (int64)
	AdminFee        int64               `json:"admin_fee"` // Rupiah integer (int64)
	PaymentMethod   string              `json:"payment_method"`
	PaymentProvider PaymentProviderName `json:"payment_provider"`
	PaymentURL      string              `json:"payment_url,omitempty"`
	Status          DonationStatus      `json:"status"`
	PaidAt          *time.Time          `json:"paid_at,omitempty"`
	ExpiresAt       time.Time           `json:"expires_at"`
	CreatedAt       time.Time           `json:"created_at"`
}

// DonationReceipt is the official digital receipt payload for a donor.
type DonationReceipt struct {
	ReceiptNumber    string              `json:"receipt_number"`
	DonationID       uuid.UUID           `json:"donation_id"`
	TenantID         uuid.UUID           `json:"tenant_id"`
	CampaignID       *uuid.UUID          `json:"campaign_id,omitempty"`
	CampaignTitle    string              `json:"campaign_title,omitempty"`
	FundID           uuid.UUID           `json:"fund_id"`
	DonorName        string              `json:"donor_name"`
	IsAnonymous      bool                `json:"is_anonymous"`
	Amount           int64               `json:"amount"`     // Rupiah integer (int64)
	AdminFee         int64               `json:"admin_fee"`  // Rupiah integer (int64)
	NetAmount        int64               `json:"net_amount"` // Rupiah integer (int64)
	PaymentMethod    string              `json:"payment_method"`
	PaymentProvider  PaymentProviderName `json:"payment_provider"`
	Status           DonationStatus      `json:"status"`
	PaidAt           *time.Time          `json:"paid_at,omitempty"`
	IssuedAt         time.Time           `json:"issued_at"`
	VerificationCode string              `json:"verification_code"`
}

type PledgeFrequency string

const (
	PledgeWeekly  PledgeFrequency = "WEEKLY"
	PledgeMonthly PledgeFrequency = "MONTHLY"
	PledgeYearly  PledgeFrequency = "YEARLY"
)

func (f PledgeFrequency) IsValid() bool {
	switch f {
	case PledgeWeekly, PledgeMonthly, PledgeYearly:
		return true
	default:
		return false
	}
}

type PledgeStatus string

const (
	PledgeActive    PledgeStatus = "ACTIVE"
	PledgePaused    PledgeStatus = "PAUSED"
	PledgeCompleted PledgeStatus = "COMPLETED"
	PledgeCanceled  PledgeStatus = "CANCELED"
)

// DonationPledge represents a recurring donation commitment (weekly/monthly/yearly, int64 Rupiah).
type DonationPledge struct {
	ID             uuid.UUID       `json:"id"`
	TenantID       uuid.UUID       `json:"tenant_id"`
	FundID         uuid.UUID       `json:"fund_id"`
	CampaignID     *uuid.UUID      `json:"campaign_id,omitempty"`
	IdempotencyKey *string         `json:"idempotency_key,omitempty"`
	DonorName      string          `json:"donor_name"`
	DonorPhone     *string         `json:"-"` // PII: never serialize publicly
	DonorEmail     *string         `json:"-"` // PII: never serialize publicly
	Amount         int64           `json:"amount"` // Rupiah integer (int64)
	Frequency      PledgeFrequency `json:"frequency"`
	NextDueDate    time.Time       `json:"next_due_date"`
	Status         PledgeStatus    `json:"status"`
	Notes          string          `json:"notes,omitempty"`
	CreatedBy      *uuid.UUID      `json:"created_by,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}
