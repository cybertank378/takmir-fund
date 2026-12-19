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
	threshold          int64
	planCode           string
	subscriptionStatus string
	roles              map[uuid.UUID]string
}

func (f *fakeTenantClient) GetApprovalThreshold(_ context.Context, _ uuid.UUID) (int64, error) {
	return f.threshold, nil
}

func (f *fakeTenantClient) GetTenantPlan(_ context.Context, _ uuid.UUID) (port.TenantPlan, error) {
	plan := f.planCode
	if plan == "" {
		plan = "PRO"
	}
	status := f.subscriptionStatus
	if status == "" {
		status = "ACTIVE"
	}
	return port.TenantPlan{PlanCode: plan, SubscriptionStatus: status}, nil
}

func (f *fakeTenantClient) VerifyMembership(_ context.Context, _, userID uuid.UUID) (port.FinanceMembership, error) {
	role, ok := f.roles[userID]
	return port.FinanceMembership{IsMember: ok, IsActive: ok, FinanceRole: role}, nil
}

type fakeLedgerRepo struct {
	funds           map[uuid.UUID]entity.Fund
	accounts        map[uuid.UUID]entity.Account
	journals        map[uuid.UUID]entity.JournalEntry
	closedPeriods   []entity.FiscalPeriod
	reconciliations map[uuid.UUID]entity.BankReconciliationItem
	lastCall        port.CreateJournalParams
	lastOutboxEvent string
	seeded          bool
}

func (r *fakeLedgerRepo) SeedDefaultISAK35(_ context.Context, _ []entity.DefaultFundSeed, _ []entity.DefaultAccountSeed) error {
	r.seeded = true
	return nil
}
func (r *fakeLedgerRepo) ListFunds(_ context.Context) ([]entity.Fund, error) {
	out := make([]entity.Fund, 0, len(r.funds))
	for _, f := range r.funds {
		out = append(out, f)
	}
	return out, nil
}
func (r *fakeLedgerRepo) CreateFund(_ context.Context, f entity.Fund) (*entity.Fund, error) {
	for _, existing := range r.funds {
		if existing.Code == f.Code {
			return nil, domain.ErrFundCodeExists
		}
	}
	r.funds[f.ID] = f
	cp := f
	return &cp, nil
}
func (r *fakeLedgerRepo) UpdateFund(_ context.Context, f entity.Fund) (*entity.Fund, error) {
	if _, ok := r.funds[f.ID]; !ok {
		return nil, domain.ErrFundNotFound
	}
	r.funds[f.ID] = f
	cp := f
	return &cp, nil
}
func (r *fakeLedgerRepo) ListAccounts(_ context.Context) ([]entity.Account, error) {
	out := make([]entity.Account, 0, len(r.accounts))
	for _, a := range r.accounts {
		out = append(out, a)
	}
	return out, nil
}
func (r *fakeLedgerRepo) CreateAccount(_ context.Context, a entity.Account) (*entity.Account, error) {
	for _, existing := range r.accounts {
		if existing.Code == a.Code {
			return nil, domain.ErrAccountCodeExists
		}
	}
	r.accounts[a.ID] = a
	cp := a
	return &cp, nil
}
func (r *fakeLedgerRepo) UpdateAccount(_ context.Context, a entity.Account) (*entity.Account, error) {
	if _, ok := r.accounts[a.ID]; !ok {
		return nil, domain.ErrAccountNotFound
	}
	r.accounts[a.ID] = a
	cp := a
	return &cp, nil
}
func (r *fakeLedgerRepo) DeactivateAccount(_ context.Context, _ uuid.UUID) error { return nil }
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
func (r *fakeLedgerRepo) SubmitDraftJournal(_ context.Context, journalID uuid.UUID, targetStatus entity.JournalStatus, outboxEventType string) (*entity.JournalEntry, error) {
	j, ok := r.journals[journalID]
	if !ok {
		return nil, domain.ErrJournalNotFound
	}
	if j.Status != entity.StatusDraft {
		return nil, domain.ErrJournalNotDraft
	}
	j.Status = targetStatus
	if targetStatus == entity.StatusPosted {
		now := time.Now().UTC()
		j.PostedAt = &now
		r.lastOutboxEvent = outboxEventType
	}
	r.journals[journalID] = j
	return &j, nil
}
func (r *fakeLedgerRepo) ApproveJournal(_ context.Context, journalID, approverID uuid.UUID, outboxEventType string) (*entity.JournalEntry, error) {
	j, ok := r.journals[journalID]
	if !ok {
		return nil, domain.ErrJournalNotFound
	}
	j.Status = entity.StatusPosted
	j.ApprovedBy = &approverID
	r.lastOutboxEvent = outboxEventType
	r.journals[journalID] = j
	return &j, nil
}
func (r *fakeLedgerRepo) RejectJournal(_ context.Context, journalID, rejectorID uuid.UUID, reason, outboxEventType string) (*entity.JournalEntry, error) {
	j, ok := r.journals[journalID]
	if !ok {
		return nil, domain.ErrJournalNotFound
	}
	if j.Status != entity.StatusPendingApproval {
		return nil, domain.ErrJournalNotPending
	}
	now := time.Now().UTC()
	j.Status = entity.StatusRejected
	j.RejectedBy = &rejectorID
	j.RejectedAt = &now
	j.RejectionReason = &reason
	r.lastOutboxEvent = outboxEventType
	r.journals[journalID] = j
	return &j, nil
}
func (r *fakeLedgerRepo) ReverseJournal(_ context.Context, _ uuid.UUID, rev entity.JournalEntry, _ string, _ []byte) (*entity.JournalEntry, error) {
	r.journals[rev.ID] = rev
	return &rev, nil
}
func (r *fakeLedgerRepo) CloseFiscalPeriod(_ context.Context, year, month int, closedBy uuid.UUID) (*entity.FiscalPeriod, error) {
	now := time.Now().UTC()
	fp := entity.FiscalPeriod{
		ID:       uuid.Must(uuid.NewV7()),
		Year:     year,
		Month:    month,
		Status:   entity.PeriodClosed,
		ClosedBy: &closedBy,
		ClosedAt: &now,
	}
	r.closedPeriods = append(r.closedPeriods, fp)
	return &fp, nil
}
func (r *fakeLedgerRepo) ListClosedFiscalPeriods(_ context.Context) ([]entity.FiscalPeriod, error) {
	return r.closedPeriods, nil
}
func (r *fakeLedgerRepo) ListReconciliations(_ context.Context, status string) ([]entity.BankReconciliationItem, error) {
	var out []entity.BankReconciliationItem
	for _, it := range r.reconciliations {
		if status == "" || string(it.Status) == status {
			out = append(out, it)
		}
	}
	return out, nil
}
func (r *fakeLedgerRepo) ImportReconciliations(_ context.Context, _ string, items []entity.BankReconciliationItem) ([]entity.BankReconciliationItem, error) {
	if r.reconciliations == nil {
		r.reconciliations = make(map[uuid.UUID]entity.BankReconciliationItem)
	}
	for _, it := range items {
		r.reconciliations[it.ID] = it
	}
	return items, nil
}
func (r *fakeLedgerRepo) MatchReconciliation(_ context.Context, recID, journalID, matchedBy uuid.UUID) (*entity.BankReconciliationItem, error) {
	it, ok := r.reconciliations[recID]
	if !ok {
		return nil, domain.ErrReconciliationNotFound
	}
	now := time.Now().UTC()
	it.Status = entity.ReconciliationMatched
	it.MatchedJournalID = &journalID
	it.MatchedBy = &matchedBy
	it.MatchedAt = &now
	r.reconciliations[recID] = it
	return &it, nil
}
func (r *fakeLedgerRepo) AutoMatchReconciliations(_ context.Context, matchedBy uuid.UUID) (*entity.AutoMatchResult, error) {
	res := &entity.AutoMatchResult{MatchedItems: []entity.BankReconciliationItem{}}
	for id, it := range r.reconciliations {
		if it.Status != entity.ReconciliationUnmatched {
			continue
		}
		for _, j := range r.journals {
			if j.Status != entity.StatusPosted {
				continue
			}
			var totalDebit int64
			for _, l := range j.Lines {
				totalDebit += l.Debit
			}
			if totalDebit == it.Amount {
				now := time.Now().UTC()
				jid := j.ID
				it.Status = entity.ReconciliationMatched
				it.MatchedJournalID = &jid
				it.MatchedBy = &matchedBy
				it.MatchedAt = &now
				r.reconciliations[id] = it
				res.MatchedItems = append(res.MatchedItems, it)
				break
			}
		}
	}
	res.MatchedCount = len(res.MatchedItems)
	return res, nil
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

func TestPhase7AFundsAccountsDraftRejectPeriodsAndReconciliation(t *testing.T) {
	tenantID := uuid.Must(uuid.NewV7())
	ownerID := uuid.Must(uuid.NewV7())
	treasurerID := uuid.Must(uuid.NewV7())
	staffID := uuid.Must(uuid.NewV7())

	fundOPR := entity.Fund{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Code: "OPR", Name: "Dana Operasional", RestrictionType: entity.RestrictionUnrestricted, IsSystem: true, IsActive: true}
	cashAcc := entity.Account{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Code: "1101", Name: "Kas Tunai", AccountType: entity.AccountAsset, NormalBalance: entity.NormalDebit, IsSystem: true, IsActive: true}
	expAcc := entity.Account{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Code: "5101", Name: "Beban Operasional", AccountType: entity.AccountExpense, NormalBalance: entity.NormalDebit, IsSystem: true, IsActive: true}

	repo := &fakeLedgerRepo{
		funds:           map[uuid.UUID]entity.Fund{fundOPR.ID: fundOPR},
		accounts:        map[uuid.UUID]entity.Account{cashAcc.ID: cashAcc, expAcc.ID: expAcc},
		journals:        make(map[uuid.UUID]entity.JournalEntry),
		reconciliations: make(map[uuid.UUID]entity.BankReconciliationItem),
	}
	tc := &fakeTenantClient{
		threshold: 1_000_000,
		roles: map[uuid.UUID]string{
			ownerID:     "OWNER",
			treasurerID: "TREASURER",
			staffID:     "STAFF",
		},
	}
	uc := usecase.NewLedgerUseCase(repo, tc)

	ownerCtx := tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), ownerID)
	treasurerCtx := tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), treasurerID)
	staffCtx := tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), staffID)

	// 1. CRUD Funds + protect default system fund
	customFund, err := uc.CreateFund(treasurerCtx, usecase.CreateFundInput{
		Code:            "qbn",
		Name:            "Dana Qurban 1448H",
		Description:     "Khusus hewan qurban",
		RestrictionType: entity.RestrictionRestricted,
	})
	if err != nil || customFund.Code != "QBN" || customFund.IsSystem {
		t.Fatalf("CreateFund = (%+v, %v)", customFund, err)
	}
	if _, err := uc.CreateFund(treasurerCtx, usecase.CreateFundInput{
		Code:            "QBN",
		Name:            "Duplicate",
		RestrictionType: entity.RestrictionRestricted,
	}); !errors.Is(err, domain.ErrFundCodeExists) {
		t.Fatalf("expected ErrFundCodeExists, got %v", err)
	}
	inactive := false
	if _, err := uc.UpdateFund(ownerCtx, usecase.UpdateFundInput{FundID: fundOPR.ID, IsActive: &inactive}); !errors.Is(err, domain.ErrCannotDeactivateSystemFund) {
		t.Fatalf("expected ErrCannotDeactivateSystemFund for OPR, got %v", err)
	}
	updatedName := "Dana Qurban Updated"
	updatedFund, err := uc.UpdateFund(ownerCtx, usecase.UpdateFundInput{FundID: customFund.ID, Name: &updatedName, IsActive: &inactive})
	if err != nil || updatedFund.Name != updatedName || updatedFund.IsActive {
		t.Fatalf("UpdateFund custom = (%+v, %v)", updatedFund, err)
	}

	// 2. CRUD Accounts (create + soft deactivate without hard delete)
	customAcc, err := uc.CreateAccount(treasurerCtx, usecase.CreateAccountInput{
		Code:        "5102",
		Name:        "Beban Kebersihan",
		AccountType: entity.AccountExpense,
	})
	if err != nil || customAcc.NormalBalance != entity.NormalDebit || !customAcc.IsActive {
		t.Fatalf("CreateAccount = (%+v, %v)", customAcc, err)
	}
	accName := "Beban Kebersihan & Marbot"
	updatedAcc, err := uc.UpdateAccount(ownerCtx, usecase.UpdateAccountInput{AccountID: customAcc.ID, Name: &accName, IsActive: &inactive})
	if err != nil || updatedAcc.Name != accName || updatedAcc.IsActive {
		t.Fatalf("UpdateAccount = (%+v, %v)", updatedAcc, err)
	}

	// 3. Draft & SubmitDraftJournal (STAFF creates DRAFT -> TREASURER submits)
	draftSmall, err := uc.RecordExpense(staffCtx, usecase.RecordExpenseInput{
		IdempotencyKey:   "draft-small",
		TransactionDate:  time.Now(),
		FundID:           fundOPR.ID,
		ExpenseAccountID: expAcc.ID,
		CashAccountID:    cashAcc.ID,
		Amount:           300_000,
		Description:      "Beli alat kebersihan",
		SaveAsDraft:      true,
	})
	if err != nil || draftSmall.Status != entity.StatusDraft {
		t.Fatalf("STAFF RecordExpense SaveAsDraft = (%+v, %v)", draftSmall, err)
	}
	if _, err := uc.SubmitDraftJournal(staffCtx, draftSmall.ID); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole when STAFF submits draft, got %v", err)
	}
	submittedSmall, err := uc.SubmitDraftJournal(treasurerCtx, draftSmall.ID)
	if err != nil || submittedSmall.Status != entity.StatusPosted {
		t.Fatalf("SubmitDraftJournal <= threshold = (%+v, %v)", submittedSmall, err)
	}

	draftBig, err := uc.RecordExpense(staffCtx, usecase.RecordExpenseInput{
		IdempotencyKey:   "draft-big",
		TransactionDate:  time.Now(),
		FundID:           fundOPR.ID,
		ExpenseAccountID: expAcc.ID,
		CashAccountID:    cashAcc.ID,
		Amount:           2_500_000,
		Description:      "Renovasi tempat wudhu",
		SaveAsDraft:      true,
	})
	if err != nil || draftBig.Status != entity.StatusDraft {
		t.Fatalf("STAFF RecordExpense big draft = (%+v, %v)", draftBig, err)
	}
	submittedBig, err := uc.SubmitDraftJournal(treasurerCtx, draftBig.ID)
	if err != nil || submittedBig.Status != entity.StatusPendingApproval {
		t.Fatalf("SubmitDraftJournal > threshold = (%+v, %v)", submittedBig, err)
	}

	// 4. RejectJournal (OWNER only, reason >= 5 chars, outbox event)
	if _, err := uc.RejectJournal(treasurerCtx, usecase.RejectJournalInput{JournalID: submittedBig.ID, Reason: "Kwitansi belum ada"}); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole when TREASURER rejects, got %v", err)
	}
	if _, err := uc.RejectJournal(ownerCtx, usecase.RejectJournalInput{JournalID: submittedBig.ID, Reason: "no"}); !errors.Is(err, domain.ErrInvalidRejectionReason) {
		t.Fatalf("expected ErrInvalidRejectionReason for short reason, got %v", err)
	}
	rejected, err := uc.RejectJournal(ownerCtx, usecase.RejectJournalInput{JournalID: submittedBig.ID, Reason: "Kwitansi fisik belum dilampirkan"})
	if err != nil || rejected.Status != entity.StatusRejected || rejected.RejectedBy == nil || *rejected.RejectedBy != ownerID || repo.lastOutboxEvent != usecase.EventJournalRejected {
		t.Fatalf("RejectJournal = (%+v, %v), lastOutbox=%q", rejected, err, repo.lastOutboxEvent)
	}

	// 5. ListClosedPeriods
	if _, err := uc.CloseFiscalPeriod(ownerCtx, 2026, 11); err != nil {
		t.Fatalf("CloseFiscalPeriod: %v", err)
	}
	periods, err := uc.ListClosedFiscalPeriods(ownerCtx)
	if err != nil || len(periods) != 1 || periods[0].Year != 2026 || periods[0].Month != 11 || periods[0].ClosedBy == nil || periods[0].ClosedAt == nil {
		t.Fatalf("ListClosedFiscalPeriods = (%+v, %v)", periods, err)
	}

	// 6. Bank Reconciliation (import + auto-match)
	imported, err := uc.ImportReconciliations(treasurerCtx, usecase.ImportReconciliationsInput{
		IdempotencyKey: "csv-batch-1",
		Rows: []usecase.ReconciliationRowInput{
			{
				TransactionDate: time.Now(),
				Description:     "Mutasi bayar alat kebersihan",
				Amount:          300_000,
				Direction:       entity.ReconciliationOutflow,
				ReferenceNo:     "REF-001",
			},
		},
	})
	if err != nil || len(imported) != 1 {
		t.Fatalf("ImportReconciliations = (%+v, %v)", imported, err)
	}
	autoRes, err := uc.AutoMatchReconciliations(treasurerCtx)
	if err != nil || autoRes.MatchedCount != 1 {
		t.Fatalf("AutoMatchReconciliations = (%+v, %v)", autoRes, err)
	}
}

func TestBankReconciliationPlanGating(t *testing.T) {
	tenantID := uuid.Must(uuid.NewV7())
	ownerID := uuid.Must(uuid.NewV7())
	ctx := tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), ownerID)

	newUC := func(plan, status string) *usecase.LedgerUseCase {
		repo := &fakeLedgerRepo{
			funds:           map[uuid.UUID]entity.Fund{},
			accounts:        map[uuid.UUID]entity.Account{},
			journals:        map[uuid.UUID]entity.JournalEntry{},
			reconciliations: map[uuid.UUID]entity.BankReconciliationItem{},
		}
		tc := &fakeTenantClient{
			planCode:           plan,
			subscriptionStatus: status,
			roles:              map[uuid.UUID]string{ownerID: "OWNER"},
		}
		return usecase.NewLedgerUseCase(repo, tc)
	}

	// 1. FREE plan blocked with ErrPlanUpgradeRequired on all reconciliation endpoints
	freeUC := newUC("FREE", "ACTIVE")
	if _, err := freeUC.ListReconciliations(ctx, ""); !errors.Is(err, domain.ErrPlanUpgradeRequired) {
		t.Fatalf("FREE ListReconciliations = %v, want ErrPlanUpgradeRequired", err)
	}
	if _, err := freeUC.ImportReconciliations(ctx, usecase.ImportReconciliationsInput{
		IdempotencyKey: "k-free",
		Rows:           []usecase.ReconciliationRowInput{{Description: "Mutasi", Amount: 10000, Direction: entity.ReconciliationInflow}},
	}); !errors.Is(err, domain.ErrPlanUpgradeRequired) {
		t.Fatalf("FREE ImportReconciliations = %v, want ErrPlanUpgradeRequired", err)
	}
	if _, err := freeUC.MatchReconciliation(ctx, uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())); !errors.Is(err, domain.ErrPlanUpgradeRequired) {
		t.Fatalf("FREE MatchReconciliation = %v, want ErrPlanUpgradeRequired", err)
	}
	if _, err := freeUC.AutoMatchReconciliations(ctx); !errors.Is(err, domain.ErrPlanUpgradeRequired) {
		t.Fatalf("FREE AutoMatchReconciliations = %v, want ErrPlanUpgradeRequired", err)
	}

	// 2. PRO with PAST_DUE blocked
	pastDueUC := newUC("PRO", "PAST_DUE")
	if _, err := pastDueUC.ListReconciliations(ctx, ""); !errors.Is(err, domain.ErrPlanUpgradeRequired) {
		t.Fatalf("PRO PAST_DUE ListReconciliations = %v, want ErrPlanUpgradeRequired", err)
	}

	// 3. PRO ACTIVE and ENTERPRISE ACTIVE succeed
	for _, plan := range []string{"PRO", "ENTERPRISE"} {
		entitledUC := newUC(plan, "ACTIVE")
		if _, err := entitledUC.ListReconciliations(ctx, ""); err != nil {
			t.Fatalf("%s ACTIVE ListReconciliations = %v, want nil", plan, err)
		}
		if _, err := entitledUC.ImportReconciliations(ctx, usecase.ImportReconciliationsInput{
			IdempotencyKey: "k-" + plan,
			Rows:           []usecase.ReconciliationRowInput{{Description: "Mutasi", Amount: 10000, Direction: entity.ReconciliationInflow}},
		}); err != nil {
			t.Fatalf("%s ACTIVE ImportReconciliations = %v, want nil", plan, err)
		}
	}
}
