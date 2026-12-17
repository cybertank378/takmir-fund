package entity

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/reporting-service/internal/domain/islamic"
)

// JournalPostedEvent mirrors the enriched `masjidfin.ledger.journal_posted` payload.
type JournalPostedEvent struct {
	JournalEntryID  uuid.UUID           `json:"journal_entry_id"`
	TenantID        uuid.UUID           `json:"tenant_id"`
	EntryNumber     string              `json:"entry_number"`
	TransactionDate string              `json:"transaction_date"`
	Description     string              `json:"description"`
	SourceType      string              `json:"source_type"`
	Lines           []JournalPostedLine `json:"lines"`
}

type JournalPostedLine struct {
	ID              uuid.UUID `json:"id"`
	AccountID       uuid.UUID `json:"account_id"`
	AccountCode     string    `json:"account_code"`
	AccountName     string    `json:"account_name"`
	AccountType     string    `json:"account_type"`
	FundID          uuid.UUID `json:"fund_id"`
	FundCode        string    `json:"fund_code"`
	FundName        string    `json:"fund_name"`
	RestrictionType string    `json:"restriction_type"`
	Debit           int64     `json:"debit"`
	Credit          int64     `json:"credit"`
}

type FundBalance struct {
	FundID          uuid.UUID `json:"fund_id"`
	FundCode        string    `json:"fund_code"`
	FundName        string    `json:"fund_name"`
	RestrictionType string    `json:"restriction_type"`
	TotalInflow     int64     `json:"total_inflow"`
	TotalOutflow    int64     `json:"total_outflow"`
	Balance         int64     `json:"balance"`
}

type AccountBalanceItem struct {
	AccountCode     string `json:"account_code"`
	AccountName     string `json:"account_name"`
	AccountType     string `json:"account_type"`
	RestrictionType string `json:"restriction_type"`
	Balance         int64  `json:"balance"`
}

type WeeklyCashTx struct {
	TransactionDate string `json:"transaction_date"`
	EntryNumber     string `json:"entry_number"`
	Description     string `json:"description"`
	FundCode        string `json:"fund_code"`
	Inflow          int64  `json:"inflow"`
	Outflow         int64  `json:"outflow"`
}

// WeeklyFridayReport is the Mosque Friday announcement cash report.
type WeeklyFridayReport struct {
	StartDate      string         `json:"start_date"`
	EndDate        string         `json:"end_date"`
	TotalInflow    int64          `json:"total_inflow"`
	TotalOutflow   int64          `json:"total_outflow"`
	NetChange      int64          `json:"net_change"`
	ClosingBalance int64          `json:"closing_balance"`
	FundBalances   []FundBalance  `json:"fund_balances"`
	Transactions   []WeeklyCashTx `json:"transactions"`
}

// ISAK35FinancialPosition is the Statement of Financial Position (Neraca ISAK 35).
type ISAK35FinancialPosition struct {
	GeneratedAt             time.Time            `json:"generated_at"`
	Assets                  []AccountBalanceItem `json:"assets"`
	Liabilities             []AccountBalanceItem `json:"liabilities"`
	NetAssetsUnrestricted   int64                `json:"net_assets_unrestricted"`
	NetAssetsRestricted     int64                `json:"net_assets_restricted"`
	TotalAssets             int64                `json:"total_assets"`
	TotalLiabilities        int64                `json:"total_liabilities"`
	TotalNetAssets          int64                `json:"total_net_assets"`
}

// ISAK35ComprehensiveIncome is the Statement of Comprehensive Income (Laporan Aktivitas ISAK 35).
type ISAK35ComprehensiveIncome struct {
	StartDate                string               `json:"start_date"`
	EndDate                  string               `json:"end_date"`
	UnrestrictedRevenues     []AccountBalanceItem `json:"unrestricted_revenues"`
	UnrestrictedExpenses     []AccountBalanceItem `json:"unrestricted_expenses"`
	RestrictedRevenues       []AccountBalanceItem `json:"restricted_revenues"`
	RestrictedExpenses       []AccountBalanceItem `json:"restricted_expenses"`
	NetUnrestrictedSurplus   int64                `json:"net_unrestricted_surplus"`
	NetRestrictedSurplus     int64                `json:"net_restricted_surplus"`
	TotalComprehensiveIncome int64                `json:"total_comprehensive_income"`
}

// RamadanDailyReport is the daily financial transparency report shown on Mosque TV Display
// every day throughout the month of Ramadan (all monetary fields strictly int64 Rupiah).
type RamadanDailyReport struct {
	Date           string         `json:"date"`
	HijriDate      string         `json:"hijri_date"`
	RamadanDay     int            `json:"ramadan_day"`
	OpeningBalance int64          `json:"opening_balance"`
	TodayInflow    int64          `json:"today_inflow"`
	TodayOutflow   int64          `json:"today_outflow"`
	TodayNetChange int64          `json:"today_net_change"`
	ClosingBalance int64          `json:"closing_balance"`
	FundBalances   []FundBalance  `json:"fund_balances"`
	Transactions   []WeeklyCashTx `json:"transactions"`
}

// TVSummary is the real-time public mosque TV display payload consumed by the Next.js UI.
// Combines live fund balances, weekly Friday financial report, daily Ramadan financial report,
// Islamic Hijri date (with Islamic month name), and 5-daily prayer times computed from the
// mosque's latitude & longitude in TakmirDigital (/api/mosques/*).
type TVSummary struct {
	Slug               string              `json:"slug"`
	MosqueName         string              `json:"mosque_name,omitempty"`
	MosqueAddress      string              `json:"mosque_address,omitempty"`
	UpdatedAt          time.Time           `json:"updated_at"`
	GregorianDate      string              `json:"gregorian_date"`
	DayNameID          string              `json:"day_name_id"`
	IsFriday           bool                `json:"is_friday"`
	DisplayMode        string              `json:"display_mode"` // RAMADAN_DAILY | FRIDAY_WEEKLY | STANDARD_WEEKLY
	HijriDate          islamic.HijriDate   `json:"hijri_date"`
	PrayerTimes        islamic.PrayerTimes `json:"prayer_times"`
	TotalUnrestricted  int64               `json:"total_unrestricted"`
	TotalRestricted    int64               `json:"total_restricted"`
	TotalBalance       int64               `json:"total_balance"`
	Funds              []FundBalance       `json:"funds"`
	WeeklyFridayReport *WeeklyFridayReport `json:"weekly_friday_report,omitempty"`
	RamadanDailyReport *RamadanDailyReport `json:"ramadan_daily_report,omitempty"`
}

// ReportJob tracks an asynchronous PDF/Excel report generation request.
type ReportJob struct {
	ID           uuid.UUID       `json:"id"`
	TenantID     uuid.UUID       `json:"tenant_id"`
	JobType      string          `json:"job_type"`      // DONATION_SUMMARY, FINANCIAL_STATEMENT, WEEKLY_FRIDAY
	OutputFormat string          `json:"output_format"` // PDF, XLSX
	Status       string          `json:"status"`        // PENDING, PROCESSING, COMPLETED, FAILED
	RequestedBy  uuid.UUID       `json:"requested_by"`
	Parameters   json.RawMessage `json:"parameters"`
	FileURL      *string         `json:"file_url,omitempty"`
	ErrorMessage *string         `json:"error_message,omitempty"`
	StartedAt    *time.Time      `json:"started_at,omitempty"`
	CompletedAt  *time.Time      `json:"completed_at,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
}

// FormatRupiah formats an int64 Rupiah amount as "Rp 1.250.000" without using float64.
func FormatRupiah(amount int64) string {
	neg := amount < 0
	if neg {
		amount = -amount
	}
	s := fmt.Sprintf("%d", amount)
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	if s != "" {
		parts = append([]string{s}, parts...)
	}
	formatted := "Rp " + strings.Join(parts, ".")
	if neg {
		return "-" + formatted
	}
	return formatted
}
