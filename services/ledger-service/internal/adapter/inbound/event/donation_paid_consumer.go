package event

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
)

const (
	SubjectDonationPaid = "masjidfin.donation.paid"
	DurableDonationAuto = "ledger-donation-paid-recorder"
)

var systemDonationActorID = uuid.MustParse("00000000-0000-7000-8000-000000000001")

type donationPaidPayload struct {
	DonationID    string `json:"donation_id"`
	TenantID      string `json:"tenant_id"`
	FundID        string `json:"fund_id"`
	CampaignTitle string `json:"campaign_title"`
	DonorName     string `json:"donor_name"`
	Amount        int64  `json:"amount"`
	PaymentMethod string `json:"payment_method"`
	PaidAt        string `json:"paid_at"`
}

// DonationPaidConsumer listens to `masjidfin.donation.paid` and automatically records
// an idempotent double-entry income journal (`idempotency_key = "donation:" + donation_id`).
type DonationPaidConsumer struct {
	uc  *usecase.LedgerUseCase
	log *slog.Logger
}

func NewDonationPaidConsumer(uc *usecase.LedgerUseCase, log *slog.Logger) *DonationPaidConsumer {
	if log == nil {
		log = slog.Default()
	}
	return &DonationPaidConsumer{uc: uc, log: log}
}

func (c *DonationPaidConsumer) Start(ctx context.Context, client *messaging.Client) (jetstream.ConsumeContext, error) {
	return client.Consume(ctx, messaging.ConsumerConfig{
		StreamName:    messaging.DefaultStreamName,
		DurableName:   DurableDonationAuto,
		FilterSubject: SubjectDonationPaid,
	}, c.HandleMessage)
}

func (c *DonationPaidConsumer) HandleMessage(ctx context.Context, msg jetstream.Msg) error {
	var p donationPaidPayload
	if err := json.Unmarshal(msg.Data(), &p); err != nil {
		c.log.Error("invalid donation.paid payload", slog.String("error", err.Error()))
		return nil
	}

	tenantID, err := uuid.Parse(p.TenantID)
	if err != nil || tenantID == uuid.Nil {
		return nil
	}
	donationID, err := uuid.Parse(p.DonationID)
	if err != nil || donationID == uuid.Nil {
		return nil
	}
	fundID, err := uuid.Parse(p.FundID)
	if err != nil || fundID == uuid.Nil {
		return nil
	}

	scopedCtx := tenantctx.WithRole(
		tenantctx.WithUserID(
			tenantctx.WithTenantID(ctx, tenantID),
			systemDonationActorID,
		),
		tenantctx.RoleSuperAdmin,
	)

	funds, err := c.uc.ListFunds(scopedCtx)
	if err != nil {
		return fmt.Errorf("list funds for donation auto-journal: %w", err)
	}
	var targetFund *entity.Fund
	for i := range funds {
		if funds[i].ID == fundID {
			targetFund = &funds[i]
			break
		}
	}
	if targetFund == nil {
		return fmt.Errorf("fund %s not found for tenant %s", fundID, tenantID)
	}

	accounts, err := c.uc.ListAccounts(scopedCtx)
	if err != nil {
		return fmt.Errorf("list accounts for donation auto-journal: %w", err)
	}
	accByCode := make(map[string]uuid.UUID, len(accounts))
	for _, a := range accounts {
		accByCode[a.Code] = a.ID
	}

	cashCode := "1102"
	revCode := "4101"
	if targetFund.RestrictionType == entity.RestrictionRestricted {
		cashCode = "1103"
		if targetFund.Code == "ZKT" {
			revCode = "4201"
		} else {
			revCode = "4202"
		}
	}

	cashID, okCash := accByCode[cashCode]
	revID, okRev := accByCode[revCode]
	if !okCash || !okRev {
		return fmt.Errorf("default ISAK 35 accounts (%s, %s) missing for tenant %s", cashCode, revCode, tenantID)
	}

	txDate := time.Now().UTC()
	if p.PaidAt != "" {
		if parsed, err := time.Parse(time.RFC3339, p.PaidAt); err == nil {
			txDate = parsed
		}
	}

	desc := fmt.Sprintf("Donasi %s via %s dari %s", targetFund.Name, p.PaymentMethod, p.DonorName)
	if p.CampaignTitle != "" {
		desc = fmt.Sprintf("Donasi %s (%s) via %s", p.CampaignTitle, p.DonorName, p.PaymentMethod)
	}

	entry, err := c.uc.RecordIncome(scopedCtx, usecase.RecordIncomeInput{
		IdempotencyKey:   "donation:" + donationID.String(),
		TransactionDate:  txDate,
		FundID:           fundID,
		CashAccountID:    cashID,
		RevenueAccountID: revID,
		Amount:           p.Amount,
		Description:      desc,
		SourceType:       entity.SourceDonation,
		SourceID:         &donationID,
	})
	if err != nil {
		return fmt.Errorf("record automatic donation journal: %w", err)
	}

	c.log.Info("recorded automatic donation journal",
		slog.String("tenant_id", tenantID.String()),
		slog.String("donation_id", donationID.String()),
		slog.String("journal_entry_id", entry.ID.String()),
	)
	return nil
}
