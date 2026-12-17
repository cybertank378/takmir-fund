package service_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/ledger-service/internal/domain"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/service"
)

func TestValidateJournalLines(t *testing.T) {
	tests := []struct {
		name    string
		lines   []entity.JournalLine
		wantErr error
	}{
		{
			name:    "empty lines",
			lines:   nil,
			wantErr: domain.ErrInsufficientLines,
		},
		{
			name:    "single line",
			lines:   []entity.JournalLine{{Debit: 10000}},
			wantErr: domain.ErrInsufficientLines,
		},
		{
			name: "negative debit",
			lines: []entity.JournalLine{
				{Debit: -10000},
				{Credit: 10000},
			},
			wantErr: domain.ErrInvalidLineAmount,
		},
		{
			name: "both debit and credit positive on one line",
			lines: []entity.JournalLine{
				{Debit: 10000, Credit: 5000},
				{Credit: 5000},
			},
			wantErr: domain.ErrInvalidLineAmount,
		},
		{
			name: "zero debit and credit",
			lines: []entity.JournalLine{
				{Debit: 0, Credit: 0},
				{Credit: 10000},
			},
			wantErr: domain.ErrInvalidLineAmount,
		},
		{
			name: "unbalanced debit and credit",
			lines: []entity.JournalLine{
				{Debit: 50000},
				{Credit: 49000},
			},
			wantErr: domain.ErrUnbalancedJournal,
		},
		{
			name: "balanced multi-line journal",
			lines: []entity.JournalLine{
				{Debit: 100000},
				{Credit: 60000},
				{Credit: 40000},
			},
			wantErr: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := service.ValidateJournalLines(tc.lines)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidateJournalLines() = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidateRestrictedFundBalance(t *testing.T) {
	zakat := entity.Fund{Code: "ZKT", RestrictionType: entity.RestrictionRestricted}
	opr := entity.Fund{Code: "OPR", RestrictionType: entity.RestrictionUnrestricted}

	if err := service.ValidateRestrictedFundBalance(zakat, 100000, 0); !errors.Is(err, domain.ErrInvalidAmount) {
		t.Fatalf("expected ErrInvalidAmount for zero expense, got %v", err)
	}
	if err := service.ValidateRestrictedFundBalance(zakat, 100000, -50); !errors.Is(err, domain.ErrInvalidAmount) {
		t.Fatalf("expected ErrInvalidAmount for negative expense, got %v", err)
	}
	if err := service.ValidateRestrictedFundBalance(zakat, 100000, 150000); !errors.Is(err, domain.ErrInsufficientFund) {
		t.Fatalf("expected ErrInsufficientFund for restricted fund overdraft, got %v", err)
	}
	if err := service.ValidateRestrictedFundBalance(zakat, 100000, 100000); err != nil {
		t.Fatalf("exact restricted balance should succeed, got %v", err)
	}
	if err := service.ValidateRestrictedFundBalance(opr, 0, 50000); err != nil {
		t.Fatalf("unrestricted fund should not trigger restricted overdraft, got %v", err)
	}
}

func TestLineBuildersAndReversal(t *testing.T) {
	tid := uuid.Must(uuid.NewV7())
	eid := uuid.Must(uuid.NewV7())
	fid := uuid.Must(uuid.NewV7())

	cash := entity.Account{ID: uuid.Must(uuid.NewV7()), AccountType: entity.AccountAsset}
	bank := entity.Account{ID: uuid.Must(uuid.NewV7()), AccountType: entity.AccountAsset}
	rev := entity.Account{ID: uuid.Must(uuid.NewV7()), AccountType: entity.AccountRevenue}
	exp := entity.Account{ID: uuid.Must(uuid.NewV7()), AccountType: entity.AccountExpense}

	// Income
	if _, err := service.BuildIncomeLines(tid, eid, fid, cash, rev, 0, nil); !errors.Is(err, domain.ErrInvalidAmount) {
		t.Fatalf("BuildIncomeLines zero amount = %v, want ErrInvalidAmount", err)
	}
	if _, err := service.BuildIncomeLines(tid, eid, fid, exp, rev, 10000, nil); !errors.Is(err, domain.ErrInvalidAccountType) {
		t.Fatalf("BuildIncomeLines wrong account type = %v, want ErrInvalidAccountType", err)
	}
	incLines, err := service.BuildIncomeLines(tid, eid, fid, cash, rev, 250000, nil)
	if err != nil || len(incLines) != 2 || incLines[0].Debit != 250000 || incLines[1].Credit != 250000 {
		t.Fatalf("unexpected income lines: %+v, err=%v", incLines, err)
	}

	// Expense
	if _, err := service.BuildExpenseLines(tid, eid, fid, exp, cash, -1, nil); !errors.Is(err, domain.ErrInvalidAmount) {
		t.Fatalf("BuildExpenseLines negative = %v, want ErrInvalidAmount", err)
	}
	if _, err := service.BuildExpenseLines(tid, eid, fid, rev, cash, 10000, nil); !errors.Is(err, domain.ErrInvalidAccountType) {
		t.Fatalf("BuildExpenseLines wrong type = %v, want ErrInvalidAccountType", err)
	}
	expLines, err := service.BuildExpenseLines(tid, eid, fid, exp, cash, 75000, nil)
	if err != nil || expLines[0].Debit != 75000 || expLines[1].Credit != 75000 {
		t.Fatalf("unexpected expense lines: %+v, err=%v", expLines, err)
	}

	// Transfer
	if _, err := service.BuildTransferLines(tid, eid, fid, cash, cash, 50000, nil); !errors.Is(err, domain.ErrInvalidTransfer) {
		t.Fatalf("BuildTransferLines same account = %v, want ErrInvalidTransfer", err)
	}
	if _, err := service.BuildTransferLines(tid, eid, fid, cash, exp, 50000, nil); !errors.Is(err, domain.ErrInvalidTransfer) {
		t.Fatalf("BuildTransferLines non-asset = %v, want ErrInvalidTransfer", err)
	}
	trfLines, err := service.BuildTransferLines(tid, eid, fid, cash, bank, 50000, nil)
	if err != nil || trfLines[0].AccountID != bank.ID || trfLines[0].Debit != 50000 || trfLines[1].AccountID != cash.ID || trfLines[1].Credit != 50000 {
		t.Fatalf("unexpected transfer lines: %+v, err=%v", trfLines, err)
	}

	// Reversal swaps debit & credit
	revEntryID := uuid.Must(uuid.NewV7())
	revLines, err := service.BuildReversalLines(tid, revEntryID, incLines)
	if err != nil {
		t.Fatalf("BuildReversalLines: %v", err)
	}
	if revLines[0].Credit != 250000 || revLines[0].Debit != 0 || revLines[1].Debit != 250000 || revLines[1].Credit != 0 {
		t.Fatalf("unexpected reversal lines: %+v", revLines)
	}
}

func TestDetermineExpenseStatus(t *testing.T) {
	if got := service.DetermineExpenseStatus(1_000_000, 1_000_000); got != entity.StatusPosted {
		t.Fatalf("equal to threshold should be POSTED, got %s", got)
	}
	if got := service.DetermineExpenseStatus(1_000_001, 1_000_000); got != entity.StatusPendingApproval {
		t.Fatalf("above threshold should be PENDING_APPROVAL, got %s", got)
	}
}

func TestValidateAndBuildReversalEntry(t *testing.T) {
	tid := uuid.Must(uuid.NewV7())
	origID := uuid.Must(uuid.NewV7())
	actorID := uuid.Must(uuid.NewV7())
	orig := entity.JournalEntry{
		ID:          origID,
		TenantID:    tid,
		EntryNumber: "INC-202612-001",
		Status:      entity.StatusDraft,
		Lines: []entity.JournalLine{
			{AccountID: uuid.Must(uuid.NewV7()), FundID: uuid.Must(uuid.NewV7()), Debit: 100_000},
			{AccountID: uuid.Must(uuid.NewV7()), FundID: uuid.Must(uuid.NewV7()), Credit: 100_000},
		},
	}

	if err := service.ValidateJournalEntry(orig); err != nil {
		t.Fatalf("ValidateJournalEntry: %v", err)
	}
	if _, err := service.BuildReversalEntry(orig, uuid.Nil, "REV-1", "k-1", "test", actorID, time.Now()); !errors.Is(err, domain.ErrJournalNotPosted) {
		t.Fatalf("expected ErrJournalNotPosted for DRAFT, got %v", err)
	}

	orig.Status = entity.StatusPosted
	rev, err := service.BuildReversalEntry(orig, uuid.Nil, "REV-1", "k-1", "koreksi", actorID, time.Now())
	if err != nil {
		t.Fatalf("BuildReversalEntry: %v", err)
	}
	if rev.SourceType != entity.SourceReversal || rev.Status != entity.StatusPosted || rev.ReversedEntryID == nil || *rev.ReversedEntryID != origID {
		t.Fatalf("unexpected reversal entry: %+v", rev)
	}
	if rev.Lines[0].Credit != 100_000 || rev.Lines[1].Debit != 100_000 {
		t.Fatalf("reversal lines not swapped: %+v", rev.Lines)
	}
}
