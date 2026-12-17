package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/reporting-service/internal/domain/entity"
	"github.com/masjidfin/backend/services/reporting-service/internal/domain/islamic"
)

// ErrReportJobNotFound is returned when a report job does not exist in the caller's tenant.
var ErrReportJobNotFound = errors.New("report job not found")

type ReportRepository struct {
	txMgr *database.TxManager
}

func NewReportRepository(txMgr *database.TxManager) *ReportRepository {
	return &ReportRepository{txMgr: txMgr}
}

// ApplyJournalPosted idempotently projects a `masjidfin.ledger.journal_posted` event
// into fund_balances, account_balances, and journal_read_ledger.
// Returns applied=false when the event was already processed (idempotent).
func (r *ReportRepository) ApplyJournalPosted(ctx context.Context, ev entity.JournalPostedEvent) (bool, error) {
	scopedCtx := tenantctx.WithTenantID(ctx, ev.TenantID)
	applied := false

	txDate, err := time.Parse("2006-01-02", ev.TransactionDate)
	if err != nil {
		txDate = time.Now().UTC()
	}

	err = r.txMgr.WithTenantTx(scopedCtx, func(ctx context.Context, tx pgx.Tx) error {
		// 1. Idempotency guard: skip if journal_entry_id was already projected.
		tag, err := tx.Exec(ctx, `
			INSERT INTO processed_journal_events (tenant_id, journal_entry_id)
			VALUES ($1, $2)
			ON CONFLICT (tenant_id, journal_entry_id) DO NOTHING
		`, ev.TenantID, ev.JournalEntryID)
		if err != nil {
			return fmt.Errorf("insert processed_journal_events: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}

		for _, l := range ev.Lines {
			// 2. Update account_balances.
			if _, err := tx.Exec(ctx, `
				INSERT INTO account_balances (
					tenant_id, account_id, fund_id, account_code, account_name,
					account_type, restriction_type, total_debit, total_credit
				)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
				ON CONFLICT (tenant_id, account_id, fund_id)
				DO UPDATE SET
					account_name = EXCLUDED.account_name,
					total_debit  = account_balances.total_debit + EXCLUDED.total_debit,
					total_credit = account_balances.total_credit + EXCLUDED.total_credit,
					updated_at   = NOW()
			`, ev.TenantID, l.AccountID, l.FundID, l.AccountCode, l.AccountName,
				l.AccountType, l.RestrictionType, l.Debit, l.Credit); err != nil {
				return fmt.Errorf("upsert account_balances: %w", err)
			}

			// 3. Update fund_balances for REVENUE & EXPENSE lines.
			var inflow, outflow int64
			switch l.AccountType {
			case "REVENUE":
				inflow = l.Credit - l.Debit
			case "EXPENSE":
				outflow = l.Debit - l.Credit
			}
			if inflow != 0 || outflow != 0 {
				delta := inflow - outflow
				if _, err := tx.Exec(ctx, `
					INSERT INTO fund_balances (
						tenant_id, fund_id, fund_code, fund_name, restriction_type,
						total_inflow, total_outflow, balance
					)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
					ON CONFLICT (tenant_id, fund_id)
					DO UPDATE SET
						fund_name     = EXCLUDED.fund_name,
						total_inflow  = fund_balances.total_inflow + EXCLUDED.total_inflow,
						total_outflow = fund_balances.total_outflow + EXCLUDED.total_outflow,
						balance       = fund_balances.balance + EXCLUDED.balance,
						updated_at    = NOW()
				`, ev.TenantID, l.FundID, l.FundCode, l.FundName, l.RestrictionType,
					inflow, outflow, delta); err != nil {
					return fmt.Errorf("upsert fund_balances: %w", err)
				}
			}

			// 4. Append to journal_read_ledger for period queries & Weekly Friday report.
			lineID := l.ID
			if lineID == uuid.Nil {
				lineID = uuid.Must(uuid.NewV7())
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO journal_read_ledger (
					id, tenant_id, journal_entry_id, entry_number, transaction_date, description,
					fund_id, fund_code, fund_name, restriction_type,
					account_id, account_code, account_name, account_type, debit, credit
				)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
				ON CONFLICT (id) DO NOTHING
			`, lineID, ev.TenantID, ev.JournalEntryID, ev.EntryNumber, txDate, ev.Description,
				l.FundID, l.FundCode, l.FundName, l.RestrictionType,
				l.AccountID, l.AccountCode, l.AccountName, l.AccountType, l.Debit, l.Credit); err != nil {
				return fmt.Errorf("insert journal_read_ledger: %w", err)
			}
		}

		applied = true
		return nil
	})
	return applied, err
}

func (r *ReportRepository) GetFundBalances(ctx context.Context) ([]entity.FundBalance, error) {
	var out []entity.FundBalance
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT fund_id, fund_code, fund_name, restriction_type, total_inflow, total_outflow, balance
			FROM fund_balances
			ORDER BY fund_code ASC
		`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var fb entity.FundBalance
			if err := rows.Scan(&fb.FundID, &fb.FundCode, &fb.FundName, &fb.RestrictionType, &fb.TotalInflow, &fb.TotalOutflow, &fb.Balance); err != nil {
				return err
			}
			out = append(out, fb)
		}
		return rows.Err()
	})
	return out, err
}

// GetRamadanDailyReport returns the daily financial report for a specific day during Ramadan
// (today's inflows, outflows, opening/closing balance, and transactions in int64 Rupiah).
func (r *ReportRepository) GetRamadanDailyReport(ctx context.Context, date time.Time, hijri islamic.HijriDate) (*entity.RamadanDailyReport, error) {
	day := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, date.Location())
	daily, err := r.GetWeeklyFridayReport(ctx, day, day)
	if err != nil {
		return nil, err
	}
	return &entity.RamadanDailyReport{
		Date:           day.Format("2006-01-02"),
		HijriDate:      hijri.Formatted,
		RamadanDay:     hijri.RamadanDay,
		OpeningBalance: daily.ClosingBalance - daily.NetChange,
		TodayInflow:    daily.TotalInflow,
		TodayOutflow:   daily.TotalOutflow,
		TodayNetChange: daily.NetChange,
		ClosingBalance: daily.ClosingBalance,
		FundBalances:   daily.FundBalances,
		Transactions:   daily.Transactions,
	}, nil
}

func (r *ReportRepository) GetWeeklyFridayReport(ctx context.Context, startDate, endDate time.Time) (*entity.WeeklyFridayReport, error) {
	rep := &entity.WeeklyFridayReport{
		StartDate:    startDate.Format("2006-01-02"),
		EndDate:      endDate.Format("2006-01-02"),
		FundBalances: []entity.FundBalance{},
		Transactions: []entity.WeeklyCashTx{},
	}

	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		// Current fund balances.
		fRows, err := tx.Query(ctx, `
			SELECT fund_id, fund_code, fund_name, restriction_type, total_inflow, total_outflow, balance
			FROM fund_balances
			ORDER BY fund_code ASC
		`)
		if err != nil {
			return err
		}
		for fRows.Next() {
			var fb entity.FundBalance
			if err := fRows.Scan(&fb.FundID, &fb.FundCode, &fb.FundName, &fb.RestrictionType, &fb.TotalInflow, &fb.TotalOutflow, &fb.Balance); err != nil {
				fRows.Close()
				return err
			}
			rep.ClosingBalance += fb.Balance
			rep.FundBalances = append(rep.FundBalances, fb)
		}
		fRows.Close()
		if err := fRows.Err(); err != nil {
			return err
		}

		// Period inflows & outflows.
		tRows, err := tx.Query(ctx, `
			SELECT
				to_char(transaction_date, 'YYYY-MM-DD'),
				entry_number,
				description,
				fund_code,
				SUM(CASE WHEN account_type = 'REVENUE' THEN credit - debit ELSE 0 END) AS inflow,
				SUM(CASE WHEN account_type = 'EXPENSE' THEN debit - credit ELSE 0 END) AS outflow
			FROM journal_read_ledger
			WHERE transaction_date >= $1::date AND transaction_date <= $2::date
			  AND account_type IN ('REVENUE', 'EXPENSE')
			GROUP BY transaction_date, entry_number, description, fund_code
			ORDER BY transaction_date ASC, entry_number ASC
		`, rep.StartDate, rep.EndDate)
		if err != nil {
			return err
		}
		defer tRows.Close()
		for tRows.Next() {
			var item entity.WeeklyCashTx
			if err := tRows.Scan(&item.TransactionDate, &item.EntryNumber, &item.Description, &item.FundCode, &item.Inflow, &item.Outflow); err != nil {
				return err
			}
			rep.TotalInflow += item.Inflow
			rep.TotalOutflow += item.Outflow
			rep.Transactions = append(rep.Transactions, item)
		}
		rep.NetChange = rep.TotalInflow - rep.TotalOutflow
		return tRows.Err()
	})
	if err != nil {
		return nil, err
	}
	return rep, nil
}

func (r *ReportRepository) GetFinancialPosition(ctx context.Context) (*entity.ISAK35FinancialPosition, error) {
	pos := &entity.ISAK35FinancialPosition{
		GeneratedAt: time.Now().UTC(),
		Assets:      []entity.AccountBalanceItem{},
		Liabilities: []entity.AccountBalanceItem{},
	}

	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT account_code, account_name, account_type, restriction_type,
			       SUM(total_debit) AS d, SUM(total_credit) AS c
			FROM account_balances
			GROUP BY account_code, account_name, account_type, restriction_type
			ORDER BY account_code ASC
		`)
		if err != nil {
			return err
		}
		defer rows.Close()

		for rows.Next() {
			var item entity.AccountBalanceItem
			var d, c int64
			if err := rows.Scan(&item.AccountCode, &item.AccountName, &item.AccountType, &item.RestrictionType, &d, &c); err != nil {
				return err
			}
			switch item.AccountType {
			case "ASSET":
				item.Balance = d - c
				pos.TotalAssets += item.Balance
				pos.Assets = append(pos.Assets, item)
			case "LIABILITY":
				item.Balance = c - d
				pos.TotalLiabilities += item.Balance
				pos.Liabilities = append(pos.Liabilities, item)
			case "NET_ASSET", "REVENUE", "EXPENSE":
				netDelta := c - d
				if item.RestrictionType == "RESTRICTED" {
					pos.NetAssetsRestricted += netDelta
				} else {
					pos.NetAssetsUnrestricted += netDelta
				}
			}
		}
		pos.TotalNetAssets = pos.NetAssetsUnrestricted + pos.NetAssetsRestricted
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return pos, nil
}

func (r *ReportRepository) GetComprehensiveIncome(ctx context.Context, startDate, endDate time.Time) (*entity.ISAK35ComprehensiveIncome, error) {
	rep := &entity.ISAK35ComprehensiveIncome{
		StartDate:            startDate.Format("2006-01-02"),
		EndDate:              endDate.Format("2006-01-02"),
		UnrestrictedRevenues: []entity.AccountBalanceItem{},
		UnrestrictedExpenses: []entity.AccountBalanceItem{},
		RestrictedRevenues:   []entity.AccountBalanceItem{},
		RestrictedExpenses:   []entity.AccountBalanceItem{},
	}

	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT account_code, account_name, account_type, restriction_type,
			       SUM(debit) AS d, SUM(credit) AS c
			FROM journal_read_ledger
			WHERE transaction_date >= $1::date AND transaction_date <= $2::date
			  AND account_type IN ('REVENUE', 'EXPENSE')
			GROUP BY account_code, account_name, account_type, restriction_type
			ORDER BY account_code ASC
		`, rep.StartDate, rep.EndDate)
		if err != nil {
			return err
		}
		defer rows.Close()

		for rows.Next() {
			var item entity.AccountBalanceItem
			var d, c int64
			if err := rows.Scan(&item.AccountCode, &item.AccountName, &item.AccountType, &item.RestrictionType, &d, &c); err != nil {
				return err
			}
			if item.AccountType == "REVENUE" {
				item.Balance = c - d
				if item.RestrictionType == "RESTRICTED" {
					rep.RestrictedRevenues = append(rep.RestrictedRevenues, item)
					rep.NetRestrictedSurplus += item.Balance
				} else {
					rep.UnrestrictedRevenues = append(rep.UnrestrictedRevenues, item)
					rep.NetUnrestrictedSurplus += item.Balance
				}
			} else {
				item.Balance = d - c
				if item.RestrictionType == "RESTRICTED" {
					rep.RestrictedExpenses = append(rep.RestrictedExpenses, item)
					rep.NetRestrictedSurplus -= item.Balance
				} else {
					rep.UnrestrictedExpenses = append(rep.UnrestrictedExpenses, item)
					rep.NetUnrestrictedSurplus -= item.Balance
				}
			}
		}
		rep.TotalComprehensiveIncome = rep.NetUnrestrictedSurplus + rep.NetRestrictedSurplus
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return rep, nil
}

func (r *ReportRepository) CreateReportJob(ctx context.Context, job entity.ReportJob) (*entity.ReportJob, error) {
	if job.ID == uuid.Nil {
		job.ID = uuid.Must(uuid.NewV7())
	}
	if len(job.Parameters) == 0 {
		job.Parameters = []byte(`{}`)
	}
	var created entity.ReportJob
	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO report_jobs (id, tenant_id, job_type, output_format, status, requested_by, parameters)
			VALUES ($1, $2, $3, $4, 'PENDING', $5, $6)
			RETURNING id, tenant_id, job_type, output_format, status, requested_by, parameters,
			          file_url, error_message, started_at, completed_at, created_at
		`, job.ID, job.TenantID, job.JobType, job.OutputFormat, job.RequestedBy, job.Parameters).Scan(
			&created.ID, &created.TenantID, &created.JobType, &created.OutputFormat, &created.Status,
			&created.RequestedBy, &created.Parameters, &created.FileURL, &created.ErrorMessage,
			&created.StartedAt, &created.CompletedAt, &created.CreatedAt,
		)
	})
	if err != nil {
		return nil, err
	}
	return &created, nil
}

func (r *ReportRepository) GetReportJob(ctx context.Context, jobID uuid.UUID) (*entity.ReportJob, error) {
	var job entity.ReportJob
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT id, tenant_id, job_type, output_format, status, requested_by, parameters,
			       file_url, error_message, started_at, completed_at, created_at
			FROM report_jobs WHERE id = $1
		`, jobID).Scan(
			&job.ID, &job.TenantID, &job.JobType, &job.OutputFormat, &job.Status,
			&job.RequestedBy, &job.Parameters, &job.FileURL, &job.ErrorMessage,
			&job.StartedAt, &job.CompletedAt, &job.CreatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrReportJobNotFound
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func (r *ReportRepository) ListReportJobs(ctx context.Context, limit int) ([]entity.ReportJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var out []entity.ReportJob
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, job_type, output_format, status, requested_by, parameters,
			       file_url, error_message, started_at, completed_at, created_at
			FROM report_jobs
			ORDER BY created_at DESC
			LIMIT $1
		`, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var j entity.ReportJob
			if err := rows.Scan(
				&j.ID, &j.TenantID, &j.JobType, &j.OutputFormat, &j.Status,
				&j.RequestedBy, &j.Parameters, &j.FileURL, &j.ErrorMessage,
				&j.StartedAt, &j.CompletedAt, &j.CreatedAt,
			); err != nil {
				return err
			}
			out = append(out, j)
		}
		return rows.Err()
	})
	return out, err
}

func (r *ReportRepository) MarkJobProcessing(ctx context.Context, jobID uuid.UUID) error {
	return r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE report_jobs SET status = 'PROCESSING', started_at = NOW() WHERE id = $1`, jobID)
		return err
	})
}

func (r *ReportRepository) MarkJobCompleted(ctx context.Context, jobID uuid.UUID, fileURL string) error {
	return r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE report_jobs SET status = 'COMPLETED', file_url = $1, completed_at = NOW() WHERE id = $2`, fileURL, jobID)
		return err
	})
}

func (r *ReportRepository) MarkJobFailed(ctx context.Context, jobID uuid.UUID, errMsg string) error {
	return r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE report_jobs SET status = 'FAILED', error_message = $1, completed_at = NOW() WHERE id = $2`, errMsg, jobID)
		return err
	})
}
