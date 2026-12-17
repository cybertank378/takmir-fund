package service

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/ledger-service/internal/domain"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
)

// ValidateJournalEntry validates a JournalEntry header and its double-entry lines.
func ValidateJournalEntry(entry entity.JournalEntry) error {
	return ValidateJournalLines(entry.Lines)
}

// BuildReversalEntry creates a new POSTED REVERSAL JournalEntry that swaps Debit <-> Credit
// of a POSTED original entry and links ReversedEntryID.
func BuildReversalEntry(original entity.JournalEntry, reversalID uuid.UUID, entryNumber, idempotencyKey, reason string, actorID uuid.UUID, now time.Time) (entity.JournalEntry, error) {
	if original.Status != entity.StatusPosted {
		return entity.JournalEntry{}, domain.ErrJournalNotPosted
	}
	if reversalID == uuid.Nil {
		reversalID = uuid.Must(uuid.NewV7())
	}
	revLines, err := BuildReversalLines(original.TenantID, reversalID, original.Lines)
	if err != nil {
		return entity.JournalEntry{}, err
	}
	desc := fmt.Sprintf("Reversal of %s", original.EntryNumber)
	if reason != "" {
		desc = fmt.Sprintf("%s: %s", desc, reason)
	}
	origID := original.ID
	postedAt := now.UTC()
	return entity.JournalEntry{
		ID:              reversalID,
		TenantID:        original.TenantID,
		EntryNumber:     entryNumber,
		IdempotencyKey:  idempotencyKey,
		TransactionDate: time.Date(postedAt.Year(), postedAt.Month(), postedAt.Day(), 0, 0, 0, 0, time.UTC),
		Description:     desc,
		SourceType:      entity.SourceReversal,
		Status:          entity.StatusPosted,
		ReversedEntryID: &origID,
		CreatedBy:       actorID,
		PostedAt:        &postedAt,
		Lines:           revLines,
	}, nil
}

// ValidateJournalLines enforces Double-Entry accounting invariants:
//   - At least 2 lines
//   - Each line has strictly (Debit > 0 && Credit == 0) OR (Credit > 0 && Debit == 0)
//   - SUM(Debit) == SUM(Credit) > 0
func ValidateJournalLines(lines []entity.JournalLine) error {
	if len(lines) < 2 {
		return domain.ErrInsufficientLines
	}

	var totalDebit int64
	var totalCredit int64

	for _, l := range lines {
		if l.Debit < 0 || l.Credit < 0 {
			return domain.ErrInvalidLineAmount
		}
		validDebit := l.Debit > 0 && l.Credit == 0
		validCredit := l.Credit > 0 && l.Debit == 0
		if !validDebit && !validCredit {
			return domain.ErrInvalidLineAmount
		}
		totalDebit += l.Debit
		totalCredit += l.Credit
	}

	if totalDebit <= 0 || totalDebit != totalCredit {
		return domain.ErrUnbalancedJournal
	}
	return nil
}

// ValidateRestrictedFundBalance ensures a RESTRICTED fund never drops below zero on expense.
func ValidateRestrictedFundBalance(fund entity.Fund, currentBalance int64, expenseAmount int64) error {
	if expenseAmount <= 0 {
		return domain.ErrInvalidAmount
	}
	if fund.RestrictionType == entity.RestrictionRestricted && currentBalance < expenseAmount {
		return domain.ErrInsufficientFund
	}
	return nil
}

// BuildIncomeLines constructs balanced double-entry lines for an income transaction:
//   - DR Cash/Bank (ASSET)
//   - CR Revenue (REVENUE)
func BuildIncomeLines(
	tenantID, entryID, fundID uuid.UUID,
	cashAccount, revenueAccount entity.Account,
	amount int64,
	memo *string,
) ([]entity.JournalLine, error) {
	if amount <= 0 {
		return nil, domain.ErrInvalidAmount
	}
	if cashAccount.AccountType != entity.AccountAsset || revenueAccount.AccountType != entity.AccountRevenue {
		return nil, domain.ErrInvalidAccountType
	}

	lines := []entity.JournalLine{
		{
			ID:             uuid.Must(uuid.NewV7()),
			TenantID:       tenantID,
			JournalEntryID: entryID,
			AccountID:      cashAccount.ID,
			FundID:         fundID,
			Debit:          amount,
			Credit:         0,
			Memo:           memo,
		},
		{
			ID:             uuid.Must(uuid.NewV7()),
			TenantID:       tenantID,
			JournalEntryID: entryID,
			AccountID:      revenueAccount.ID,
			FundID:         fundID,
			Debit:          0,
			Credit:         amount,
			Memo:           memo,
		},
	}
	if err := ValidateJournalLines(lines); err != nil {
		return nil, err
	}
	return lines, nil
}

// BuildExpenseLines constructs balanced double-entry lines for an expense transaction:
//   - DR Expense (EXPENSE)
//   - CR Cash/Bank (ASSET)
func BuildExpenseLines(
	tenantID, entryID, fundID uuid.UUID,
	expenseAccount, cashAccount entity.Account,
	amount int64,
	memo *string,
) ([]entity.JournalLine, error) {
	if amount <= 0 {
		return nil, domain.ErrInvalidAmount
	}
	if expenseAccount.AccountType != entity.AccountExpense || cashAccount.AccountType != entity.AccountAsset {
		return nil, domain.ErrInvalidAccountType
	}

	lines := []entity.JournalLine{
		{
			ID:             uuid.Must(uuid.NewV7()),
			TenantID:       tenantID,
			JournalEntryID: entryID,
			AccountID:      expenseAccount.ID,
			FundID:         fundID,
			Debit:          amount,
			Credit:         0,
			Memo:           memo,
		},
		{
			ID:             uuid.Must(uuid.NewV7()),
			TenantID:       tenantID,
			JournalEntryID: entryID,
			AccountID:      cashAccount.ID,
			FundID:         fundID,
			Debit:          0,
			Credit:         amount,
			Memo:           memo,
		},
	}
	if err := ValidateJournalLines(lines); err != nil {
		return nil, err
	}
	return lines, nil
}

// BuildTransferLines constructs balanced double-entry lines for an intra-fund cash/bank transfer:
//   - DR Destination Account (ASSET)
//   - CR Source Account (ASSET)
func BuildTransferLines(
	tenantID, entryID, fundID uuid.UUID,
	fromAccount, toAccount entity.Account,
	amount int64,
	memo *string,
) ([]entity.JournalLine, error) {
	if amount <= 0 {
		return nil, domain.ErrInvalidAmount
	}
	if fromAccount.ID == toAccount.ID ||
		fromAccount.AccountType != entity.AccountAsset ||
		toAccount.AccountType != entity.AccountAsset {
		return nil, domain.ErrInvalidTransfer
	}

	lines := []entity.JournalLine{
		{
			ID:             uuid.Must(uuid.NewV7()),
			TenantID:       tenantID,
			JournalEntryID: entryID,
			AccountID:      toAccount.ID,
			FundID:         fundID,
			Debit:          amount,
			Credit:         0,
			Memo:           memo,
		},
		{
			ID:             uuid.Must(uuid.NewV7()),
			TenantID:       tenantID,
			JournalEntryID: entryID,
			AccountID:      fromAccount.ID,
			FundID:         fundID,
			Debit:          0,
			Credit:         amount,
			Memo:           memo,
		},
	}
	if err := ValidateJournalLines(lines); err != nil {
		return nil, err
	}
	return lines, nil
}

// BuildReversalLines mirrors every line of a POSTED journal entry by swapping Debit and Credit.
func BuildReversalLines(tenantID, reversalEntryID uuid.UUID, originalLines []entity.JournalLine) ([]entity.JournalLine, error) {
	if err := ValidateJournalLines(originalLines); err != nil {
		return nil, err
	}

	reversed := make([]entity.JournalLine, 0, len(originalLines))
	for _, l := range originalLines {
		reversed = append(reversed, entity.JournalLine{
			ID:             uuid.Must(uuid.NewV7()),
			TenantID:       tenantID,
			JournalEntryID: reversalEntryID,
			AccountID:      l.AccountID,
			FundID:         l.FundID,
			Debit:          l.Credit,
			Credit:         l.Debit,
			Memo:           l.Memo,
		})
	}
	if err := ValidateJournalLines(reversed); err != nil {
		return nil, err
	}
	return reversed, nil
}

// DetermineExpenseStatus returns PENDING_APPROVAL if amount > approvalThreshold, otherwise POSTED.
func DetermineExpenseStatus(amount, approvalThreshold int64) entity.JournalStatus {
	if approvalThreshold >= 0 && amount > approvalThreshold {
		return entity.StatusPendingApproval
	}
	return entity.StatusPosted
}
