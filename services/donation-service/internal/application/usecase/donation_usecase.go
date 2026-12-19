package usecase

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/donation-service/internal/adapter/outbound/payment"
	"github.com/masjidfin/backend/services/donation-service/internal/application/port"
	"github.com/masjidfin/backend/services/donation-service/internal/domain"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

// EventDonationPaid is published via Outbox and consumed by ledger-service for automatic journaling.
const EventDonationPaid = "masjidfin.donation.paid"

type CreateCampaignInput struct {
	FundID       uuid.UUID
	Title        string
	Slug         string
	TargetAmount int64
	StartAt      *time.Time
	EndAt        *time.Time
}

type CreatePledgeInput struct {
	IdempotencyKey string
	FundID         uuid.UUID
	CampaignID     *uuid.UUID
	DonorName      string
	DonorPhone     *string
	DonorEmail     *string
	Amount         int64
	Frequency      entity.PledgeFrequency
	NextDueDate    time.Time
	Notes          string
}

type InitiateDonationInput struct {
	TenantSlug     string
	IdempotencyKey string
	CampaignID     *uuid.UUID
	FundID         *uuid.UUID
	DonorName      string
	DonorPhone     *string
	IsAnonymous    bool
	Amount         int64
	PaymentMethod  string
	Provider       entity.PaymentProviderName
}

// DonationUseCase orchestrates campaign management, public donation initiation, and payment webhooks.
type DonationUseCase struct {
	repo            port.DonationRepository
	tenantClient    port.TenantClient
	providers       map[entity.PaymentProviderName]payment.Provider
	defaultProvider entity.PaymentProviderName
}

func NewDonationUseCase(
	repo port.DonationRepository,
	tenantClient port.TenantClient,
	providers map[entity.PaymentProviderName]payment.Provider,
	defaultProvider entity.PaymentProviderName,
) *DonationUseCase {
	return &DonationUseCase{
		repo:            repo,
		tenantClient:    tenantClient,
		providers:       providers,
		defaultProvider: defaultProvider,
	}
}

func (uc *DonationUseCase) CreateCampaign(ctx context.Context, in CreateCampaignInput) (*entity.Campaign, error) {
	tenantID, err := uc.requireWriterRole(ctx)
	if err != nil {
		return nil, err
	}
	if in.FundID == uuid.Nil {
		return nil, domain.ErrCampaignNotFound
	}
	slug, err := entity.NormalizeSlug(in.Slug)
	if err != nil {
		return nil, err
	}
	if in.TargetAmount < 0 {
		return nil, domain.ErrInvalidAmount
	}

	startAt := time.Now().UTC()
	if in.StartAt != nil && !in.StartAt.IsZero() {
		startAt = in.StartAt.UTC()
	}

	return uc.repo.CreateCampaign(ctx, entity.Campaign{
		ID:           uuid.Must(uuid.NewV7()),
		TenantID:     tenantID,
		FundID:       in.FundID,
		Title:        strings.TrimSpace(in.Title),
		Slug:         slug,
		TargetAmount: in.TargetAmount,
		StartAt:      startAt,
		EndAt:        in.EndAt,
		Status:       entity.CampaignActive,
	})
}

func (uc *DonationUseCase) ListCampaigns(ctx context.Context) ([]entity.Campaign, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	return uc.repo.ListCampaigns(ctx, false)
}

func (uc *DonationUseCase) ListPublicCampaigns(ctx context.Context, tenantSlug string) ([]entity.Campaign, error) {
	tenantID, err := uc.resolveActiveTenantID(ctx, tenantSlug)
	if err != nil {
		return nil, err
	}
	return uc.repo.ListCampaigns(tenantctx.WithTenantID(ctx, tenantID), true)
}

func (uc *DonationUseCase) InitiatePublicDonation(ctx context.Context, in InitiateDonationInput) (*entity.Donation, error) {
	if strings.TrimSpace(in.IdempotencyKey) == "" {
		return nil, domain.ErrMissingIdempotency
	}
	if in.Amount <= 0 {
		return nil, domain.ErrInvalidAmount
	}

	tenantID, err := uc.resolveActiveTenantID(ctx, in.TenantSlug)
	if err != nil {
		return nil, err
	}
	scopedCtx := tenantctx.WithTenantID(ctx, tenantID)

	var fundID uuid.UUID
	if in.CampaignID != nil && *in.CampaignID != uuid.Nil {
		camp, err := uc.repo.GetCampaign(scopedCtx, *in.CampaignID)
		if err != nil {
			return nil, err
		}
		if camp.Status != entity.CampaignActive {
			return nil, domain.ErrCampaignInactive
		}
		fundID = camp.FundID
	} else if in.FundID != nil && *in.FundID != uuid.Nil {
		fundID = *in.FundID
	} else {
		return nil, domain.ErrCampaignNotFound
	}

	providerName := in.Provider
	if providerName == "" {
		providerName = uc.defaultProvider
	}
	provider, ok := uc.providers[providerName]
	if !ok {
		return nil, domain.ErrUnsupportedProvider
	}

	donorName := strings.TrimSpace(in.DonorName)
	if in.IsAnonymous || donorName == "" {
		donorName = "Hamba Allah"
	}
	payMethod := strings.ToUpper(strings.TrimSpace(in.PaymentMethod))
	if payMethod == "" {
		payMethod = "QRIS"
	}

	donationID := uuid.Must(uuid.NewV7())
	externalID := entity.FormatExternalID(tenantID, donationID)

	inv, err := provider.CreateInvoice(ctx, payment.CreateInvoiceRequest{
		ExternalID:    externalID,
		Amount:        in.Amount,
		DonorName:     donorName,
		PaymentMethod: payMethod,
		Description:   fmt.Sprintf("Donasi Masjid (%s)", in.TenantSlug),
	})
	if err != nil {
		return nil, fmt.Errorf("create PG invoice: %w", err)
	}

	return uc.repo.CreateDonation(scopedCtx, entity.Donation{
		ID:              donationID,
		TenantID:        tenantID,
		CampaignID:      in.CampaignID,
		FundID:          fundID,
		ExternalID:      externalID,
		IdempotencyKey:  in.IdempotencyKey,
		DonorName:       donorName,
		DonorPhone:      in.DonorPhone,
		IsAnonymous:     in.IsAnonymous,
		Amount:          in.Amount,
		AdminFee:        inv.AdminFee,
		PaymentMethod:   payMethod,
		PaymentProvider: providerName,
		PaymentURL:      inv.PaymentURL,
		Status:          entity.DonationPending,
		ExpiresAt:       time.Now().UTC().Add(24 * time.Hour),
	})
}

func (uc *DonationUseCase) HandlePaymentWebhook(
	ctx context.Context,
	providerName entity.PaymentProviderName,
	headers http.Header,
	body []byte,
) (port.ProcessWebhookResult, error) {
	provider, ok := uc.providers[providerName]
	if !ok {
		return port.ProcessWebhookResult{}, domain.ErrUnsupportedProvider
	}

	ev, err := provider.VerifyAndParseWebhook(headers, body)
	if err != nil {
		return port.ProcessWebhookResult{}, err
	}

	tenantID, _, err := entity.ParseExternalID(ev.ExternalID)
	if err != nil {
		return port.ProcessWebhookResult{}, err
	}

	scopedCtx := tenantctx.WithTenantID(ctx, tenantID)
	return uc.repo.ProcessPaymentWebhook(scopedCtx, port.ProcessWebhookParams{
		Provider:        providerName,
		EventID:         ev.EventID,
		ExternalID:      ev.ExternalID,
		Status:          ev.Status,
		AdminFee:        ev.AdminFee,
		RawPayload:      ev.RawPayload,
		OutboxEventType: EventDonationPaid,
	})
}

// GetDonationReceipt returns the official digital receipt payload for a donation (RLS-enforced).
func (uc *DonationUseCase) GetDonationReceipt(ctx context.Context, donationID uuid.UUID) (*entity.DonationReceipt, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	if donationID == uuid.Nil {
		return nil, domain.ErrDonationNotFound
	}
	don, campaignTitle, err := uc.repo.GetDonationByID(ctx, donationID)
	if err != nil {
		return nil, err
	}
	if don.Status != entity.DonationPaid {
		return nil, domain.ErrDonationNotPaid
	}
	donorName := don.DonorName
	if don.IsAnonymous || strings.TrimSpace(donorName) == "" {
		donorName = "Hamba Allah"
	}
	netAmount := don.Amount - don.AdminFee
	if netAmount < 0 {
		netAmount = 0
	}
	ts := don.CreatedAt
	if don.PaidAt != nil {
		ts = *don.PaidAt
	}
	idStr := strings.ReplaceAll(don.ID.String(), "-", "")
	shortCode := strings.ToUpper(idStr[len(idStr)-8:])

	return &entity.DonationReceipt{
		ReceiptNumber:    fmt.Sprintf("KWT-%s-%s", ts.UTC().Format("20060102"), shortCode),
		DonationID:       don.ID,
		TenantID:         don.TenantID,
		CampaignID:       don.CampaignID,
		CampaignTitle:    campaignTitle,
		FundID:           don.FundID,
		DonorName:        donorName,
		IsAnonymous:      don.IsAnonymous,
		Amount:           don.Amount,
		AdminFee:         don.AdminFee,
		NetAmount:        netAmount,
		PaymentMethod:    don.PaymentMethod,
		PaymentProvider:  don.PaymentProvider,
		Status:           don.Status,
		PaidAt:           don.PaidAt,
		IssuedAt:         time.Now().UTC(),
		VerificationCode: don.ExternalID,
	}, nil
}

// ListPledges returns recurring donation pledges for the current tenant (PRO/ENTERPRISE).
func (uc *DonationUseCase) ListPledges(ctx context.Context, status string) ([]entity.DonationPledge, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return nil, domain.ErrMissingTenantID
	}
	if err := uc.requireProOrEnterprise(ctx, tenantID, "Fitur Ikrar Donasi Rutin memerlukan paket PRO atau ENTERPRISE."); err != nil {
		return nil, err
	}
	st := strings.ToUpper(strings.TrimSpace(status))
	if st != "" && st != string(entity.PledgeActive) && st != string(entity.PledgePaused) &&
		st != string(entity.PledgeCompleted) && st != string(entity.PledgeCanceled) {
		return nil, domain.ErrInvalidPledgeInput
	}
	return uc.repo.ListPledges(ctx, st)
}

// CreatePledge creates a recurring donation pledge (weekly/monthly/yearly, int64 Rupiah, PRO/ENTERPRISE).
func (uc *DonationUseCase) CreatePledge(ctx context.Context, in CreatePledgeInput) (*entity.DonationPledge, error) {
	tenantID, err := uc.requireWriterRole(ctx)
	if err != nil {
		return nil, err
	}
	if err := uc.requireProOrEnterprise(ctx, tenantID, "Fitur Ikrar Donasi Rutin memerlukan paket PRO atau ENTERPRISE."); err != nil {
		return nil, err
	}
	if in.FundID == uuid.Nil {
		return nil, domain.ErrInvalidPledgeInput
	}
	if in.Amount <= 0 {
		return nil, domain.ErrInvalidAmount
	}
	donorName := strings.TrimSpace(in.DonorName)
	if donorName == "" {
		return nil, domain.ErrInvalidPledgeInput
	}
	freq := entity.PledgeFrequency(strings.ToUpper(strings.TrimSpace(string(in.Frequency))))
	if !freq.IsValid() {
		return nil, domain.ErrInvalidPledgeInput
	}
	nextDue := in.NextDueDate
	if nextDue.IsZero() {
		now := time.Now().UTC()
		switch freq {
		case entity.PledgeWeekly:
			nextDue = now.AddDate(0, 0, 7)
		case entity.PledgeMonthly:
			nextDue = now.AddDate(0, 1, 0)
		case entity.PledgeYearly:
			nextDue = now.AddDate(1, 0, 0)
		}
	}
	nextDue = time.Date(nextDue.Year(), nextDue.Month(), nextDue.Day(), 0, 0, 0, 0, time.UTC)

	var idemPtr *string
	if k := strings.TrimSpace(in.IdempotencyKey); k != "" {
		idemPtr = &k
	}
	var createdBy *uuid.UUID
	if uid, ok := tenantctx.UserID(ctx); ok && uid != uuid.Nil {
		u := uid
		createdBy = &u
	}

	return uc.repo.CreatePledge(ctx, entity.DonationPledge{
		ID:             uuid.Must(uuid.NewV7()),
		TenantID:       tenantID,
		FundID:         in.FundID,
		CampaignID:     in.CampaignID,
		IdempotencyKey: idemPtr,
		DonorName:      donorName,
		DonorPhone:     in.DonorPhone,
		DonorEmail:     in.DonorEmail,
		Amount:         in.Amount,
		Frequency:      freq,
		NextDueDate:    nextDue,
		Status:         entity.PledgeActive,
		Notes:          strings.TrimSpace(in.Notes),
		CreatedBy:      createdBy,
	})
}

func (uc *DonationUseCase) resolveActiveTenantID(ctx context.Context, slug string) (uuid.UUID, error) {
	if tid, ok := tenantctx.TenantID(ctx); ok && uc.tenantClient == nil {
		return tid, nil
	}
	if uc.tenantClient == nil {
		return uuid.Nil, domain.ErrTenantNotFound
	}
	t, err := uc.tenantClient.GetTenantBySlug(ctx, slug)
	if err != nil {
		return uuid.Nil, err
	}
	if strings.ToUpper(t.Status) != "ACTIVE" {
		return uuid.Nil, domain.ErrTenantSuspended
	}
	return t.TenantID, nil
}

func (uc *DonationUseCase) requireWriterRole(ctx context.Context) (uuid.UUID, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return uuid.Nil, domain.ErrMissingTenantID
	}
	userID, ok := tenantctx.UserID(ctx)
	if !ok {
		return uuid.Nil, domain.ErrMissingUserID
	}
	if role, ok := tenantctx.Role(ctx); ok && role == tenantctx.RoleSuperAdmin {
		return tenantID, nil
	}
	if uc.tenantClient == nil {
		return tenantID, nil
	}
	m, err := uc.tenantClient.VerifyMembership(ctx, tenantID, userID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("verify membership: %w", err)
	}
	if !m.IsMember || !m.IsActive || (m.FinanceRole != "OWNER" && m.FinanceRole != "TREASURER") {
		return uuid.Nil, domain.ErrForbiddenRole
	}
	return tenantID, nil
}

func (uc *DonationUseCase) requireProOrEnterprise(ctx context.Context, tenantID uuid.UUID, msg string) error {
	if uc.tenantClient == nil {
		return nil
	}
	plan, err := uc.tenantClient.GetTenantPlan(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("get tenant plan: %w", err)
	}
	code := strings.ToUpper(strings.TrimSpace(plan.PlanCode))
	status := strings.ToUpper(strings.TrimSpace(plan.SubscriptionStatus))
	if status == "" {
		status = "ACTIVE"
	}
	if (code != "PRO" && code != "ENTERPRISE") || (status != "ACTIVE" && status != "TRIAL") {
		return fmt.Errorf("%w: %s", domain.ErrPlanUpgradeRequired, msg)
	}
	return nil
}
