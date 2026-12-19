package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/port"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/service"
)

// DemoActiveTenantID is the deterministic UUID of the active demo mosque ("Masjid Agung Al-Ikhlas (Demo)").
var DemoActiveTenantID = uuid.MustParse("01950000-0000-7000-8000-000000000001")

// DemoUserTreasurerID is the deterministic UUID of the demo Treasurer persona.
var DemoUserTreasurerID = uuid.MustParse("01950000-0000-7000-8100-000000000004")

// SeedDemoTransactions idempotently seeds 3 POSTED journals + 1 PENDING_APPROVAL journal
// for the active demo tenant (01950000-0000-7000-8000-000000000001).
// All amounts use int64 Rupiah (never float). Duplicate runs are safely skipped via idempotency keys.
func (uc *LedgerUseCase) SeedDemoTransactions(ctx context.Context, tenantID uuid.UUID) error {
	if tenantID == uuid.Nil {
		return domain.ErrMissingTenantID
	}

	if err := uc.SeedDefaultISAK35(ctx, tenantID); err != nil {
		return fmt.Errorf("seed default ISAK 35 before demo journals: %w", err)
	}

	scoped := tenantctx.WithTenantID(ctx, tenantID)
	scoped = tenantctx.WithUserID(scoped, DemoUserTreasurerID)

	funds, err := uc.repo.ListFunds(scoped)
	if err != nil {
		return fmt.Errorf("list funds for demo seed: %w", err)
	}
	accounts, err := uc.repo.ListAccounts(scoped)
	if err != nil {
		return fmt.Errorf("list accounts for demo seed: %w", err)
	}

	fundByCode := make(map[string]uuid.UUID, len(funds))
	for _, f := range funds {
		fundByCode[f.Code] = f.ID
	}
	accByCode := make(map[string]uuid.UUID, len(accounts))
	for _, a := range accounts {
		accByCode[a.Code] = a.ID
	}

	oprFund, okOPR := fundByCode["OPR"]
	zktFund, okZKT := fundByCode["ZKT"]
	kasTunai, ok1101 := accByCode["1101"]
	bankTerikat, ok1103 := accByCode["1103"]
	revInfaq, ok4101 := accByCode["4101"]
	revZakat, ok4201 := accByCode["4201"]
	expOps, ok5101 := accByCode["5101"]
	if !okOPR || !okZKT || !ok1101 || !ok1103 || !ok4101 || !ok4201 || !ok5101 {
		return errors.New("required ISAK 35 default funds or accounts not found for demo seed")
	}

	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	type demoJournalSpec struct {
		idempotencyKey string
		entryNumber    string
		txDate         time.Time
		description    string
		fundID         uuid.UUID
		debitAccID     uuid.UUID
		creditAccID    uuid.UUID
		amount         int64
		status         entity.JournalStatus
	}

	specs := []demoJournalSpec{
		{
			idempotencyKey: "demo-seed-infaq-jumat",
			entryNumber:    "JE-DEMO-0001",
			txDate:         today.AddDate(0, 0, -2),
			description:    "Infaq Kotak Amal Sholat Jumat (Demo)",
			fundID:         oprFund,
			debitAccID:     kasTunai,
			creditAccID:    revInfaq,
			amount:         4_500_000,
			status:         entity.StatusPosted,
		},
		{
			idempotencyKey: "demo-seed-zakat-maal",
			entryNumber:    "JE-DEMO-0002",
			txDate:         today.AddDate(0, 0, -1),
			description:    "Penerimaan Zakat Maal Jamaah (Demo)",
			fundID:         zktFund,
			debitAccID:     bankTerikat,
			creditAccID:    revZakat,
			amount:         5_000_000,
			status:         entity.StatusPosted,
		},
		{
			idempotencyKey: "demo-seed-beban-listrik",
			entryNumber:    "JE-DEMO-0003",
			txDate:         today.AddDate(0, 0, -1),
			description:    "Pembayaran Beban Listrik Masjid (Demo)",
			fundID:         oprFund,
			debitAccID:     expOps,
			creditAccID:    kasTunai,
			amount:         650_000,
			status:         entity.StatusPosted,
		},
		{
			idempotencyKey: "demo-seed-renovasi-wudhu",
			entryNumber:    "JE-DEMO-0004",
			txDate:         today,
			description:    "Renovasi Tempat Wudhu (Menunggu Persetujuan Ketua DKM)",
			fundID:         oprFund,
			debitAccID:     expOps,
			creditAccID:    kasTunai,
			amount:         2_500_000,
			status:         entity.StatusPendingApproval,
		},
	}

	for _, s := range specs {
		entryID, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generate demo journal id: %w", err)
		}
		l1ID, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generate demo line1 id: %w", err)
		}
		l2ID, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generate demo line2 id: %w", err)
		}

		var postedAt *time.Time
		if s.status == entity.StatusPosted {
			t := now
			postedAt = &t
		}

		entry := entity.JournalEntry{
			ID:              entryID,
			TenantID:        tenantID,
			EntryNumber:     s.entryNumber,
			IdempotencyKey:  s.idempotencyKey,
			TransactionDate: s.txDate,
			Description:     s.description,
			SourceType:      entity.SourceManual,
			Status:          s.status,
			CreatedBy:       DemoUserTreasurerID,
			PostedAt:        postedAt,
			Lines: []entity.JournalLine{
				{
					ID:             l1ID,
					TenantID:       tenantID,
					JournalEntryID: entryID,
					AccountID:      s.debitAccID,
					FundID:         s.fundID,
					Debit:          s.amount,
					Credit:         0,
				},
				{
					ID:             l2ID,
					TenantID:       tenantID,
					JournalEntryID: entryID,
					AccountID:      s.creditAccID,
					FundID:         s.fundID,
					Debit:          0,
					Credit:         s.amount,
				},
			},
		}

		if err := service.ValidateJournalEntry(entry); err != nil {
			return fmt.Errorf("validate demo journal %s: %w", s.entryNumber, err)
		}

		var outboxEventType string
		var outboxPayload []byte
		if s.status == entity.StatusPosted {
			outboxEventType = EventJournalPosted
			outboxPayload, err = json.Marshal(map[string]any{
				"tenant_id":        tenantID.String(),
				"journal_entry_id": entry.ID.String(),
				"entry_number":     entry.EntryNumber,
				"transaction_date": entry.TransactionDate.Format("2006-01-02"),
				"description":      entry.Description,
				"source_type":      entry.SourceType,
				"lines":            entry.Lines,
			})
			if err != nil {
				return fmt.Errorf("marshal demo outbox payload: %w", err)
			}
		}

		if _, err := uc.repo.CreateJournal(scoped, port.CreateJournalParams{
			Entry:           entry,
			OutboxEventType: outboxEventType,
			OutboxPayload:   outboxPayload,
		}); err != nil {
			if errors.Is(err, domain.ErrDuplicateIdempotency) {
				continue
			}
			return fmt.Errorf("create demo journal %s: %w", s.entryNumber, err)
		}
	}

	return nil
}
