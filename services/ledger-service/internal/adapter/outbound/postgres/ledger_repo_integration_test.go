//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/port"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
	"github.com/masjidfin/backend/services/ledger-service/internal/adapter/outbound/postgres"
)

type stubTenantClient struct {
	threshold int64
}

func (s stubTenantClient) GetApprovalThreshold(_ context.Context, _ uuid.UUID) (int64, error) {
	return s.threshold, nil
}

func (s stubTenantClient) GetTenantPlan(_ context.Context, _ uuid.UUID) (port.TenantPlan, error) {
	return port.TenantPlan{PlanCode: "PRO", SubscriptionStatus: "ACTIVE"}, nil
}

func (s stubTenantClient) VerifyMembership(_ context.Context, _, _ uuid.UUID) (port.FinanceMembership, error) {
	return port.FinanceMembership{IsMember: true, IsActive: true, FinanceRole: "OWNER"}, nil
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func TestLedgerFullWorkflowRLSImmutabilityAndBalanceConstraint(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	appDSN := envOrDefault(
		"LEDGER_DB_URL",
		"postgresql://app_user:app_password@127.0.0.1:6432/ledger_db?sslmode=disable",
	)
	adminDSN := envOrDefault(
		"LEDGER_MIGRATE_URL",
		"postgresql://saas_admin:REPLACE_PASSWORD@127.0.0.1:6432/ledger_db?sslmode=disable",
	)

	appPool, err := database.NewPool(ctx, database.Config{DSN: appDSN, MaxConns: 4, MinConns: 1})
	if err != nil {
		t.Fatalf("connect app_user pool: %v", err)
	}
	defer appPool.Close()

	adminPool, err := database.NewPool(ctx, database.Config{DSN: adminDSN, MaxConns: 2, MinConns: 1})
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()

	tenantA := uuid.Must(uuid.NewV7())
	tenantB := uuid.Must(uuid.NewV7())
	userA := uuid.Must(uuid.NewV7())
	userB := uuid.Must(uuid.NewV7())

	t.Cleanup(func() {
		bg := context.Background()
		ids := []uuid.UUID{tenantA, tenantB}
		// Disable immutability triggers briefly only for test cleanup via admin.
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_lines DISABLE TRIGGER trg_prevent_posted_journal_line_mutation")
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_lines DISABLE TRIGGER trg_enforce_balanced_journal")
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_entries DISABLE TRIGGER trg_prevent_posted_journal_mutation")
		_, _ = adminPool.Exec(bg, "DELETE FROM outbox_events WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM fiscal_periods WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM journal_lines WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM journal_entries WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM accounts WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM funds WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_entries ENABLE TRIGGER trg_prevent_posted_journal_mutation")
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_lines ENABLE TRIGGER trg_enforce_balanced_journal")
		_, _ = adminPool.Exec(bg, "ALTER TABLE journal_lines ENABLE TRIGGER trg_prevent_posted_journal_line_mutation")
	})

	txMgr := database.NewTxManagerFromPool(appPool)
	repo := postgres.NewLedgerRepository(txMgr)
	uc := usecase.NewLedgerUseCase(repo, stubTenantClient{threshold: 1_000_000})

	ctxA := tenantctx.WithUserID(tenantctx.WithTenantID(ctx, tenantA), userA)
	ctxB := tenantctx.WithUserID(tenantctx.WithTenantID(ctx, tenantB), userB)

	// 1. Idempotent SeedDefaultISAK35.
	if err := uc.SeedDefaultISAK35(ctx, tenantA); err != nil {
		t.Fatalf("SeedDefaultISAK35 #1: %v", err)
	}
	if err := uc.SeedDefaultISAK35(ctx, tenantA); err != nil {
		t.Fatalf("SeedDefaultISAK35 #2 (idempotent): %v", err)
	}
	if err := uc.SeedDefaultISAK35(ctx, tenantB); err != nil {
		t.Fatalf("SeedDefaultISAK35 tenantB: %v", err)
	}

	fundsA, err := uc.ListFunds(ctxA)
	if err != nil || len(fundsA) != 5 {
		t.Fatalf("Tenant A funds = %d (err=%v), want 5", len(fundsA), err)
	}
	accountsA, err := uc.ListAccounts(ctxA)
	if err != nil || len(accountsA) != 10 {
		t.Fatalf("Tenant A accounts = %d (err=%v), want 10", len(accountsA), err)
	}

	fundByCode := make(map[string]entity.Fund)
	for _, f := range fundsA {
		fundByCode[f.Code] = f
	}
	accByCode := make(map[string]entity.Account)
	for _, a := range accountsA {
		accByCode[a.Code] = a
	}

	txDate := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)

	// 2. RecordIncome into RESTRICTED ZKT fund (Rp 3.000.000) + idempotency check.
	inc1, err := uc.RecordIncome(ctxA, usecase.RecordIncomeInput{
		IdempotencyKey:   "inc-zkt-1",
		TransactionDate:  txDate,
		FundID:           fundByCode["ZKT"].ID,
		CashAccountID:    accByCode["1103"].ID,
		RevenueAccountID: accByCode["4201"].ID,
		Amount:           3_000_000,
		Description:      "Penerimaan Zakat Mal",
	})
	if err != nil {
		t.Fatalf("RecordIncome: %v", err)
	}
	incDup, err := uc.RecordIncome(ctxA, usecase.RecordIncomeInput{
		IdempotencyKey:   "inc-zkt-1",
		TransactionDate:  txDate,
		FundID:           fundByCode["ZKT"].ID,
		CashAccountID:    accByCode["1103"].ID,
		RevenueAccountID: accByCode["4201"].ID,
		Amount:           3_000_000,
		Description:      "Penerimaan Zakat Mal (retry)",
	})
	if err != nil || incDup.ID != inc1.ID {
		t.Fatalf("idempotent RecordIncome returned (%v, %v), want %v", incDup, err, inc1.ID)
	}

	// 3. RESTRICTED fund overdraft MUST be rejected.
	if _, err := uc.RecordExpense(ctxA, usecase.RecordExpenseInput{
		IdempotencyKey:   "exp-zkt-overdraft",
		TransactionDate:  txDate,
		FundID:           fundByCode["ZKT"].ID,
		ExpenseAccountID: accByCode["5201"].ID,
		CashAccountID:    accByCode["1103"].ID,
		Amount:           3_500_000,
		Description:      "Melebihi saldo zakat",
	}); !errors.Is(err, domain.ErrInsufficientFund) {
		t.Fatalf("expected ErrInsufficientFund, got %v", err)
	}

	// 4. Expense > approval_threshold (Rp 1.500.000 > Rp 1.000.000) -> PENDING_APPROVAL -> ApproveJournal -> POSTED.
	pendingExp, err := uc.RecordExpense(ctxA, usecase.RecordExpenseInput{
		IdempotencyKey:   "exp-zkt-big",
		TransactionDate:  txDate,
		FundID:           fundByCode["ZKT"].ID,
		ExpenseAccountID: accByCode["5201"].ID,
		CashAccountID:    accByCode["1103"].ID,
		Amount:           1_500_000,
		Description:      "Penyaluran Zakat Mustahik",
	})
	if err != nil || pendingExp.Status != entity.StatusPendingApproval {
		t.Fatalf("RecordExpense above threshold = (%+v, %v), want PENDING_APPROVAL", pendingExp, err)
	}

	approvedExp, err := uc.ApproveJournal(ctxA, pendingExp.ID)
	if err != nil || approvedExp.Status != entity.StatusPosted {
		t.Fatalf("ApproveJournal = (%+v, %v), want POSTED", approvedExp, err)
	}

	// 5. Verify FundSummary balance for ZKT == 3.000.000 - 1.500.000 = 1.500.000.
	summaries, err := uc.GetFundSummary(ctxA, nil)
	if err != nil {
		t.Fatalf("GetFundSummary: %v", err)
	}
	var zktBalance int64
	for _, s := range summaries {
		if s.Code == "ZKT" {
			zktBalance = s.Balance
		}
	}
	if zktBalance != 1_500_000 {
		t.Fatalf("ZKT balance = %d, want 1500000", zktBalance)
	}

	// 6. ReverseJournal succeeds once, second reversal fails with ErrAlreadyReversed.
	if _, err := uc.ReverseJournal(ctxA, usecase.ReverseJournalInput{
		IdempotencyKey:  "rev-exp-1",
		OriginalEntryID: approvedExp.ID,
		Reason:          "Salah nominal",
	}); err != nil {
		t.Fatalf("ReverseJournal #1: %v", err)
	}
	if _, err := uc.ReverseJournal(ctxA, usecase.ReverseJournalInput{
		IdempotencyKey:  "rev-exp-2",
		OriginalEntryID: approvedExp.ID,
		Reason:          "Double reversal attempt",
	}); !errors.Is(err, domain.ErrAlreadyReversed) {
		t.Fatalf("expected ErrAlreadyReversed on second reversal, got %v", err)
	}

	// 7. CloseFiscalPeriod blocks new transactions in December 2026.
	if _, err := uc.CloseFiscalPeriod(ctxA, 2026, 12); err != nil {
		t.Fatalf("CloseFiscalPeriod: %v", err)
	}
	if _, err := uc.RecordIncome(ctxA, usecase.RecordIncomeInput{
		IdempotencyKey:   "inc-closed-period",
		TransactionDate:  txDate,
		FundID:           fundByCode["OPR"].ID,
		CashAccountID:    accByCode["1101"].ID,
		RevenueAccountID: accByCode["4101"].ID,
		Amount:           100_000,
		Description:      "Should fail on closed period",
	}); !errors.Is(err, domain.ErrPeriodClosed) {
		t.Fatalf("expected ErrPeriodClosed, got %v", err)
	}

	// 8. Cross-Tenant RLS Isolation: Tenant B MUST see 0 journals from Tenant A.
	journalsB, err := uc.ListJournals(ctxB, 50, 0)
	if err != nil || len(journalsB) != 0 {
		t.Fatalf("Tenant B saw %d journals (err=%v), want 0", len(journalsB), err)
	}

	// 9. Immutability Triggers on POSTED journal_entries AND journal_lines.
	err = txMgr.WithTenantTx(ctxA, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE journal_entries SET description = 'Hacked' WHERE id = $1", inc1.ID)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "Immutable ledger violation") {
		t.Fatalf("expected immutability trigger error on UPDATE journal_entries, got: %v", err)
	}

	err = txMgr.WithTenantTx(ctxA, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE journal_lines SET debit = 999999 WHERE journal_entry_id = $1 AND debit > 0", inc1.ID)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "Immutable ledger violation") {
		t.Fatalf("expected immutability trigger error on UPDATE journal_lines, got: %v", err)
	}

	err = txMgr.WithTenantTx(ctxA, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM journal_lines WHERE journal_entry_id = $1", inc1.ID)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "Immutable ledger violation") {
		t.Fatalf("expected immutability trigger error on DELETE journal_lines, got: %v", err)
	}

	// 10. Double-Entry DB Constraint Trigger rejects unbalanced journal on COMMIT.
	err = txMgr.WithTenantTx(ctxA, func(ctx context.Context, tx pgx.Tx) error {
		badID := uuid.Must(uuid.NewV7())
		_, err := tx.Exec(ctx, `
			INSERT INTO journal_entries (id, tenant_id, entry_number, idempotency_key, transaction_date, description, source_type, status, created_by)
			VALUES ($1, $2, 'BAD-001', 'bad-key-1', '2027-01-01', 'Unbalanced test', 'MANUAL', 'DRAFT', $3)
		`, badID, tenantA, userA)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO journal_lines (id, tenant_id, journal_entry_id, account_id, fund_id, debit, credit)
			VALUES
				($1, $2, $3, $4, $5, 100000, 0),
				($6, $2, $3, $7, $5, 0, 50000)
		`, uuid.Must(uuid.NewV7()), tenantA, badID, accByCode["1101"].ID, fundByCode["OPR"].ID, uuid.Must(uuid.NewV7()), accByCode["4101"].ID)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "Double-entry violation") {
		t.Fatalf("expected Double-entry violation on COMMIT of unbalanced journal, got: %v", err)
	}
}
