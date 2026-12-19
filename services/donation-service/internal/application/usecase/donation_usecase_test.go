package usecase_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/donation-service/internal/application/port"
	"github.com/masjidfin/backend/services/donation-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/donation-service/internal/domain"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

type fakeDonationRepo struct {
	donations map[uuid.UUID]entity.Donation
	campaigns map[uuid.UUID]entity.Campaign
	pledges   []entity.DonationPledge
}

func (r *fakeDonationRepo) CreateCampaign(_ context.Context, c entity.Campaign) (*entity.Campaign, error) {
	r.campaigns[c.ID] = c
	return &c, nil
}
func (r *fakeDonationRepo) ListCampaigns(_ context.Context, _ bool) ([]entity.Campaign, error) {
	return nil, nil
}
func (r *fakeDonationRepo) GetCampaign(_ context.Context, id uuid.UUID) (*entity.Campaign, error) {
	c, ok := r.campaigns[id]
	if !ok {
		return nil, domain.ErrCampaignNotFound
	}
	return &c, nil
}
func (r *fakeDonationRepo) CreateDonation(_ context.Context, d entity.Donation) (*entity.Donation, error) {
	r.donations[d.ID] = d
	return &d, nil
}
func (r *fakeDonationRepo) GetDonationByID(_ context.Context, id uuid.UUID) (*entity.Donation, string, error) {
	d, ok := r.donations[id]
	if !ok {
		return nil, "", domain.ErrDonationNotFound
	}
	var title string
	if d.CampaignID != nil {
		if c, exists := r.campaigns[*d.CampaignID]; exists {
			title = c.Title
		}
	}
	return &d, title, nil
}
func (r *fakeDonationRepo) ProcessPaymentWebhook(_ context.Context, _ port.ProcessWebhookParams) (port.ProcessWebhookResult, error) {
	return port.ProcessWebhookResult{}, nil
}
func (r *fakeDonationRepo) ListPledges(_ context.Context, status string) ([]entity.DonationPledge, error) {
	var out []entity.DonationPledge
	for _, p := range r.pledges {
		if status == "" || string(p.Status) == status {
			out = append(out, p)
		}
	}
	return out, nil
}
func (r *fakeDonationRepo) CreatePledge(_ context.Context, p entity.DonationPledge) (*entity.DonationPledge, error) {
	r.pledges = append(r.pledges, p)
	return &p, nil
}

func TestDonationReceiptAndRecurringPledges(t *testing.T) {
	tenantID := uuid.Must(uuid.NewV7())
	userID := uuid.Must(uuid.NewV7())
	fundID := uuid.Must(uuid.NewV7())
	campID := uuid.Must(uuid.NewV7())
	paidID := uuid.Must(uuid.NewV7())
	pendingID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()

	repo := &fakeDonationRepo{
		campaigns: map[uuid.UUID]entity.Campaign{
			campID: {ID: campID, TenantID: tenantID, FundID: fundID, Title: "Wakaf Renovasi Kubah"},
		},
		donations: map[uuid.UUID]entity.Donation{
			paidID: {
				ID:              paidID,
				TenantID:        tenantID,
				CampaignID:      &campID,
				FundID:          fundID,
				ExternalID:      entity.FormatExternalID(tenantID, paidID),
				DonorName:       "H. Ahmad",
				Amount:          500_000,
				AdminFee:        4_500,
				PaymentMethod:   "QRIS",
				PaymentProvider: entity.ProviderXendit,
				Status:          entity.DonationPaid,
				PaidAt:          &now,
				CreatedAt:       now,
			},
			pendingID: {
				ID:       pendingID,
				TenantID: tenantID,
				FundID:   fundID,
				Amount:   100_000,
				Status:   entity.DonationPending,
			},
		},
	}

	uc := usecase.NewDonationUseCase(repo, nil, nil, entity.ProviderMock)
	ctx := tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), userID)

	// 1. Receipt rejected for PENDING donation
	if _, err := uc.GetDonationReceipt(ctx, pendingID); !errors.Is(err, domain.ErrDonationNotPaid) {
		t.Fatalf("expected ErrDonationNotPaid, got %v", err)
	}

	// 2. Receipt returned for PAID donation with int64 net_amount
	receipt, err := uc.GetDonationReceipt(ctx, paidID)
	if err != nil {
		t.Fatalf("GetDonationReceipt: %v", err)
	}
	if receipt.NetAmount != 495_500 || receipt.CampaignTitle != "Wakaf Renovasi Kubah" || receipt.ReceiptNumber == "" {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}

	// 3. Create & List recurring pledges (int64 Rupiah, WEEKLY/MONTHLY/YEARLY)
	if _, err := uc.CreatePledge(ctx, usecase.CreatePledgeInput{
		FundID:    fundID,
		DonorName: "H. Sulaiman",
		Amount:    250_000,
		Frequency: "DAILY",
	}); !errors.Is(err, domain.ErrInvalidPledgeInput) {
		t.Fatalf("expected ErrInvalidPledgeInput for DAILY, got %v", err)
	}

	pledge, err := uc.CreatePledge(ctx, usecase.CreatePledgeInput{
		IdempotencyKey: "pledge-1",
		FundID:         fundID,
		DonorName:      "H. Sulaiman",
		Amount:         250_000,
		Frequency:      entity.PledgeMonthly,
		Notes:          "Infaq rutin setiap tanggal 25",
	})
	if err != nil || pledge.Amount != 250_000 || pledge.Frequency != entity.PledgeMonthly {
		t.Fatalf("CreatePledge = (%+v, %v)", pledge, err)
	}

	pledges, err := uc.ListPledges(ctx, "ACTIVE")
	if err != nil || len(pledges) != 1 {
		t.Fatalf("ListPledges = (%+v, %v)", pledges, err)
	}
}

type fakeDonationTenantClient struct {
	planCode           string
	subscriptionStatus string
	roles              map[uuid.UUID]string
}

func (f *fakeDonationTenantClient) GetTenantBySlug(_ context.Context, slug string) (port.ResolvedTenant, error) {
	return port.ResolvedTenant{TenantID: uuid.Must(uuid.NewV7()), Slug: slug, Status: "ACTIVE"}, nil
}

func (f *fakeDonationTenantClient) GetTenantPlan(_ context.Context, _ uuid.UUID) (port.TenantPlan, error) {
	return port.TenantPlan{PlanCode: f.planCode, SubscriptionStatus: f.subscriptionStatus}, nil
}

func (f *fakeDonationTenantClient) VerifyMembership(_ context.Context, _, userID uuid.UUID) (port.FinanceMembership, error) {
	role, ok := f.roles[userID]
	return port.FinanceMembership{IsMember: ok, IsActive: ok, FinanceRole: role}, nil
}

func TestRecurringPledgesPlanGating(t *testing.T) {
	tenantID := uuid.Must(uuid.NewV7())
	ownerID := uuid.Must(uuid.NewV7())
	fundID := uuid.Must(uuid.NewV7())
	ctx := tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), ownerID)

	newUC := func(plan, status string) *usecase.DonationUseCase {
		repo := &fakeDonationRepo{
			campaigns: map[uuid.UUID]entity.Campaign{},
			donations: map[uuid.UUID]entity.Donation{},
		}
		tc := &fakeDonationTenantClient{
			planCode:           plan,
			subscriptionStatus: status,
			roles:              map[uuid.UUID]string{ownerID: "OWNER"},
		}
		return usecase.NewDonationUseCase(repo, tc, nil, entity.ProviderMock)
	}

	// 1. FREE plan blocked with ErrPlanUpgradeRequired
	freeUC := newUC("FREE", "ACTIVE")
	if _, err := freeUC.ListPledges(ctx, ""); !errors.Is(err, domain.ErrPlanUpgradeRequired) {
		t.Fatalf("FREE ListPledges = %v, want ErrPlanUpgradeRequired", err)
	}
	if _, err := freeUC.CreatePledge(ctx, usecase.CreatePledgeInput{
		FundID: fundID, DonorName: "H. Ali", Amount: 100_000, Frequency: entity.PledgeMonthly,
	}); !errors.Is(err, domain.ErrPlanUpgradeRequired) {
		t.Fatalf("FREE CreatePledge = %v, want ErrPlanUpgradeRequired", err)
	}

	// 2. PRO CANCELED blocked
	canceledUC := newUC("PRO", "CANCELED")
	if _, err := canceledUC.ListPledges(ctx, ""); !errors.Is(err, domain.ErrPlanUpgradeRequired) {
		t.Fatalf("PRO CANCELED ListPledges = %v, want ErrPlanUpgradeRequired", err)
	}

	// 3. PRO ACTIVE & ENTERPRISE ACTIVE succeed
	for _, plan := range []string{"PRO", "ENTERPRISE"} {
		entitledUC := newUC(plan, "ACTIVE")
		if _, err := entitledUC.ListPledges(ctx, ""); err != nil {
			t.Fatalf("%s ListPledges = %v, want nil", plan, err)
		}
		if _, err := entitledUC.CreatePledge(ctx, usecase.CreatePledgeInput{
			FundID: fundID, DonorName: "H. Ali", Amount: 100_000, Frequency: entity.PledgeMonthly,
		}); err != nil {
			t.Fatalf("%s CreatePledge = %v, want nil", plan, err)
		}
	}
}
