package usecase_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/ledger-service/internal/application/port"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
)

type demoSeedFakeRepo struct {
	fakeLedgerRepo
	fundList    []entity.Fund
	accountList []entity.Account
	byIdemp     map[string]uuid.UUID
}

func newDemoSeedFakeRepo() *demoSeedFakeRepo {
	return &demoSeedFakeRepo{
		fakeLedgerRepo: fakeLedgerRepo{
			funds:    make(map[uuid.UUID]entity.Fund),
			accounts: make(map[uuid.UUID]entity.Account),
			journals: make(map[uuid.UUID]entity.JournalEntry),
		},
		byIdemp: make(map[string]uuid.UUID),
	}
}

func (r *demoSeedFakeRepo) SeedDefaultISAK35(_ context.Context, funds []entity.DefaultFundSeed, accounts []entity.DefaultAccountSeed) error {
	if len(r.fundList) > 0 {
		return nil
	}
	for _, f := range funds {
		id := uuid.Must(uuid.NewV7())
		fund := entity.Fund{ID: id, Code: f.Code, Name: f.Name, RestrictionType: f.RestrictionType, IsActive: true}
		r.funds[id] = fund
		r.fundList = append(r.fundList, fund)
	}
	for _, a := range accounts {
		id := uuid.Must(uuid.NewV7())
		acc := entity.Account{ID: id, Code: a.Code, Name: a.Name, AccountType: a.AccountType, NormalBalance: a.NormalBalance, IsActive: true}
		r.accounts[id] = acc
		r.accountList = append(r.accountList, acc)
	}
	return nil
}

func (r *demoSeedFakeRepo) ListFunds(_ context.Context) ([]entity.Fund, error) {
	return r.fundList, nil
}

func (r *demoSeedFakeRepo) ListAccounts(_ context.Context) ([]entity.Account, error) {
	return r.accountList, nil
}

func (r *demoSeedFakeRepo) CreateJournal(_ context.Context, params port.CreateJournalParams) (*entity.JournalEntry, error) {
	if _, exists := r.byIdemp[params.Entry.IdempotencyKey]; exists {
		return nil, domain.ErrDuplicateIdempotency
	}
	r.byIdemp[params.Entry.IdempotencyKey] = params.Entry.ID
	r.journals[params.Entry.ID] = params.Entry
	cp := params.Entry
	return &cp, nil
}

func TestSeedDemoTransactionsIdempotent(t *testing.T) {
	repo := newDemoSeedFakeRepo()
	uc := usecase.NewLedgerUseCase(repo, nil)

	// First run seeds ISAK 35 + 3 POSTED journals + 1 PENDING_APPROVAL journal
	if err := uc.SeedDemoTransactions(context.Background(), usecase.DemoActiveTenantID); err != nil {
		t.Fatalf("first SeedDemoTransactions: %v", err)
	}

	var postedCount, pendingCount int
	for _, je := range repo.journals {
		switch je.Status {
		case entity.StatusPosted:
			postedCount++
		case entity.StatusPendingApproval:
			pendingCount++
		}
	}
	if postedCount != 3 || pendingCount != 1 {
		t.Fatalf("expected 3 POSTED and 1 PENDING_APPROVAL journals, got posted=%d pending=%d", postedCount, pendingCount)
	}

	// Second run must be idempotent (no duplicates, no error)
	if err := uc.SeedDemoTransactions(context.Background(), usecase.DemoActiveTenantID); err != nil {
		t.Fatalf("second SeedDemoTransactions (idempotent): %v", err)
	}
	if len(repo.journals) != 4 {
		t.Fatalf("expected exactly 4 journals after idempotent re-run, got %d", len(repo.journals))
	}
}
