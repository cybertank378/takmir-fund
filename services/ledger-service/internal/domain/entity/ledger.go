package entity

import (
	"time"

	"github.com/google/uuid"
)

type RestrictionType string

const (
	RestrictionUnrestricted RestrictionType = "UNRESTRICTED"
	RestrictionRestricted   RestrictionType = "RESTRICTED"
)

type AccountType string

const (
	AccountAsset     AccountType = "ASSET"
	AccountLiability AccountType = "LIABILITY"
	AccountNetAsset  AccountType = "NET_ASSET"
	AccountRevenue   AccountType = "REVENUE"
	AccountExpense   AccountType = "EXPENSE"
)

type NormalBalance string

const (
	NormalDebit  NormalBalance = "DEBIT"
	NormalCredit NormalBalance = "CREDIT"
)

type JournalStatus string

const (
	StatusDraft           JournalStatus = "DRAFT"
	StatusPendingApproval JournalStatus = "PENDING_APPROVAL"
	StatusPosted          JournalStatus = "POSTED"
	StatusRejected        JournalStatus = "REJECTED"
)

type SourceType string

const (
	SourceManual   SourceType = "MANUAL"
	SourceDonation SourceType = "DONATION"
	SourceReversal SourceType = "REVERSAL"
	SourceClosing  SourceType = "CLOSING"
)

type PeriodStatus string

const (
	PeriodOpen   PeriodStatus = "OPEN"
	PeriodClosed PeriodStatus = "CLOSED"
)

// Fund represents an ISAK 35 fund bucket (Unrestricted vs Restricted).
type Fund struct {
	ID              uuid.UUID       `json:"id"`
	TenantID        uuid.UUID       `json:"tenant_id"`
	Code            string          `json:"code"`
	Name            string          `json:"name"`
	Description     string          `json:"description,omitempty"`
	RestrictionType RestrictionType `json:"restriction_type"`
	IsSystem        bool            `json:"is_system"`
	IsActive        bool            `json:"is_active"`
	CreatedAt       time.Time       `json:"created_at"`
}

// IsDefaultSystemFundCode reports whether a fund code belongs to the core ISAK 35 system funds.
func IsDefaultSystemFundCode(code string) bool {
	switch code {
	case "OPR", "ZKT", "WKF", "PMB", "YTM":
		return true
	default:
		return false
	}
}

// Account represents a Chart of Accounts (COA) entry.
type Account struct {
	ID            uuid.UUID     `json:"id"`
	TenantID      uuid.UUID     `json:"tenant_id"`
	FundID        *uuid.UUID    `json:"fund_id,omitempty"`
	ParentID      *uuid.UUID    `json:"parent_id,omitempty"`
	Code          string        `json:"code"`
	Name          string        `json:"name"`
	AccountType   AccountType   `json:"account_type"`
	NormalBalance NormalBalance `json:"normal_balance"`
	IsSystem      bool          `json:"is_system"`
	IsActive      bool          `json:"is_active"`
	CreatedAt     time.Time     `json:"created_at"`
}

// JournalEntry is an immutable double-entry header once POSTED.
type JournalEntry struct {
	ID              uuid.UUID     `json:"id"`
	TenantID        uuid.UUID     `json:"tenant_id"`
	EntryNumber     string        `json:"entry_number"`
	IdempotencyKey  string        `json:"idempotency_key"`
	TransactionDate time.Time     `json:"transaction_date"`
	Description     string        `json:"description"`
	SourceType      SourceType    `json:"source_type"`
	SourceID        *uuid.UUID    `json:"source_id,omitempty"`
	Status          JournalStatus `json:"status"`
	ReceiptURL      *string       `json:"receipt_url,omitempty"`
	ReversedEntryID *uuid.UUID    `json:"reversed_entry_id,omitempty"`
	CreatedBy       uuid.UUID     `json:"created_by"`
	ApprovedBy      *uuid.UUID    `json:"approved_by,omitempty"`
	RejectedBy      *uuid.UUID    `json:"rejected_by,omitempty"`
	RejectedAt      *time.Time    `json:"rejected_at,omitempty"`
	RejectionReason *string       `json:"rejection_reason,omitempty"`
	PostedAt        *time.Time    `json:"posted_at,omitempty"`
	CreatedAt       time.Time     `json:"created_at"`
	Lines           []JournalLine `json:"lines,omitempty"`
}

// JournalLine represents one debit or credit leg (int64 Rupiah, NEVER float).
type JournalLine struct {
	ID             uuid.UUID `json:"id"`
	TenantID       uuid.UUID `json:"tenant_id"`
	JournalEntryID uuid.UUID `json:"journal_entry_id"`
	AccountID      uuid.UUID `json:"account_id"`
	FundID         uuid.UUID `json:"fund_id"`
	Debit          int64     `json:"debit"`
	Credit         int64     `json:"credit"`
	Memo           *string   `json:"memo,omitempty"`
}

// FiscalPeriod tracks monthly closing state per tenant.
type FiscalPeriod struct {
	ID        uuid.UUID    `json:"id"`
	TenantID  uuid.UUID    `json:"tenant_id"`
	Year      int          `json:"year"`
	Month     int          `json:"month"`
	Status    PeriodStatus `json:"status"`
	ClosedBy  *uuid.UUID   `json:"closed_by,omitempty"`
	ClosedAt  *time.Time   `json:"closed_at,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
}

// FundSummary holds aggregated net balance per fund (int64 Rupiah).
type FundSummary struct {
	FundID          uuid.UUID       `json:"fund_id"`
	Code            string          `json:"code"`
	Name            string          `json:"name"`
	RestrictionType RestrictionType `json:"restriction_type"`
	TotalInflow     int64           `json:"total_inflow"`
	TotalOutflow    int64           `json:"total_outflow"`
	Balance         int64           `json:"balance"`
}

type ReconciliationDirection string

const (
	ReconciliationInflow  ReconciliationDirection = "INFLOW"
	ReconciliationOutflow ReconciliationDirection = "OUTFLOW"
)

type ReconciliationStatus string

const (
	ReconciliationUnmatched ReconciliationStatus = "UNMATCHED"
	ReconciliationMatched   ReconciliationStatus = "MATCHED"
)

// BankReconciliationItem represents one imported bank mutation CSV row.
type BankReconciliationItem struct {
	ID               uuid.UUID               `json:"id"`
	TenantID         uuid.UUID               `json:"tenant_id"`
	BatchID          uuid.UUID               `json:"batch_id"`
	IdempotencyKey   *string                 `json:"idempotency_key,omitempty"`
	AccountID        *uuid.UUID              `json:"account_id,omitempty"`
	TransactionDate  time.Time               `json:"transaction_date"`
	Description      string                  `json:"description"`
	Amount           int64                   `json:"amount"` // Rupiah integer (int64)
	Direction        ReconciliationDirection `json:"direction"`
	ReferenceNo      string                  `json:"reference_no,omitempty"`
	Status           ReconciliationStatus    `json:"status"`
	MatchedJournalID *uuid.UUID              `json:"matched_journal_id,omitempty"`
	MatchedBy        *uuid.UUID              `json:"matched_by,omitempty"`
	MatchedAt        *time.Time              `json:"matched_at,omitempty"`
	CreatedBy        uuid.UUID               `json:"created_by"`
	CreatedAt        time.Time               `json:"created_at"`
}

// AutoMatchResult summarizes automatic bank reconciliation matching.
type AutoMatchResult struct {
	MatchedCount int                      `json:"matched_count"`
	MatchedItems []BankReconciliationItem `json:"matched_items"`
}

// DefaultFundSeed defines a standard ISAK 35 mosque fund.
type DefaultFundSeed struct {
	Code            string
	Name            string
	RestrictionType RestrictionType
}

// DefaultAccountSeed defines a standard ISAK 35 mosque COA account.
type DefaultAccountSeed struct {
	Code          string
	Name          string
	AccountType   AccountType
	NormalBalance NormalBalance
	FundCode      string // optional fund code linkage
}

// DefaultISAK35Funds returns the standard 5 ISAK 35 mosque fund buckets.
func DefaultISAK35Funds() []DefaultFundSeed {
	return []DefaultFundSeed{
		{Code: "OPR", Name: "Dana Operasional / Infaq Umum", RestrictionType: RestrictionUnrestricted},
		{Code: "ZKT", Name: "Dana Zakat", RestrictionType: RestrictionRestricted},
		{Code: "WKF", Name: "Dana Wakaf", RestrictionType: RestrictionRestricted},
		{Code: "PMB", Name: "Dana Pembangunan", RestrictionType: RestrictionRestricted},
		{Code: "YTM", Name: "Dana Yatim & Dhuafa", RestrictionType: RestrictionRestricted},
	}
}

// DefaultISAK35Accounts returns the standard ISAK 35 Chart of Accounts for Indonesian mosques.
func DefaultISAK35Accounts() []DefaultAccountSeed {
	return []DefaultAccountSeed{
		{Code: "1101", Name: "Kas Tunai Masjid", AccountType: AccountAsset, NormalBalance: NormalDebit},
		{Code: "1102", Name: "Bank Operasional", AccountType: AccountAsset, NormalBalance: NormalDebit, FundCode: "OPR"},
		{Code: "1103", Name: "Bank Dana Terikat", AccountType: AccountAsset, NormalBalance: NormalDebit},
		{Code: "3101", Name: "Aset Neto Tanpa Pembatasan", AccountType: AccountNetAsset, NormalBalance: NormalCredit, FundCode: "OPR"},
		{Code: "3201", Name: "Aset Neto Dengan Pembatasan", AccountType: AccountNetAsset, NormalBalance: NormalCredit},
		{Code: "4101", Name: "Penerimaan Infaq & Kotak Amal", AccountType: AccountRevenue, NormalBalance: NormalCredit, FundCode: "OPR"},
		{Code: "4201", Name: "Penerimaan Zakat", AccountType: AccountRevenue, NormalBalance: NormalCredit, FundCode: "ZKT"},
		{Code: "4202", Name: "Penerimaan Wakaf & Pembangunan", AccountType: AccountRevenue, NormalBalance: NormalCredit, FundCode: "PMB"},
		{Code: "5101", Name: "Beban Operasional & Utilitas Masjid", AccountType: AccountExpense, NormalBalance: NormalDebit, FundCode: "OPR"},
		{Code: "5201", Name: "Penyaluran Dana Terikat", AccountType: AccountExpense, NormalBalance: NormalDebit},
	}
}
