package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/port"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/service"
)

// LedgerRepository implements port.LedgerRepository using pgx/v5 and RLS-enforced TxManager.
type LedgerRepository struct {
	txMgr *database.TxManager
}

// NewLedgerRepository constructs a PostgreSQL-backed LedgerRepository.
func NewLedgerRepository(txMgr *database.TxManager) *LedgerRepository {
	return &LedgerRepository{txMgr: txMgr}
}

func (r *LedgerRepository) SeedDefaultISAK35(
	ctx context.Context,
	funds []entity.DefaultFundSeed,
	accounts []entity.DefaultAccountSeed,
) error {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return domain.ErrMissingTenantID
	}

	return r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		const insertFundSQL = `
			INSERT INTO funds (id, tenant_id, code, name, restriction_type, is_active)
			VALUES ($1, $2, $3, $4, $5, TRUE)
			ON CONFLICT (tenant_id, code) DO NOTHING
		`
		for _, f := range funds {
			if _, err := tx.Exec(ctx, insertFundSQL,
				uuid.Must(uuid.NewV7()), tenantID, f.Code, f.Name, string(f.RestrictionType),
			); err != nil {
				return fmt.Errorf("seed fund %s: %w", f.Code, err)
			}
		}

		// Load fund IDs by code so accounts can link to their default fund.
		fundByCode := make(map[string]uuid.UUID, len(funds))
		rows, err := tx.Query(ctx, "SELECT id, code FROM funds")
		if err != nil {
			return fmt.Errorf("load seeded funds: %w", err)
		}
		for rows.Next() {
			var id uuid.UUID
			var code string
			if err := rows.Scan(&id, &code); err != nil {
				rows.Close()
				return err
			}
			fundByCode[code] = id
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		const insertAccSQL = `
			INSERT INTO accounts (id, tenant_id, fund_id, code, name, account_type, normal_balance, is_system, is_active)
			VALUES ($1, $2, $3, $4, $5, $6, $7, TRUE, TRUE)
			ON CONFLICT (tenant_id, code) DO NOTHING
		`
		for _, a := range accounts {
			var fundID *uuid.UUID
			if a.FundCode != "" {
				if id, exists := fundByCode[a.FundCode]; exists {
					fid := id
					fundID = &fid
				}
			}
			if _, err := tx.Exec(ctx, insertAccSQL,
				uuid.Must(uuid.NewV7()), tenantID, fundID, a.Code, a.Name,
				string(a.AccountType), string(a.NormalBalance),
			); err != nil {
				return fmt.Errorf("seed account %s: %w", a.Code, err)
			}
		}

		return nil
	})
}

func (r *LedgerRepository) ListFunds(ctx context.Context) ([]entity.Fund, error) {
	var out []entity.Fund
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, code, name, restriction_type, is_active, created_at
			FROM funds
			ORDER BY code ASC
		`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var f entity.Fund
			var rt string
			if err := rows.Scan(&f.ID, &f.TenantID, &f.Code, &f.Name, &rt, &f.IsActive, &f.CreatedAt); err != nil {
				return err
			}
			f.RestrictionType = entity.RestrictionType(rt)
			out = append(out, f)
		}
		return rows.Err()
	})
	return out, err
}

func (r *LedgerRepository) GetFund(ctx context.Context, fundID uuid.UUID) (*entity.Fund, error) {
	var f entity.Fund
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var rt string
		err := tx.QueryRow(ctx, `
			SELECT id, tenant_id, code, name, restriction_type, is_active, created_at
			FROM funds WHERE id = $1
		`, fundID).Scan(&f.ID, &f.TenantID, &f.Code, &f.Name, &rt, &f.IsActive, &f.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrFundNotFound
		}
		if err != nil {
			return err
		}
		f.RestrictionType = entity.RestrictionType(rt)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func (r *LedgerRepository) ListAccounts(ctx context.Context) ([]entity.Account, error) {
	var out []entity.Account
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, fund_id, parent_id, code, name, account_type, normal_balance, is_system, is_active, created_at
			FROM accounts
			ORDER BY code ASC
		`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a entity.Account
			var at, nb string
			if err := rows.Scan(
				&a.ID, &a.TenantID, &a.FundID, &a.ParentID, &a.Code, &a.Name,
				&at, &nb, &a.IsSystem, &a.IsActive, &a.CreatedAt,
			); err != nil {
				return err
			}
			a.AccountType = entity.AccountType(at)
			a.NormalBalance = entity.NormalBalance(nb)
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

func (r *LedgerRepository) GetAccount(ctx context.Context, accountID uuid.UUID) (*entity.Account, error) {
	var a entity.Account
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var at, nb string
		err := tx.QueryRow(ctx, `
			SELECT id, tenant_id, fund_id, parent_id, code, name, account_type, normal_balance, is_system, is_active, created_at
			FROM accounts WHERE id = $1
		`, accountID).Scan(
			&a.ID, &a.TenantID, &a.FundID, &a.ParentID, &a.Code, &a.Name,
			&at, &nb, &a.IsSystem, &a.IsActive, &a.CreatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrAccountNotFound
		}
		if err != nil {
			return err
		}
		a.AccountType = entity.AccountType(at)
		a.NormalBalance = entity.NormalBalance(nb)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// DeactivateAccount soft-deactivates an account (is_active = FALSE); hard delete is forbidden.
func (r *LedgerRepository) DeactivateAccount(ctx context.Context, accountID uuid.UUID) error {
	return r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE accounts SET is_active = FALSE WHERE id = $1", accountID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrAccountNotFound
		}
		return nil
	})
}

func (r *LedgerRepository) ListJournals(ctx context.Context, limit, offset int) ([]entity.JournalEntry, error) {
	var out []entity.JournalEntry
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, entry_number, idempotency_key, transaction_date, description,
			       source_type, source_id, status, receipt_url, reversed_entry_id,
			       created_by, approved_by, posted_at, created_at
			FROM journal_entries
			ORDER BY transaction_date DESC, created_at DESC
			LIMIT $1 OFFSET $2
		`, limit, offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var j entity.JournalEntry
			var st, status string
			if err := rows.Scan(
				&j.ID, &j.TenantID, &j.EntryNumber, &j.IdempotencyKey, &j.TransactionDate, &j.Description,
				&st, &j.SourceID, &status, &j.ReceiptURL, &j.ReversedEntryID,
				&j.CreatedBy, &j.ApprovedBy, &j.PostedAt, &j.CreatedAt,
			); err != nil {
				return err
			}
			j.SourceType = entity.SourceType(st)
			j.Status = entity.JournalStatus(status)
			out = append(out, j)
		}
		return rows.Err()
	})
	return out, err
}

func (r *LedgerRepository) GetJournalByID(ctx context.Context, journalID uuid.UUID) (*entity.JournalEntry, error) {
	var j entity.JournalEntry
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		entry, err := loadJournalWithLines(ctx, tx, journalID)
		if err != nil {
			return err
		}
		j = *entry
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (r *LedgerRepository) CreateJournal(ctx context.Context, params port.CreateJournalParams) (*entity.JournalEntry, error) {
	var result entity.JournalEntry

	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		// 1. Idempotency check: return existing journal if key already processed.
		existing, err := findJournalByIdempotencyKey(ctx, tx, params.Entry.IdempotencyKey)
		if err != nil {
			return err
		}
		if existing != nil {
			result = *existing
			return nil
		}

		// 2. Reject transactions in a CLOSED fiscal period.
		if err := ensurePeriodOpen(ctx, tx, params.Entry.TransactionDate); err != nil {
			return err
		}

		// 3. Lock RESTRICTED fund row FOR UPDATE and validate balance before inserting expense.
		if params.CheckRestrictedFundID != nil {
			if err := lockAndCheckRestrictedFund(ctx, tx, *params.CheckRestrictedFundID, params.RestrictedExpenseAmount); err != nil {
				return err
			}
		}

		// 4. Insert header + lines (DB trigger validates SUM(debit) == SUM(credit) on COMMIT).
		inserted, err := insertJournalAndLines(ctx, tx, params.Entry)
		if err != nil {
			return err
		}

		// 5. Write enriched outbox event atomically when POSTED.
		if inserted.Status == entity.StatusPosted && params.OutboxEventType != "" {
			payload, err := buildEnrichedJournalPostedPayload(ctx, tx, *inserted)
			if err != nil {
				return fmt.Errorf("build enriched journal_posted payload: %w", err)
			}
			if _, err := messaging.InsertOutboxEvent(ctx, tx, messaging.OutboxEvent{
				TenantID:      inserted.TenantID,
				AggregateType: "journal_entry",
				AggregateID:   inserted.ID,
				EventType:     params.OutboxEventType,
				Payload:       payload,
			}); err != nil {
				return fmt.Errorf("insert outbox event: %w", err)
			}
		}

		result = *inserted
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &result, nil
}

func (r *LedgerRepository) ApproveJournal(ctx context.Context, journalID, approverID uuid.UUID, outboxEventType string) (*entity.JournalEntry, error) {
	var result entity.JournalEntry

	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		// Lock header row FOR UPDATE.
		var statusStr string
		var txDate time.Time
		err := tx.QueryRow(ctx, `
			SELECT status, transaction_date FROM journal_entries WHERE id = $1 FOR UPDATE
		`, journalID).Scan(&statusStr, &txDate)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrJournalNotFound
		}
		if err != nil {
			return err
		}
		if entity.JournalStatus(statusStr) != entity.StatusPendingApproval {
			return domain.ErrJournalNotPending
		}

		if err := ensurePeriodOpen(ctx, tx, txDate); err != nil {
			return err
		}

		// Re-check restricted fund balances on approval before posting.
		rows, err := tx.Query(ctx, `
			SELECT l.fund_id, SUM(l.debit)
			FROM journal_lines l
			JOIN accounts a ON a.id = l.account_id
			WHERE l.journal_entry_id = $1 AND a.account_type = 'EXPENSE' AND l.debit > 0
			GROUP BY l.fund_id
		`, journalID)
		if err != nil {
			return err
		}
		type fundExp struct {
			fundID uuid.UUID
			amount int64
		}
		var checks []fundExp
		for rows.Next() {
			var fe fundExp
			if err := rows.Scan(&fe.fundID, &fe.amount); err != nil {
				rows.Close()
				return err
			}
			checks = append(checks, fe)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, c := range checks {
			if err := lockAndCheckRestrictedFund(ctx, tx, c.fundID, c.amount); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `
			UPDATE journal_entries
			SET status = 'POSTED', approved_by = $1, posted_at = NOW()
			WHERE id = $2
		`, approverID, journalID); err != nil {
			return err
		}

		entry, err := loadJournalWithLines(ctx, tx, journalID)
		if err != nil {
			return err
		}

		if outboxEventType != "" {
			payload, err := buildEnrichedJournalPostedPayload(ctx, tx, *entry)
			if err != nil {
				return fmt.Errorf("build enriched payload on approve: %w", err)
			}
			if _, err := messaging.InsertOutboxEvent(ctx, tx, messaging.OutboxEvent{
				TenantID:      entry.TenantID,
				AggregateType: "journal_entry",
				AggregateID:   entry.ID,
				EventType:     outboxEventType,
				Payload:       payload,
			}); err != nil {
				return fmt.Errorf("insert outbox on approve: %w", err)
			}
		}

		result = *entry
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &result, nil
}

func (r *LedgerRepository) ReverseJournal(
	ctx context.Context,
	originalID uuid.UUID,
	reversalEntry entity.JournalEntry,
	outboxEventType string,
	outboxPayload []byte,
) (*entity.JournalEntry, error) {
	var result entity.JournalEntry

	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		existing, err := findJournalByIdempotencyKey(ctx, tx, reversalEntry.IdempotencyKey)
		if err != nil {
			return err
		}
		if existing != nil {
			result = *existing
			return nil
		}

		if err := ensurePeriodOpen(ctx, tx, reversalEntry.TransactionDate); err != nil {
			return err
		}

		var origStatus string
		err = tx.QueryRow(ctx, "SELECT status FROM journal_entries WHERE id = $1", originalID).Scan(&origStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrJournalNotFound
		}
		if err != nil {
			return err
		}
		if entity.JournalStatus(origStatus) != entity.StatusPosted {
			return domain.ErrJournalNotPosted
		}

		inserted, err := insertJournalAndLines(ctx, tx, reversalEntry)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "uq_journal_entries_reversed_entry" {
				return domain.ErrAlreadyReversed
			}
			return err
		}

		if outboxEventType != "" {
			payload, err := buildEnrichedJournalPostedPayload(ctx, tx, *inserted)
			if err != nil {
				return fmt.Errorf("build enriched payload on reverse: %w", err)
			}
			if _, err := messaging.InsertOutboxEvent(ctx, tx, messaging.OutboxEvent{
				TenantID:      inserted.TenantID,
				AggregateType: "journal_entry",
				AggregateID:   inserted.ID,
				EventType:     outboxEventType,
				Payload:       payload,
			}); err != nil {
				return fmt.Errorf("insert outbox on reverse: %w", err)
			}
		}

		result = *inserted
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (r *LedgerRepository) CloseFiscalPeriod(ctx context.Context, year, month int, closedBy uuid.UUID) (*entity.FiscalPeriod, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return nil, domain.ErrMissingTenantID
	}

	var fp entity.FiscalPeriod
	err := r.txMgr.WithTenantTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `
			INSERT INTO fiscal_periods (id, tenant_id, year, month, status, closed_by, closed_at)
			VALUES ($1, $2, $3, $4, 'CLOSED', $5, NOW())
			ON CONFLICT (tenant_id, year, month)
			DO UPDATE SET status = 'CLOSED', closed_by = EXCLUDED.closed_by, closed_at = NOW()
			RETURNING id, tenant_id, year, month, status, closed_by, closed_at, created_at
		`, uuid.Must(uuid.NewV7()), tenantID, year, month, closedBy).Scan(
			&fp.ID, &fp.TenantID, &fp.Year, &fp.Month, &status, &fp.ClosedBy, &fp.ClosedAt, &fp.CreatedAt,
		)
		if err != nil {
			return err
		}
		fp.Status = entity.PeriodStatus(status)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &fp, nil
}

func (r *LedgerRepository) GetFundSummary(ctx context.Context, asOf *time.Time) ([]entity.FundSummary, error) {
	var out []entity.FundSummary
	err := r.txMgr.WithTenantReadTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			SELECT
				f.id,
				f.code,
				f.name,
				f.restriction_type,
				COALESCE(SUM(CASE WHEN a.account_type = 'REVENUE' THEN l.credit - l.debit ELSE 0 END), 0) AS total_inflow,
				COALESCE(SUM(CASE WHEN a.account_type = 'EXPENSE' THEN l.debit - l.credit ELSE 0 END), 0) AS total_outflow
			FROM funds f
			LEFT JOIN journal_lines l ON l.fund_id = f.id
			LEFT JOIN journal_entries je ON je.id = l.journal_entry_id
				AND je.status = 'POSTED'
				AND ($1::date IS NULL OR je.transaction_date <= $1::date)
			LEFT JOIN accounts a ON a.id = l.account_id AND je.id IS NOT NULL
			WHERE f.is_active = TRUE
			GROUP BY f.id, f.code, f.name, f.restriction_type
			ORDER BY f.code ASC
		`
		rows, err := tx.Query(ctx, query, asOf)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s entity.FundSummary
			var rt string
			if err := rows.Scan(&s.FundID, &s.Code, &s.Name, &rt, &s.TotalInflow, &s.TotalOutflow); err != nil {
				return err
			}
			s.RestrictionType = entity.RestrictionType(rt)
			s.Balance = s.TotalInflow - s.TotalOutflow
			out = append(out, s)
		}
		return rows.Err()
	})
	return out, err
}

func findJournalByIdempotencyKey(ctx context.Context, tx pgx.Tx, key string) (*entity.JournalEntry, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, "SELECT id FROM journal_entries WHERE idempotency_key = $1", key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return loadJournalWithLines(ctx, tx, id)
}

func ensurePeriodOpen(ctx context.Context, tx pgx.Tx, txDate time.Time) error {
	var status string
	err := tx.QueryRow(ctx, `
		SELECT status FROM fiscal_periods WHERE year = $1 AND month = $2
	`, txDate.Year(), int(txDate.Month())).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // no explicit period row means OPEN
	}
	if err != nil {
		return err
	}
	if entity.PeriodStatus(status) == entity.PeriodClosed {
		return domain.ErrPeriodClosed
	}
	return nil
}

func lockAndCheckRestrictedFund(ctx context.Context, tx pgx.Tx, fundID uuid.UUID, expenseAmount int64) error {
	var fund entity.Fund
	var rt string
	err := tx.QueryRow(ctx, `
		SELECT id, code, restriction_type FROM funds WHERE id = $1 FOR UPDATE
	`, fundID).Scan(&fund.ID, &fund.Code, &rt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrFundNotFound
	}
	if err != nil {
		return err
	}
	fund.RestrictionType = entity.RestrictionType(rt)
	if fund.RestrictionType != entity.RestrictionRestricted {
		return nil
	}

	var balance int64
	err = tx.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN a.account_type = 'REVENUE' THEN l.credit - l.debit ELSE 0 END), 0) -
			COALESCE(SUM(CASE WHEN a.account_type = 'EXPENSE' THEN l.debit - l.credit ELSE 0 END), 0)
		FROM journal_lines l
		JOIN journal_entries je ON je.id = l.journal_entry_id AND je.status = 'POSTED'
		JOIN accounts a ON a.id = l.account_id
		WHERE l.fund_id = $1
	`, fundID).Scan(&balance)
	if err != nil {
		return err
	}

	return service.ValidateRestrictedFundBalance(fund, balance, expenseAmount)
}

func insertJournalAndLines(ctx context.Context, tx pgx.Tx, entry entity.JournalEntry) (*entity.JournalEntry, error) {
	const insertHeaderSQL = `
		INSERT INTO journal_entries (
			id, tenant_id, entry_number, idempotency_key, transaction_date, description,
			source_type, source_id, status, receipt_url, reversed_entry_id,
			created_by, approved_by, posted_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		RETURNING created_at
	`
	if err := tx.QueryRow(ctx, insertHeaderSQL,
		entry.ID, entry.TenantID, entry.EntryNumber, entry.IdempotencyKey, entry.TransactionDate,
		entry.Description, string(entry.SourceType), entry.SourceID, string(entry.Status),
		entry.ReceiptURL, entry.ReversedEntryID, entry.CreatedBy, entry.ApprovedBy, entry.PostedAt,
	).Scan(&entry.CreatedAt); err != nil {
		return nil, err
	}

	const insertLineSQL = `
		INSERT INTO journal_lines (id, tenant_id, journal_entry_id, account_id, fund_id, debit, credit, memo)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`
	for _, l := range entry.Lines {
		if _, err := tx.Exec(ctx, insertLineSQL,
			l.ID, entry.TenantID, entry.ID, l.AccountID, l.FundID, l.Debit, l.Credit, l.Memo,
		); err != nil {
			return nil, fmt.Errorf("insert journal line: %w", err)
		}
	}

	return &entry, nil
}

func loadJournalWithLines(ctx context.Context, tx pgx.Tx, journalID uuid.UUID) (*entity.JournalEntry, error) {
	var j entity.JournalEntry
	var st, status string
	err := tx.QueryRow(ctx, `
		SELECT id, tenant_id, entry_number, idempotency_key, transaction_date, description,
		       source_type, source_id, status, receipt_url, reversed_entry_id,
		       created_by, approved_by, posted_at, created_at
		FROM journal_entries WHERE id = $1
	`, journalID).Scan(
		&j.ID, &j.TenantID, &j.EntryNumber, &j.IdempotencyKey, &j.TransactionDate, &j.Description,
		&st, &j.SourceID, &status, &j.ReceiptURL, &j.ReversedEntryID,
		&j.CreatedBy, &j.ApprovedBy, &j.PostedAt, &j.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrJournalNotFound
	}
	if err != nil {
		return nil, err
	}
	j.SourceType = entity.SourceType(st)
	j.Status = entity.JournalStatus(status)

	rows, err := tx.Query(ctx, `
		SELECT id, tenant_id, journal_entry_id, account_id, fund_id, debit, credit, memo
		FROM journal_lines WHERE journal_entry_id = $1
		ORDER BY id ASC
	`, journalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var l entity.JournalLine
		if err := rows.Scan(&l.ID, &l.TenantID, &l.JournalEntryID, &l.AccountID, &l.FundID, &l.Debit, &l.Credit, &l.Memo); err != nil {
			return nil, err
		}
		j.Lines = append(j.Lines, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &j, nil
}

func buildEnrichedJournalPostedPayload(ctx context.Context, tx pgx.Tx, entry entity.JournalEntry) ([]byte, error) {
	type enrichedLine struct {
		ID              string `json:"id"`
		AccountID       string `json:"account_id"`
		AccountCode     string `json:"account_code"`
		AccountName     string `json:"account_name"`
		AccountType     string `json:"account_type"`
		FundID          string `json:"fund_id"`
		FundCode        string `json:"fund_code"`
		FundName        string `json:"fund_name"`
		RestrictionType string `json:"restriction_type"`
		Debit           int64  `json:"debit"`
		Credit          int64  `json:"credit"`
	}

	rows, err := tx.Query(ctx, `
		SELECT
			l.id, l.account_id, a.code, a.name, a.account_type,
			l.fund_id, f.code, f.name, f.restriction_type,
			l.debit, l.credit
		FROM journal_lines l
		JOIN accounts a ON a.id = l.account_id
		JOIN funds f ON f.id = l.fund_id
		WHERE l.journal_entry_id = $1
		ORDER BY l.id ASC
	`, entry.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var lines []enrichedLine
	for rows.Next() {
		var el enrichedLine
		var lid, aid, fid uuid.UUID
		if err := rows.Scan(
			&lid, &aid, &el.AccountCode, &el.AccountName, &el.AccountType,
			&fid, &el.FundCode, &el.FundName, &el.RestrictionType,
			&el.Debit, &el.Credit,
		); err != nil {
			return nil, err
		}
		el.ID = lid.String()
		el.AccountID = aid.String()
		el.FundID = fid.String()
		lines = append(lines, el)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return json.Marshal(map[string]any{
		"journal_entry_id": entry.ID.String(),
		"tenant_id":        entry.TenantID.String(),
		"entry_number":     entry.EntryNumber,
		"transaction_date": entry.TransactionDate.Format("2006-01-02"),
		"description":      entry.Description,
		"source_type":      entry.SourceType,
		"status":           entry.Status,
		"created_by":       entry.CreatedBy.String(),
		"lines":            lines,
	})
}
