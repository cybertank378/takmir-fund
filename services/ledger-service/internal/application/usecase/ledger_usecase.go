package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/port"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/service"
)

const (
	// EventJournalPosted is published via Outbox whenever a journal transitions to POSTED.
	EventJournalPosted = "masjidfin.ledger.journal_posted"
	// EventJournalRejected is published via Outbox whenever an OWNER rejects a PENDING_APPROVAL journal.
	EventJournalRejected = "masjidfin.ledger.journal_rejected"
)

type CreateFundInput struct {
	Code            string
	Name            string
	Description     string
	RestrictionType entity.RestrictionType
}

type UpdateFundInput struct {
	FundID      uuid.UUID
	Name        *string
	Description *string
	IsActive    *bool
}

type CreateAccountInput struct {
	Code          string
	Name          string
	AccountType   entity.AccountType
	NormalBalance entity.NormalBalance
	FundID        *uuid.UUID
	ParentID      *uuid.UUID
}

type UpdateAccountInput struct {
	AccountID uuid.UUID
	Name      *string
	IsActive  *bool
}

type RejectJournalInput struct {
	JournalID uuid.UUID
	Reason    string
}

type ReconciliationRowInput struct {
	TransactionDate time.Time
	Description     string
	Amount          int64
	Direction       entity.ReconciliationDirection
	ReferenceNo     string
}

type ImportReconciliationsInput struct {
	IdempotencyKey string
	AccountID      *uuid.UUID
	Rows           []ReconciliationRowInput
}

type RecordIncomeInput struct {
	IdempotencyKey   string
	TransactionDate  time.Time
	FundID           uuid.UUID
	CashAccountID    uuid.UUID
	RevenueAccountID uuid.UUID
	Amount           int64
	Description      string
	ReceiptURL       *string
	SourceType       entity.SourceType
	SourceID         *uuid.UUID
	SaveAsDraft      bool
}

type RecordExpenseInput struct {
	IdempotencyKey   string
	TransactionDate  time.Time
	FundID           uuid.UUID
	ExpenseAccountID uuid.UUID
	CashAccountID    uuid.UUID
	Amount           int64
	Description      string
	ReceiptURL       *string
	SaveAsDraft      bool
}

type RecordTransferInput struct {
	IdempotencyKey  string
	TransactionDate time.Time
	FundID          uuid.UUID
	FromAccountID   uuid.UUID
	ToAccountID     uuid.UUID
	Amount          int64
	Description     string
	SaveAsDraft     bool
}

type ReverseJournalInput struct {
	IdempotencyKey  string
	OriginalEntryID uuid.UUID
	Reason          string
}

// LedgerUseCase orchestrates core ISAK 35 double-entry accounting workflows.
type LedgerUseCase struct {
	repo         port.LedgerRepository
	tenantClient port.TenantClient
}

// NewLedgerUseCase constructs a LedgerUseCase.
func NewLedgerUseCase(repo port.LedgerRepository, tenantClient port.TenantClient) *LedgerUseCase {
	return &LedgerUseCase{
		repo:         repo,
		tenantClient: tenantClient,
	}
}

// SeedDefaultISAK35 idempotently seeds default funds and COA accounts for a newly activated tenant.
func (uc *LedgerUseCase) SeedDefaultISAK35(ctx context.Context, tenantID uuid.UUID) error {
	if tenantID == uuid.Nil {
		return domain.ErrMissingTenantID
	}
	scoped := tenantctx.WithTenantID(ctx, tenantID)
	return uc.repo.SeedDefaultISAK35(scoped, entity.DefaultISAK35Funds(), entity.DefaultISAK35Accounts())
}

func (uc *LedgerUseCase) ListFunds(ctx context.Context) ([]entity.Fund, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	return uc.repo.ListFunds(ctx)
}

// CreateFund creates a custom ISAK 35 fund bucket (OWNER or TREASURER).
func (uc *LedgerUseCase) CreateFund(ctx context.Context, in CreateFundInput) (*entity.Fund, error) {
	tenantID, _, err := uc.requireWriterRole(ctx)
	if err != nil {
		return nil, err
	}
	code := strings.ToUpper(strings.TrimSpace(in.Code))
	name := strings.TrimSpace(in.Name)
	desc := strings.TrimSpace(in.Description)
	rt := entity.RestrictionType(strings.ToUpper(strings.TrimSpace(string(in.RestrictionType))))
	if len(code) < 2 || len(code) > 20 || name == "" || (rt != entity.RestrictionUnrestricted && rt != entity.RestrictionRestricted) {
		return nil, domain.ErrInvalidFundInput
	}

	return uc.repo.CreateFund(ctx, entity.Fund{
		ID:              uuid.Must(uuid.NewV7()),
		TenantID:        tenantID,
		Code:            code,
		Name:            name,
		Description:     desc,
		RestrictionType: rt,
		IsSystem:        false,
		IsActive:        true,
	})
}

// UpdateFund updates fund name/description or soft-deactivates a custom fund (OWNER only).
// Default system funds (e.g. OPR, ZKT, WKF, PMB, YTM) cannot be deactivated or deleted.
func (uc *LedgerUseCase) UpdateFund(ctx context.Context, in UpdateFundInput) (*entity.Fund, error) {
	if _, _, err := uc.requireOwnerRole(ctx); err != nil {
		return nil, err
	}
	current, err := uc.repo.GetFund(ctx, in.FundID)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		trimmed := strings.TrimSpace(*in.Name)
		if trimmed == "" {
			return nil, domain.ErrInvalidFundInput
		}
		current.Name = trimmed
	}
	if in.Description != nil {
		current.Description = strings.TrimSpace(*in.Description)
	}
	if in.IsActive != nil {
		if !*in.IsActive && (current.IsSystem || entity.IsDefaultSystemFundCode(current.Code)) {
			return nil, domain.ErrCannotDeactivateSystemFund
		}
		current.IsActive = *in.IsActive
	}
	return uc.repo.UpdateFund(ctx, *current)
}

func (uc *LedgerUseCase) ListAccounts(ctx context.Context) ([]entity.Account, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	return uc.repo.ListAccounts(ctx)
}

// CreateAccount adds a custom Chart of Accounts entry (OWNER or TREASURER).
func (uc *LedgerUseCase) CreateAccount(ctx context.Context, in CreateAccountInput) (*entity.Account, error) {
	tenantID, _, err := uc.requireWriterRole(ctx)
	if err != nil {
		return nil, err
	}
	code := strings.ToUpper(strings.TrimSpace(in.Code))
	name := strings.TrimSpace(in.Name)
	at := entity.AccountType(strings.ToUpper(strings.TrimSpace(string(in.AccountType))))
	nb := entity.NormalBalance(strings.ToUpper(strings.TrimSpace(string(in.NormalBalance))))
	if len(code) < 2 || len(code) > 20 || name == "" {
		return nil, domain.ErrInvalidAccountInput
	}
	var defaultNB entity.NormalBalance
	switch at {
	case entity.AccountAsset, entity.AccountExpense:
		defaultNB = entity.NormalDebit
	case entity.AccountLiability, entity.AccountNetAsset, entity.AccountRevenue:
		defaultNB = entity.NormalCredit
	default:
		return nil, domain.ErrInvalidAccountInput
	}
	if nb == "" {
		nb = defaultNB
	} else if nb != entity.NormalDebit && nb != entity.NormalCredit {
		return nil, domain.ErrInvalidAccountInput
	}

	if in.FundID != nil && *in.FundID != uuid.Nil {
		if _, err := uc.repo.GetFund(ctx, *in.FundID); err != nil {
			return nil, err
		}
	}
	if in.ParentID != nil && *in.ParentID != uuid.Nil {
		if _, err := uc.repo.GetAccount(ctx, *in.ParentID); err != nil {
			return nil, err
		}
	}

	return uc.repo.CreateAccount(ctx, entity.Account{
		ID:            uuid.Must(uuid.NewV7()),
		TenantID:      tenantID,
		FundID:        in.FundID,
		ParentID:      in.ParentID,
		Code:          code,
		Name:          name,
		AccountType:   at,
		NormalBalance: nb,
		IsSystem:      false,
		IsActive:      true,
	})
}

// UpdateAccount updates account name or soft-deactivates (is_active: false) without hard delete (OWNER only).
func (uc *LedgerUseCase) UpdateAccount(ctx context.Context, in UpdateAccountInput) (*entity.Account, error) {
	if _, _, err := uc.requireOwnerRole(ctx); err != nil {
		return nil, err
	}
	current, err := uc.repo.GetAccount(ctx, in.AccountID)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		trimmed := strings.TrimSpace(*in.Name)
		if trimmed == "" {
			return nil, domain.ErrInvalidAccountInput
		}
		current.Name = trimmed
	}
	if in.IsActive != nil {
		current.IsActive = *in.IsActive
	}
	return uc.repo.UpdateAccount(ctx, *current)
}

// DeactivateAccount soft-deactivates an account (OWNER only).
func (uc *LedgerUseCase) DeactivateAccount(ctx context.Context, accountID uuid.UUID) error {
	if _, _, err := uc.requireOwnerRole(ctx); err != nil {
		return err
	}
	return uc.repo.DeactivateAccount(ctx, accountID)
}

func (uc *LedgerUseCase) ListJournals(ctx context.Context, limit, offset int) ([]entity.JournalEntry, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	return uc.repo.ListJournals(ctx, limit, offset)
}

func (uc *LedgerUseCase) GetFundSummary(ctx context.Context, asOf *time.Time) ([]entity.FundSummary, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	return uc.repo.GetFundSummary(ctx, asOf)
}

// RecordIncome records a simple income transaction as a balanced POSTED (or DRAFT) double-entry journal.
func (uc *LedgerUseCase) RecordIncome(ctx context.Context, in RecordIncomeInput) (*entity.JournalEntry, error) {
	var (
		tenantID uuid.UUID
		userID   uuid.UUID
		err      error
	)
	if in.SaveAsDraft {
		tenantID, userID, err = uc.requireDraftWriterRole(ctx)
	} else {
		tenantID, userID, err = uc.requireWriterRole(ctx)
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.IdempotencyKey) == "" {
		return nil, domain.ErrMissingIdempotency
	}

	if _, err := uc.repo.GetFund(ctx, in.FundID); err != nil {
		return nil, err
	}
	cashAcc, err := uc.repo.GetAccount(ctx, in.CashAccountID)
	if err != nil {
		return nil, err
	}
	if !cashAcc.IsActive {
		return nil, domain.ErrInactiveAccount
	}
	revAcc, err := uc.repo.GetAccount(ctx, in.RevenueAccountID)
	if err != nil {
		return nil, err
	}
	if !revAcc.IsActive {
		return nil, domain.ErrInactiveAccount
	}

	entryID := uuid.Must(uuid.NewV7())
	lines, err := service.BuildIncomeLines(tenantID, entryID, in.FundID, *cashAcc, *revAcc, in.Amount, nil)
	if err != nil {
		return nil, err
	}

	srcType := in.SourceType
	if srcType == "" {
		srcType = entity.SourceManual
	}
	status := entity.StatusPosted
	var postedAt *time.Time
	if in.SaveAsDraft {
		status = entity.StatusDraft
	} else {
		now := time.Now().UTC()
		postedAt = &now
	}
	entry := entity.JournalEntry{
		ID:              entryID,
		TenantID:        tenantID,
		EntryNumber:     buildEntryNumber("INC", in.TransactionDate, entryID),
		IdempotencyKey:  in.IdempotencyKey,
		TransactionDate: normalizeDate(in.TransactionDate),
		Description:     strings.TrimSpace(in.Description),
		SourceType:      srcType,
		SourceID:        in.SourceID,
		Status:          status,
		ReceiptURL:      in.ReceiptURL,
		CreatedBy:       userID,
		PostedAt:        postedAt,
		Lines:           lines,
	}

	params := port.CreateJournalParams{
		Entry: entry,
	}
	if status == entity.StatusPosted {
		payload, err := marshalJournalPostedPayload(entry)
		if err != nil {
			return nil, err
		}
		params.OutboxEventType = EventJournalPosted
		params.OutboxPayload = payload
	}

	return uc.repo.CreateJournal(ctx, params)
}

// RecordExpense records an expense transaction, enforcing approval_threshold and restricted fund balance (or saves as DRAFT).
func (uc *LedgerUseCase) RecordExpense(ctx context.Context, in RecordExpenseInput) (*entity.JournalEntry, error) {
	var (
		tenantID uuid.UUID
		userID   uuid.UUID
		err      error
	)
	if in.SaveAsDraft {
		tenantID, userID, err = uc.requireDraftWriterRole(ctx)
	} else {
		tenantID, userID, err = uc.requireWriterRole(ctx)
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.IdempotencyKey) == "" {
		return nil, domain.ErrMissingIdempotency
	}

	fund, err := uc.repo.GetFund(ctx, in.FundID)
	if err != nil {
		return nil, err
	}
	expAcc, err := uc.repo.GetAccount(ctx, in.ExpenseAccountID)
	if err != nil {
		return nil, err
	}
	if !expAcc.IsActive {
		return nil, domain.ErrInactiveAccount
	}
	cashAcc, err := uc.repo.GetAccount(ctx, in.CashAccountID)
	if err != nil {
		return nil, err
	}
	if !cashAcc.IsActive {
		return nil, domain.ErrInactiveAccount
	}

	entryID := uuid.Must(uuid.NewV7())
	lines, err := service.BuildExpenseLines(tenantID, entryID, in.FundID, *expAcc, *cashAcc, in.Amount, nil)
	if err != nil {
		return nil, err
	}

	var status entity.JournalStatus
	var postedAt *time.Time
	if in.SaveAsDraft {
		status = entity.StatusDraft
	} else {
		threshold := int64(1_000_000)
		if uc.tenantClient != nil {
			t, err := uc.tenantClient.GetApprovalThreshold(ctx, tenantID)
			if err != nil {
				return nil, fmt.Errorf("fetch tenant approval_threshold: %w", err)
			}
			threshold = t
		}
		status = service.DetermineExpenseStatus(in.Amount, threshold)
		if status == entity.StatusPosted {
			now := time.Now().UTC()
			postedAt = &now
		}
	}

	entry := entity.JournalEntry{
		ID:              entryID,
		TenantID:        tenantID,
		EntryNumber:     buildEntryNumber("EXP", in.TransactionDate, entryID),
		IdempotencyKey:  in.IdempotencyKey,
		TransactionDate: normalizeDate(in.TransactionDate),
		Description:     strings.TrimSpace(in.Description),
		SourceType:      entity.SourceManual,
		Status:          status,
		ReceiptURL:      in.ReceiptURL,
		CreatedBy:       userID,
		PostedAt:        postedAt,
		Lines:           lines,
	}

	params := port.CreateJournalParams{
		Entry: entry,
	}
	if !in.SaveAsDraft && fund.RestrictionType == entity.RestrictionRestricted {
		fid := fund.ID
		params.CheckRestrictedFundID = &fid
		params.RestrictedExpenseAmount = in.Amount
	}
	if status == entity.StatusPosted {
		payload, err := marshalJournalPostedPayload(entry)
		if err != nil {
			return nil, err
		}
		params.OutboxEventType = EventJournalPosted
		params.OutboxPayload = payload
	}

	return uc.repo.CreateJournal(ctx, params)
}

// RecordTransfer records an intra-fund transfer between two ASSET accounts (or saves as DRAFT).
func (uc *LedgerUseCase) RecordTransfer(ctx context.Context, in RecordTransferInput) (*entity.JournalEntry, error) {
	var (
		tenantID uuid.UUID
		userID   uuid.UUID
		err      error
	)
	if in.SaveAsDraft {
		tenantID, userID, err = uc.requireDraftWriterRole(ctx)
	} else {
		tenantID, userID, err = uc.requireWriterRole(ctx)
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.IdempotencyKey) == "" {
		return nil, domain.ErrMissingIdempotency
	}

	if _, err := uc.repo.GetFund(ctx, in.FundID); err != nil {
		return nil, err
	}
	fromAcc, err := uc.repo.GetAccount(ctx, in.FromAccountID)
	if err != nil {
		return nil, err
	}
	if !fromAcc.IsActive {
		return nil, domain.ErrInactiveAccount
	}
	toAcc, err := uc.repo.GetAccount(ctx, in.ToAccountID)
	if err != nil {
		return nil, err
	}
	if !toAcc.IsActive {
		return nil, domain.ErrInactiveAccount
	}

	entryID := uuid.Must(uuid.NewV7())
	lines, err := service.BuildTransferLines(tenantID, entryID, in.FundID, *fromAcc, *toAcc, in.Amount, nil)
	if err != nil {
		return nil, err
	}

	status := entity.StatusPosted
	var postedAt *time.Time
	if in.SaveAsDraft {
		status = entity.StatusDraft
	} else {
		now := time.Now().UTC()
		postedAt = &now
	}
	entry := entity.JournalEntry{
		ID:              entryID,
		TenantID:        tenantID,
		EntryNumber:     buildEntryNumber("TRF", in.TransactionDate, entryID),
		IdempotencyKey:  in.IdempotencyKey,
		TransactionDate: normalizeDate(in.TransactionDate),
		Description:     strings.TrimSpace(in.Description),
		SourceType:      entity.SourceManual,
		Status:          status,
		CreatedBy:       userID,
		PostedAt:        postedAt,
		Lines:           lines,
	}

	params := port.CreateJournalParams{
		Entry: entry,
	}
	if status == entity.StatusPosted {
		payload, err := marshalJournalPostedPayload(entry)
		if err != nil {
			return nil, err
		}
		params.OutboxEventType = EventJournalPosted
		params.OutboxPayload = payload
	}

	return uc.repo.CreateJournal(ctx, params)
}

// SubmitDraftJournal transitions a DRAFT journal into POSTED or PENDING_APPROVAL (TREASURER & OWNER).
func (uc *LedgerUseCase) SubmitDraftJournal(ctx context.Context, journalID uuid.UUID) (*entity.JournalEntry, error) {
	tenantID, _, err := uc.requireWriterRole(ctx)
	if err != nil {
		return nil, err
	}
	entry, err := uc.repo.GetJournalByID(ctx, journalID)
	if err != nil {
		return nil, err
	}
	if entry.Status != entity.StatusDraft {
		return nil, domain.ErrJournalNotDraft
	}

	var expenseAmount int64
	for _, line := range entry.Lines {
		if line.Debit > 0 {
			acc, err := uc.repo.GetAccount(ctx, line.AccountID)
			if err != nil {
				return nil, err
			}
			if acc.AccountType == entity.AccountExpense {
				expenseAmount += line.Debit
			}
		}
	}

	targetStatus := entity.StatusPosted
	if expenseAmount > 0 {
		threshold := int64(1_000_000)
		if uc.tenantClient != nil {
			t, err := uc.tenantClient.GetApprovalThreshold(ctx, tenantID)
			if err != nil {
				return nil, fmt.Errorf("fetch tenant approval_threshold: %w", err)
			}
			threshold = t
		}
		targetStatus = service.DetermineExpenseStatus(expenseAmount, threshold)
	}

	return uc.repo.SubmitDraftJournal(ctx, journalID, targetStatus, EventJournalPosted)
}

// ApproveJournal approves a PENDING_APPROVAL expense journal (OWNER only).
func (uc *LedgerUseCase) ApproveJournal(ctx context.Context, journalID uuid.UUID) (*entity.JournalEntry, error) {
	_, userID, err := uc.requireOwnerRole(ctx)
	if err != nil {
		return nil, err
	}
	return uc.repo.ApproveJournal(ctx, journalID, userID, EventJournalPosted)
}

// RejectJournal rejects a PENDING_APPROVAL journal with a mandatory reason (min 5 chars) (OWNER only).
func (uc *LedgerUseCase) RejectJournal(ctx context.Context, in RejectJournalInput) (*entity.JournalEntry, error) {
	_, userID, err := uc.requireOwnerRole(ctx)
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(in.Reason)
	if len([]rune(reason)) < 5 {
		return nil, domain.ErrInvalidRejectionReason
	}
	return uc.repo.RejectJournal(ctx, in.JournalID, userID, reason, EventJournalRejected)
}

// ReverseJournal creates an immutable reversal entry for an existing POSTED journal.
func (uc *LedgerUseCase) ReverseJournal(ctx context.Context, in ReverseJournalInput) (*entity.JournalEntry, error) {
	tenantID, userID, err := uc.requireWriterRole(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.IdempotencyKey) == "" {
		return nil, domain.ErrMissingIdempotency
	}

	original, err := uc.repo.GetJournalByID(ctx, in.OriginalEntryID)
	if err != nil {
		return nil, err
	}
	if original.Status != entity.StatusPosted {
		return nil, domain.ErrJournalNotPosted
	}

	revID := uuid.Must(uuid.NewV7())
	revLines, err := service.BuildReversalLines(tenantID, revID, original.Lines)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	desc := fmt.Sprintf("Reversal of %s", original.EntryNumber)
	if reason := strings.TrimSpace(in.Reason); reason != "" {
		desc = fmt.Sprintf("%s: %s", desc, reason)
	}
	origID := original.ID
	revEntry := entity.JournalEntry{
		ID:              revID,
		TenantID:        tenantID,
		EntryNumber:     buildEntryNumber("REV", now, revID),
		IdempotencyKey:  in.IdempotencyKey,
		TransactionDate: normalizeDate(now),
		Description:     desc,
		SourceType:      entity.SourceReversal,
		Status:          entity.StatusPosted,
		ReversedEntryID: &origID,
		CreatedBy:       userID,
		PostedAt:        &now,
		Lines:           revLines,
	}

	payload, err := marshalJournalPostedPayload(revEntry)
	if err != nil {
		return nil, err
	}

	return uc.repo.ReverseJournal(ctx, original.ID, revEntry, EventJournalPosted, payload)
}

// CloseFiscalPeriod closes a (year, month) fiscal period (OWNER only).
func (uc *LedgerUseCase) CloseFiscalPeriod(ctx context.Context, year, month int) (*entity.FiscalPeriod, error) {
	_, userID, err := uc.requireOwnerRole(ctx)
	if err != nil {
		return nil, err
	}
	if year < 2000 || year > 2100 || month < 1 || month > 12 {
		return nil, domain.ErrInvalidPeriod
	}
	return uc.repo.CloseFiscalPeriod(ctx, year, month, userID)
}

// ListClosedFiscalPeriods returns all CLOSED monthly fiscal periods for the current tenant.
func (uc *LedgerUseCase) ListClosedFiscalPeriods(ctx context.Context) ([]entity.FiscalPeriod, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	return uc.repo.ListClosedFiscalPeriods(ctx)
}

// ListReconciliations returns imported bank mutation rows for the current tenant (PRO/ENTERPRISE).
func (uc *LedgerUseCase) ListReconciliations(ctx context.Context, status string) ([]entity.BankReconciliationItem, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return nil, domain.ErrMissingTenantID
	}
	if err := uc.requireProOrEnterprise(ctx, tenantID, "Fitur Rekonsiliasi Bank memerlukan paket PRO atau ENTERPRISE."); err != nil {
		return nil, err
	}
	st := strings.ToUpper(strings.TrimSpace(status))
	if st != "" && st != string(entity.ReconciliationUnmatched) && st != string(entity.ReconciliationMatched) {
		return nil, domain.ErrInvalidReconciliation
	}
	return uc.repo.ListReconciliations(ctx, st)
}

// ImportReconciliations persists a batch of bank statement CSV mutation rows (OWNER or TREASURER, PRO/ENTERPRISE).
func (uc *LedgerUseCase) ImportReconciliations(ctx context.Context, in ImportReconciliationsInput) ([]entity.BankReconciliationItem, error) {
	tenantID, userID, err := uc.requireWriterRole(ctx)
	if err != nil {
		return nil, err
	}
	if err := uc.requireProOrEnterprise(ctx, tenantID, "Fitur Rekonsiliasi Bank memerlukan paket PRO atau ENTERPRISE."); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.IdempotencyKey) == "" {
		return nil, domain.ErrMissingIdempotency
	}
	if len(in.Rows) == 0 {
		return nil, domain.ErrInvalidReconciliation
	}
	if in.AccountID != nil && *in.AccountID != uuid.Nil {
		if _, err := uc.repo.GetAccount(ctx, *in.AccountID); err != nil {
			return nil, err
		}
	}

	batchID := uuid.Must(uuid.NewV7())
	idemKey := strings.TrimSpace(in.IdempotencyKey)
	items := make([]entity.BankReconciliationItem, 0, len(in.Rows))
	for _, row := range in.Rows {
		if row.Amount <= 0 {
			return nil, domain.ErrInvalidAmount
		}
		dir := entity.ReconciliationDirection(strings.ToUpper(strings.TrimSpace(string(row.Direction))))
		if dir != entity.ReconciliationInflow && dir != entity.ReconciliationOutflow {
			return nil, domain.ErrInvalidReconciliation
		}
		desc := strings.TrimSpace(row.Description)
		if desc == "" {
			return nil, domain.ErrInvalidReconciliation
		}
		items = append(items, entity.BankReconciliationItem{
			ID:              uuid.Must(uuid.NewV7()),
			TenantID:        tenantID,
			BatchID:         batchID,
			IdempotencyKey:  &idemKey,
			AccountID:       in.AccountID,
			TransactionDate: normalizeDate(row.TransactionDate),
			Description:     desc,
			Amount:          row.Amount,
			Direction:       dir,
			ReferenceNo:     strings.TrimSpace(row.ReferenceNo),
			Status:          entity.ReconciliationUnmatched,
			CreatedBy:       userID,
		})
	}
	return uc.repo.ImportReconciliations(ctx, idemKey, items)
}

// MatchReconciliation manually links a bank mutation row to a POSTED journal entry (OWNER or TREASURER, PRO/ENTERPRISE).
func (uc *LedgerUseCase) MatchReconciliation(ctx context.Context, reconciliationID, journalID uuid.UUID) (*entity.BankReconciliationItem, error) {
	tenantID, userID, err := uc.requireWriterRole(ctx)
	if err != nil {
		return nil, err
	}
	if err := uc.requireProOrEnterprise(ctx, tenantID, "Fitur Rekonsiliasi Bank memerlukan paket PRO atau ENTERPRISE."); err != nil {
		return nil, err
	}
	if reconciliationID == uuid.Nil || journalID == uuid.Nil {
		return nil, domain.ErrInvalidReconciliation
	}
	return uc.repo.MatchReconciliation(ctx, reconciliationID, journalID, userID)
}

// AutoMatchReconciliations automatically matches unmatched bank mutations against POSTED journals (OWNER or TREASURER, PRO/ENTERPRISE).
func (uc *LedgerUseCase) AutoMatchReconciliations(ctx context.Context) (*entity.AutoMatchResult, error) {
	tenantID, userID, err := uc.requireWriterRole(ctx)
	if err != nil {
		return nil, err
	}
	if err := uc.requireProOrEnterprise(ctx, tenantID, "Fitur Rekonsiliasi Bank memerlukan paket PRO atau ENTERPRISE."); err != nil {
		return nil, err
	}
	return uc.repo.AutoMatchReconciliations(ctx, userID)
}

func (uc *LedgerUseCase) requireProOrEnterprise(ctx context.Context, tenantID uuid.UUID, msg string) error {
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

func (uc *LedgerUseCase) requireDraftWriterRole(ctx context.Context) (uuid.UUID, uuid.UUID, error) {
	return uc.requireRoles(ctx, "OWNER", "TREASURER", "STAFF")
}

func (uc *LedgerUseCase) requireWriterRole(ctx context.Context) (uuid.UUID, uuid.UUID, error) {
	return uc.requireRoles(ctx, "OWNER", "TREASURER")
}

func (uc *LedgerUseCase) requireOwnerRole(ctx context.Context) (uuid.UUID, uuid.UUID, error) {
	return uc.requireRoles(ctx, "OWNER")
}

func (uc *LedgerUseCase) requireRoles(ctx context.Context, allowed ...string) (uuid.UUID, uuid.UUID, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return uuid.Nil, uuid.Nil, domain.ErrMissingTenantID
	}
	userID, ok := tenantctx.UserID(ctx)
	if !ok {
		return uuid.Nil, uuid.Nil, domain.ErrMissingUserID
	}
	if role, ok := tenantctx.Role(ctx); ok && role == tenantctx.RoleSuperAdmin {
		return tenantID, userID, nil
	}
	if uc.tenantClient == nil {
		return tenantID, userID, nil
	}

	m, err := uc.tenantClient.VerifyMembership(ctx, tenantID, userID)
	if err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("verify membership: %w", err)
	}
	if !m.IsMember || !m.IsActive {
		return uuid.Nil, uuid.Nil, domain.ErrForbiddenRole
	}
	for _, r := range allowed {
		if m.FinanceRole == r {
			return tenantID, userID, nil
		}
	}
	return uuid.Nil, uuid.Nil, domain.ErrForbiddenRole
}

func buildEntryNumber(prefix string, txDate time.Time, id uuid.UUID) string {
	if txDate.IsZero() {
		txDate = time.Now().UTC()
	}
	// Use the trailing random 12 hex chars of UUIDv7 (leading chars are timestamp and collide within the same ms).
	s := id.String()
	return fmt.Sprintf("%s-%s-%s", prefix, txDate.Format("200601"), strings.ToUpper(s[len(s)-12:]))
}

func normalizeDate(t time.Time) time.Time {
	if t.IsZero() {
		t = time.Now().UTC()
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func marshalJournalPostedPayload(entry entity.JournalEntry) ([]byte, error) {
	return json.Marshal(map[string]any{
		"journal_entry_id": entry.ID.String(),
		"tenant_id":        entry.TenantID.String(),
		"entry_number":     entry.EntryNumber,
		"transaction_date": entry.TransactionDate.Format("2006-01-02"),
		"source_type":      entry.SourceType,
		"status":           entry.Status,
		"lines":            entry.Lines,
	})
}
