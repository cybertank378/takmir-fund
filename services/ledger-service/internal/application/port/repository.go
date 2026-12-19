package port

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
)

// FinanceMembership represents a user's finance role from tenant-iam-service.
type FinanceMembership struct {
	IsMember    bool
	IsActive    bool
	FinanceRole string // OWNER, TREASURER, AUDITOR, STAFF
}

// TenantPlan represents the SaaS subscription plan & status from tenant-iam-service.
type TenantPlan struct {
	PlanCode           string // FREE, PRO, ENTERPRISE
	SubscriptionStatus string // ACTIVE, TRIAL, PAST_DUE, CANCELED
}

// TenantClient communicates with tenant-iam-service (gRPC) for tenant settings and finance RBAC.
type TenantClient interface {
	GetApprovalThreshold(ctx context.Context, tenantID uuid.UUID) (int64, error)
	GetTenantPlan(ctx context.Context, tenantID uuid.UUID) (TenantPlan, error)
	VerifyMembership(ctx context.Context, tenantID, userID uuid.UUID) (FinanceMembership, error)
}

// CreateJournalParams bundles parameters for atomically inserting a journal entry + lines + optional outbox event.
type CreateJournalParams struct {
	Entry                   entity.JournalEntry
	CheckRestrictedFundID   *uuid.UUID // When non-nil, locks fund FOR UPDATE and enforces balance >= ExpenseAmount
	RestrictedExpenseAmount int64
	OutboxEventType         string
	OutboxPayload           []byte
}

// LedgerRepository defines persistence operations for ledger_db (all RLS-enforced via WithTenantTx).
type LedgerRepository interface {
	// SeedDefaultISAK35 idempotently seeds default ISAK 35 funds and accounts for the tenant in ctx.
	SeedDefaultISAK35(ctx context.Context, funds []entity.DefaultFundSeed, accounts []entity.DefaultAccountSeed) error

	ListFunds(ctx context.Context) ([]entity.Fund, error)
	GetFund(ctx context.Context, fundID uuid.UUID) (*entity.Fund, error)
	CreateFund(ctx context.Context, fund entity.Fund) (*entity.Fund, error)
	UpdateFund(ctx context.Context, fund entity.Fund) (*entity.Fund, error)

	ListAccounts(ctx context.Context) ([]entity.Account, error)
	GetAccount(ctx context.Context, accountID uuid.UUID) (*entity.Account, error)
	CreateAccount(ctx context.Context, account entity.Account) (*entity.Account, error)
	UpdateAccount(ctx context.Context, account entity.Account) (*entity.Account, error)
	DeactivateAccount(ctx context.Context, accountID uuid.UUID) error

	ListJournals(ctx context.Context, limit, offset int) ([]entity.JournalEntry, error)
	GetJournalByID(ctx context.Context, journalID uuid.UUID) (*entity.JournalEntry, error)

	// CreateJournal atomically checks idempotency, closed period, optional restricted fund balance (FOR UPDATE),
	// inserts journal_entries + journal_lines, and writes outbox_events when Entry.Status == POSTED.
	CreateJournal(ctx context.Context, params CreateJournalParams) (*entity.JournalEntry, error)

	// SubmitDraftJournal transitions a DRAFT journal to POSTED or PENDING_APPROVAL atomically,
	// checking closed period, restricted fund balance, and writing outbox_events when POSTED.
	SubmitDraftJournal(ctx context.Context, journalID uuid.UUID, targetStatus entity.JournalStatus, outboxEventType string) (*entity.JournalEntry, error)

	// ApproveJournal transitions a PENDING_APPROVAL journal to POSTED (checking restricted fund balance
	// and closed period) and writes `masjidfin.ledger.journal_posted` to outbox_events atomically.
	ApproveJournal(ctx context.Context, journalID, approverID uuid.UUID, outboxEventType string) (*entity.JournalEntry, error)

	// RejectJournal transitions a PENDING_APPROVAL journal to REJECTED, recording reason & rejector
	// and writing an audit outbox event atomically.
	RejectJournal(ctx context.Context, journalID, rejectorID uuid.UUID, reason, outboxEventType string) (*entity.JournalEntry, error)

	// ReverseJournal creates a POSTED reversal entry swapping debit/credit of a POSTED entry
	// and writes `masjidfin.ledger.journal_posted` to outbox_events atomically.
	ReverseJournal(ctx context.Context, originalID uuid.UUID, reversalEntry entity.JournalEntry, outboxEventType string, outboxPayload []byte) (*entity.JournalEntry, error)

	// CloseFiscalPeriod marks (year, month) as CLOSED for the tenant in ctx.
	CloseFiscalPeriod(ctx context.Context, year, month int, closedBy uuid.UUID) (*entity.FiscalPeriod, error)

	// ListClosedFiscalPeriods returns all CLOSED fiscal periods for the tenant in ctx.
	ListClosedFiscalPeriods(ctx context.Context) ([]entity.FiscalPeriod, error)

	// GetFundSummary returns aggregated inflow, outflow, and balance per fund for POSTED journals.
	GetFundSummary(ctx context.Context, asOf *time.Time) ([]entity.FundSummary, error)

	// Bank Reconciliation operations (all RLS-enforced).
	ListReconciliations(ctx context.Context, status string) ([]entity.BankReconciliationItem, error)
	ImportReconciliations(ctx context.Context, idempotencyKey string, items []entity.BankReconciliationItem) ([]entity.BankReconciliationItem, error)
	MatchReconciliation(ctx context.Context, reconciliationID, journalID, matchedBy uuid.UUID) (*entity.BankReconciliationItem, error)
	AutoMatchReconciliations(ctx context.Context, matchedBy uuid.UUID) (*entity.AutoMatchResult, error)
}
