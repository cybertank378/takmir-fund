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
)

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
}

type RecordTransferInput struct {
	IdempotencyKey  string
	TransactionDate time.Time
	FundID          uuid.UUID
	FromAccountID   uuid.UUID
	ToAccountID     uuid.UUID
	Amount          int64
	Description     string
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

func (uc *LedgerUseCase) ListAccounts(ctx context.Context) ([]entity.Account, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	return uc.repo.ListAccounts(ctx)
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

// RecordIncome records a simple income transaction as a balanced POSTED double-entry journal.
func (uc *LedgerUseCase) RecordIncome(ctx context.Context, in RecordIncomeInput) (*entity.JournalEntry, error) {
	tenantID, userID, err := uc.requireWriterRole(ctx)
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
	now := time.Now().UTC()
	entry := entity.JournalEntry{
		ID:              entryID,
		TenantID:        tenantID,
		EntryNumber:     buildEntryNumber("INC", in.TransactionDate, entryID),
		IdempotencyKey:  in.IdempotencyKey,
		TransactionDate: normalizeDate(in.TransactionDate),
		Description:     strings.TrimSpace(in.Description),
		SourceType:      srcType,
		SourceID:        in.SourceID,
		Status:          entity.StatusPosted,
		ReceiptURL:      in.ReceiptURL,
		CreatedBy:       userID,
		PostedAt:        &now,
		Lines:           lines,
	}

	payload, err := marshalJournalPostedPayload(entry)
	if err != nil {
		return nil, err
	}

	return uc.repo.CreateJournal(ctx, port.CreateJournalParams{
		Entry:           entry,
		OutboxEventType: EventJournalPosted,
		OutboxPayload:   payload,
	})
}

// RecordExpense records an expense transaction, enforcing approval_threshold and restricted fund balance.
func (uc *LedgerUseCase) RecordExpense(ctx context.Context, in RecordExpenseInput) (*entity.JournalEntry, error) {
	tenantID, userID, err := uc.requireWriterRole(ctx)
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

	threshold := int64(1_000_000)
	if uc.tenantClient != nil {
		t, err := uc.tenantClient.GetApprovalThreshold(ctx, tenantID)
		if err != nil {
			return nil, fmt.Errorf("fetch tenant approval_threshold: %w", err)
		}
		threshold = t
	}

	status := service.DetermineExpenseStatus(in.Amount, threshold)
	var postedAt *time.Time
	if status == entity.StatusPosted {
		now := time.Now().UTC()
		postedAt = &now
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
	if fund.RestrictionType == entity.RestrictionRestricted {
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

// RecordTransfer records an intra-fund transfer between two ASSET accounts.
func (uc *LedgerUseCase) RecordTransfer(ctx context.Context, in RecordTransferInput) (*entity.JournalEntry, error) {
	tenantID, userID, err := uc.requireWriterRole(ctx)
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

	now := time.Now().UTC()
	entry := entity.JournalEntry{
		ID:              entryID,
		TenantID:        tenantID,
		EntryNumber:     buildEntryNumber("TRF", in.TransactionDate, entryID),
		IdempotencyKey:  in.IdempotencyKey,
		TransactionDate: normalizeDate(in.TransactionDate),
		Description:     strings.TrimSpace(in.Description),
		SourceType:      entity.SourceManual,
		Status:          entity.StatusPosted,
		CreatedBy:       userID,
		PostedAt:        &now,
		Lines:           lines,
	}

	payload, err := marshalJournalPostedPayload(entry)
	if err != nil {
		return nil, err
	}

	return uc.repo.CreateJournal(ctx, port.CreateJournalParams{
		Entry:           entry,
		OutboxEventType: EventJournalPosted,
		OutboxPayload:   payload,
	})
}

// ApproveJournal approves a PENDING_APPROVAL expense journal (OWNER only).
func (uc *LedgerUseCase) ApproveJournal(ctx context.Context, journalID uuid.UUID) (*entity.JournalEntry, error) {
	_, userID, err := uc.requireOwnerRole(ctx)
	if err != nil {
		return nil, err
	}
	return uc.repo.ApproveJournal(ctx, journalID, userID, EventJournalPosted)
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
