package usecase_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/port"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
)

type fakeTenantClient struct {
	threshold int64
	roles     map[uuid.UUID]string
}

func (f *fakeTenantClient) GetApprovalThreshold(_ context.Context, _ uuid.UUID) (int64, error) {
	return f.threshold, nil
}

func (f *fakeTenantClient) VerifyMembership(_ context.Context, _, userID uuid.UUID) (port.FinanceMembership, error) {
	role, ok := f.roles[userID]
	return port.FinanceMembership{IsMember: ok, IsActive: ok, FinanceRole: role}, nil
}

type fakeLedgerRepo struct {
	funds    map[uuid.UUID]entity.Fund
	accounts map[uuid.UUID]entity.Account
	journals map[uuid.UUID]entity.JournalEntry
	lastCall port.CreateJournalParams
	seeded   bool
}

func (r *fakeLedgerRepo) SeedDefaultISAK35(_ context.Context, _ []entity.DefaultFundSeed, _ []entity.DefaultAccountSeed) error {
	r.seeded = true
	return nil
}
func (r *fakeLedgerRepo) ListFunds(_ context.Context) ([]entity.Fund, error)          { return nil, nil }
func (r *fakeLedgerRepo) ListAccounts(_ context.Context) ([]entity.Account, error)    { return nil, nil }
func (r *fakeLedgerRepo) DeactivateAccount(_ context.Context, _ uuid.UUID) error      { return nil }
func (r *fakeLedgerRepo) ListJournals(_ context.Context, _, _ int) ([]entity.JournalEntry, error) {
	return nil, nil
}
func (r *fakeLedgerRepo) GetFundSummary(_ context.Context, _ *time.Time) ([]entity.FundSummary, error) {
	return nil, nil
}
func (r *fakeLedgerRepo) GetFund(_ context.Context, id uuid.UUID) (*entity.Fund, error) {
	f, ok := r.funds[id]
	if !ok {
		return nil, domain.ErrFundNotFound
	}
	return &f, nil
}
func (r *fakeLedgerRepo) GetAccount(_ context.Context, id uuid.UUID) (*entity.Account, error) {
	a, ok := r.accounts[id]
	if !ok {
		return nil, domain.ErrAccountNotFound
	}
	return &a, nil
}
func (r *fakeLedgerRepo) GetJournalByID(_ context.Context, id uuid.UUID) (*entity.JournalEntry, error) {
	j, ok := r.journals[id]
	if !ok {
		return nil, domain.ErrJournalNotFound
	}
	return &j, nil
}
func (r *fakeLedgerRepo) CreateJournal(_ context.Context, params port.CreateJournalParams) (*entity.JournalEntry, error) {
	r.lastCall = params
	r.journals[params.Entry.ID] = params.Entry
	cp := params.Entry
	return &cp, nil
}
func (r *fakeLedgerRepo) ApproveJournal(_ context.Context, journalID, approverID uuid.UUID, _ string) (*entity.JournalEntry, error) {
	j, ok := r.journals[journalID]
	if !ok {
		return nil, domain.ErrJournalNotFound
	}
	j.Status = entity.StatusPosted
	j.ApprovedBy = &approverID
	r.journals[journalID] = j
	return &j, nil
}
func (r *fakeLedgerRepo) ReverseJournal(_ context.Context, _ uuid.UUID, rev entity.JournalEntry, _ string, _ []byte) (*entity.JournalEntry, error) {
	r.journals[rev.ID] = rev
	return &rev, nil
}
func (r *fakeLedgerRepo) CloseFiscalPeriod(_ context.Context, year, month int, closedBy uuid.UUID) (*entity.FiscalPeriod, error) {
	return &entity.FiscalPeriod{Year: year, Month: month, Status: entity.PeriodClosed, ClosedBy: &closedBy}, nil
}

func TestLedgerUseCaseAllWorkflowsAndRBAC(t *testing.T) {
	tenantID := uuid.Must(uuid.NewV7())
	ownerID := uuid.Must(uuid.NewV7())
	treasurerID := uuid.Must(uuid.NewV7())
	auditorID := uuid.Must(uuid.NewV7())

	fundZKT := entity.Fund{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Code: "ZKT", RestrictionType: entity.RestrictionRestricted}
	fundOPR := entity.Fund{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Code: "OPR", RestrictionType: entity.RestrictionUnrestricted}
	cashAcc := entity.Account{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, AccountType: entity.AccountAsset, IsActive: true}
	bankAcc := entity.Account{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, AccountType: entity.AccountAsset, IsActive: true}
	revAcc := entity.Account{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, AccountType: entity.AccountRevenue, IsActive: true}
	expAcc := entity.Account{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, AccountType: entity.AccountExpense, IsActive: true}
	inactiveAcc := entity.Account{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, AccountType: entity.AccountAsset, IsActive: false}

	repo := &fakeLedgerRepo{
		funds: map[uuid.UUID]entity.Fund{fundZKT.ID: fundZKT, fundOPR.ID: fundOPR},
		accounts: map[uuid.UUID]entity.Account{
			cashAcc.ID:     cashAcc,
			bankAcc.ID:     bankAcc,
			revAcc.ID:      revAcc,
			expAcc.ID:      expAcc,
			inactiveAcc.ID: inactiveAcc,
		},
		journals: make(map[uuid.UUID]entity.JournalEntry),
	}
	tc := &fakeTenantClient{
		threshold: 1_000_000,
		roles: map[uuid.UUID]string{
			ownerID:     "OWNER",
			treasurerID: "TREASURER",
			auditorID:   "AUDITOR",
		},
	}

	uc := usecase.NewLedgerUseCase(repo, tc)

	treasurerCtx := tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), treasurerID)
	ownerCtx := tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), ownerID)
	auditorCtx := tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), auditorID)

	// 1. Seed & Read helpers
	if err := uc.SeedDefaultISAK35(context.Background(), uuid.Nil); !errors.Is(err, domain.ErrMissingTenantID) {
		t.Fatalf("expected ErrMissingTenantID, got %v", err)
	}
	if err := uc.SeedDefaultISAK35(context.Background(), tenantID); err != nil || !repo.seeded {
		t.Fatalf("SeedDefaultISAK35 failed: %v", err)
	}
	if _, err := uc.ListFunds(context.Background()); !errors.Is(err, domain.ErrMissingTenantID) {
		t.Fatalf("ListFunds without tenant = %v", err)
	}
	if _, err := uc.ListAccounts(context.Background()); !errors.Is(err, domain.ErrMissingTenantID) {
		t.Fatalf("ListAccounts without tenant = %v", err)
	}
	if _, err := uc.ListJournals(context.Background(), 10, 0); !errors.Is(err, domain.ErrMissingTenantID) {
		t.Fatalf("ListJournals without tenant = %v", err)
	}
	if _, err := uc.GetFundSummary(context.Background(), nil); !errors.Is(err, domain.ErrMissingTenantID) {
		t.Fatalf("GetFundSummary without tenant = %v", err)
	}
	superAdminCtx := tenantctx.WithRole(tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), uuid.Must(uuid.NewV7())), tenantctx.RoleSuperAdmin)
	if err := uc.DeactivateAccount(superAdminCtx, cashAcc.ID); err != nil {
		t.Fatalf("SUPER_ADMIN DeactivateAccount = %v", err)
	}
	if _, err := uc.ListFunds(ownerCtx); err != nil {
		t.Fatalf("ListFunds: %v", err)
	}
	if _, err := uc.ListAccounts(ownerCtx); err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if _, err := uc.ListJournals(ownerCtx, -1, -5); err != nil {
		t.Fatalf("ListJournals: %v", err)
	}
	if _, err := uc.GetFundSummary(ownerCtx, nil); err != nil {
		t.Fatalf("GetFundSummary: %v", err)
	}
	if err := uc.DeactivateAccount(treasurerCtx, cashAcc.ID); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole for treasurer DeactivateAccount, got %v", err)
	}
	if err := uc.DeactivateAccount(ownerCtx, cashAcc.ID); err != nil {
		t.Fatalf("DeactivateAccount owner: %v", err)
	}

	// 2. RecordIncome (missing idempotency, inactive account, happy path)
	if _, err := uc.RecordIncome(treasurerCtx, usecase.RecordIncomeInput{}); !errors.Is(err, domain.ErrMissingIdempotency) {
		t.Fatalf("expected ErrMissingIdempotency, got %v", err)
	}
	if _, err := uc.RecordIncome(treasurerCtx, usecase.RecordIncomeInput{
		IdempotencyKey:   "inc-inactive",
		FundID:           fundOPR.ID,
		CashAccountID:    inactiveAcc.ID,
		RevenueAccountID: revAcc.ID,
		Amount:           100_000,
	}); !errors.Is(err, domain.ErrInactiveAccount) {
		t.Fatalf("expected ErrInactiveAccount, got %v", err)
	}
	inc, err := uc.RecordIncome(treasurerCtx, usecase.RecordIncomeInput{
		IdempotencyKey:   "inc-ok",
		TransactionDate:  time.Now(),
		FundID:           fundOPR.ID,
		CashAccountID:    cashAcc.ID,
		RevenueAccountID: revAcc.ID,
		Amount:           500_000,
		Description:      "Infaq Jumat",
	})
	if err != nil || inc.Status != entity.StatusPosted || repo.lastCall.OutboxEventType != usecase.EventJournalPosted {
		t.Fatalf("RecordIncome = (%+v, %v)", inc, err)
	}

	// 3. RecordTransfer (inactive account & happy path)
	if _, err := uc.RecordTransfer(treasurerCtx, usecase.RecordTransferInput{
		IdempotencyKey: "trf-inactive",
		FundID:         fundOPR.ID,
		FromAccountID:  cashAcc.ID,
		ToAccountID:    inactiveAcc.ID,
		Amount:         100_000,
	}); !errors.Is(err, domain.ErrInactiveAccount) {
		t.Fatalf("expected ErrInactiveAccount on transfer, got %v", err)
	}
	trf, err := uc.RecordTransfer(treasurerCtx, usecase.RecordTransferInput{
		IdempotencyKey:  "trf-ok",
		TransactionDate: time.Now(),
		FundID:          fundOPR.ID,
		FromAccountID:   cashAcc.ID,
		ToAccountID:     bankAcc.ID,
		Amount:          200_000,
		Description:     "Setor tunai ke bank",
	})
	if err != nil || trf.Status != entity.StatusPosted {
		t.Fatalf("RecordTransfer = (%+v, %v)", trf, err)
	}

	// 4. RecordExpense: auditor blocked, below threshold POSTED, above threshold PENDING_APPROVAL
	if _, err := uc.RecordExpense(auditorCtx, usecase.RecordExpenseInput{
		IdempotencyKey:   "k-auditor",
		TransactionDate:  time.Now(),
		FundID:           fundZKT.ID,
		ExpenseAccountID: expAcc.ID,
		CashAccountID:    cashAcc.ID,
		Amount:           100_000,
	}); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole for auditor, got %v", err)
	}
	smallExp, err := uc.RecordExpense(treasurerCtx, usecase.RecordExpenseInput{
		IdempotencyKey:   "k-small-exp",
		TransactionDate:  time.Now(),
		FundID:           fundOPR.ID,
		ExpenseAccountID: expAcc.ID,
		CashAccountID:    cashAcc.ID,
		Amount:           500_000,
		Description:      "Token listrik",
	})
	if err != nil || smallExp.Status != entity.StatusPosted || repo.lastCall.OutboxEventType != usecase.EventJournalPosted {
		t.Fatalf("RecordExpense below threshold = (%+v, %v)", smallExp, err)
	}

	pending, err := uc.RecordExpense(treasurerCtx, usecase.RecordExpenseInput{
		IdempotencyKey:   "k-big-exp",
		TransactionDate:  time.Now(),
		FundID:           fundZKT.ID,
		ExpenseAccountID: expAcc.ID,
		CashAccountID:    cashAcc.ID,
		Amount:           2_000_000,
		Description:      "Penyaluran Zakat Besar",
	})
	if err != nil || pending.Status != entity.StatusPendingApproval || repo.lastCall.OutboxEventType != "" {
		t.Fatalf("RecordExpense above threshold = (%+v, %v)", pending, err)
	}

	// 5. ReverseJournal rejects non-POSTED, succeeds on POSTED
	if _, err := uc.ReverseJournal(treasurerCtx, usecase.ReverseJournalInput{
		IdempotencyKey:  "rev-pending",
		OriginalEntryID: pending.ID,
	}); !errors.Is(err, domain.ErrJournalNotPosted) {
		t.Fatalf("expected ErrJournalNotPosted reversing PENDING_APPROVAL, got %v", err)
	}
	rev, err := uc.ReverseJournal(treasurerCtx, usecase.ReverseJournalInput{
		IdempotencyKey:  "rev-inc",
		OriginalEntryID: inc.ID,
		Reason:          "Salah nominal",
	})
	if err != nil || rev.SourceType != entity.SourceReversal || rev.Status != entity.StatusPosted {
		t.Fatalf("ReverseJournal = (%+v, %v)", rev, err)
	}

	// 6. ApproveJournal & CloseFiscalPeriod (OWNER only)
	if _, err := uc.ApproveJournal(treasurerCtx, pending.ID); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole when treasurer approves, got %v", err)
	}
	if approved, err := uc.ApproveJournal(ownerCtx, pending.ID); err != nil || approved.Status != entity.StatusPosted {
		t.Fatalf("ApproveJournal = (%+v, %v)", approved, err)
	}
	if _, err := uc.CloseFiscalPeriod(treasurerCtx, 2026, 12); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole for treasurer CloseFiscalPeriod, got %v", err)
	}
	if _, err := uc.CloseFiscalPeriod(ownerCtx, 2026, 13); !errors.Is(err, domain.ErrInvalidPeriod) {
		t.Fatalf("expected ErrInvalidPeriod for month 13, got %v", err)
	}
	if fp, err := uc.CloseFiscalPeriod(ownerCtx, 2026, 12); err != nil || fp.Status != entity.PeriodClosed {
		t.Fatalf("CloseFiscalPeriod = (%+v, %v)", fp, err)
	}
}
