package http

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/telemetry"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/entity"
)

const headerIdempotencyKey = "Idempotency-Key"

// Handler exposes ledger-service REST endpoints following docs/API.md.
type Handler struct {
	uc  *usecase.LedgerUseCase
	log *slog.Logger
}

func NewHandler(uc *usecase.LedgerUseCase, log *slog.Logger) *Handler {
	if log == nil {
		log = slog.Default()
	}
	return &Handler{uc: uc, log: log}
}

func (h *Handler) Router(authMiddleware func(http.Handler) http.Handler, readinessChecks ...telemetry.ReadinessCheck) http.Handler {
	r := chi.NewRouter()
	r.Use(telemetry.HTTPMetricsMiddleware("ledger-service"))
	r.Use(telemetry.HTTPMiddleware("ledger-service"))

	r.Handle("/metrics", telemetry.MetricsHandler())
	r.Get("/healthz", telemetry.HealthzHandler("ledger-service"))
	r.Get("/readyz", telemetry.ReadyzHandler("ledger-service", readinessChecks...))
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		writeSuccess(w, r, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Route("/api/v1/ledger", func(r chi.Router) {
		if authMiddleware != nil {
			r.Use(authMiddleware)
		}
		// Master Pos Dana ISAK 35
		r.Get("/funds", h.ListFunds)
		r.Post("/funds", h.CreateFund)
		r.Get("/funds/summary", h.GetFundSummary)
		r.Patch("/funds/{id}", h.UpdateFund)

		// Master Bagan Akun (COA)
		r.Get("/accounts", h.ListAccounts)
		r.Post("/accounts", h.CreateAccount)
		r.Patch("/accounts/{id}", h.UpdateAccount)

		// Jurnal & Transaksi Double-Entry
		r.Get("/journals", h.ListJournals)
		r.Post("/transactions/income", h.RecordIncome)
		r.Post("/transactions/expense", h.RecordExpense)
		r.Post("/transactions/transfer", h.RecordTransfer)
		r.Post("/journals/{id}/submit", h.SubmitDraftJournal)
		r.Post("/journals/{id}/approve", h.ApproveJournal)
		r.Post("/journals/{id}/reject", h.RejectJournal)
		r.Post("/journals/{id}/reverse", h.ReverseJournal)

		// Periode Tutup Buku
		r.Get("/periods", h.ListClosedPeriods)
		r.Post("/periods/close", h.CloseFiscalPeriod)

		// Rekonsiliasi Bank
		r.Get("/reconciliation", h.ListReconciliations)
		r.Post("/reconciliation", h.ImportReconciliations)
		r.Post("/reconciliation/auto-match", h.AutoMatchReconciliations)
		r.Post("/reconciliation/{id}/match", h.MatchReconciliation)
	})

	return r
}

func (h *Handler) ListFunds(w http.ResponseWriter, r *http.Request) {
	funds, err := h.uc.ListFunds(r.Context())
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	if funds == nil {
		funds = []entity.Fund{}
	}
	writeSuccess(w, r, http.StatusOK, funds)
}

func (h *Handler) GetFundSummary(w http.ResponseWriter, r *http.Request) {
	var asOf *time.Time
	if raw := strings.TrimSpace(r.URL.Query().Get("as_of")); raw != "" {
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_DATE", "Format tanggal as_of harus YYYY-MM-DD.")
			return
		}
		asOf = &t
	}
	summary, err := h.uc.GetFundSummary(r.Context(), asOf)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	if summary == nil {
		summary = []entity.FundSummary{}
	}
	writeSuccess(w, r, http.StatusOK, summary)
}

type createFundRequest struct {
	Code            string `json:"code"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	RestrictionType string `json:"restriction_type"`
}

func (h *Handler) CreateFund(w http.ResponseWriter, r *http.Request) {
	var req createFundRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	fund, err := h.uc.CreateFund(r.Context(), usecase.CreateFundInput{
		Code:            req.Code,
		Name:            req.Name,
		Description:     req.Description,
		RestrictionType: entity.RestrictionType(req.RestrictionType),
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, fund)
}

type updateFundRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	IsActive    *bool   `json:"is_active"`
}

func (h *Handler) UpdateFund(w http.ResponseWriter, r *http.Request) {
	fundID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || fundID == uuid.Nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "ID pos dana tidak valid.")
		return
	}
	var req updateFundRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	fund, err := h.uc.UpdateFund(r.Context(), usecase.UpdateFundInput{
		FundID:      fundID,
		Name:        req.Name,
		Description: req.Description,
		IsActive:    req.IsActive,
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, fund)
}

func (h *Handler) ListAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := h.uc.ListAccounts(r.Context())
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	if accounts == nil {
		accounts = []entity.Account{}
	}
	writeSuccess(w, r, http.StatusOK, accounts)
}

type createAccountRequest struct {
	Code          string  `json:"code"`
	Name          string  `json:"name"`
	AccountType   string  `json:"account_type"`
	NormalBalance string  `json:"normal_balance"`
	FundID        *string `json:"fund_id"`
	ParentID      *string `json:"parent_id"`
}

func (h *Handler) CreateAccount(w http.ResponseWriter, r *http.Request) {
	var req createAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	var fundID *uuid.UUID
	if req.FundID != nil && strings.TrimSpace(*req.FundID) != "" {
		id, err := uuid.Parse(strings.TrimSpace(*req.FundID))
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "fund_id tidak valid.")
			return
		}
		fundID = &id
	}
	var parentID *uuid.UUID
	if req.ParentID != nil && strings.TrimSpace(*req.ParentID) != "" {
		id, err := uuid.Parse(strings.TrimSpace(*req.ParentID))
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "parent_id tidak valid.")
			return
		}
		parentID = &id
	}
	acc, err := h.uc.CreateAccount(r.Context(), usecase.CreateAccountInput{
		Code:          req.Code,
		Name:          req.Name,
		AccountType:   entity.AccountType(req.AccountType),
		NormalBalance: entity.NormalBalance(req.NormalBalance),
		FundID:        fundID,
		ParentID:      parentID,
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, acc)
}

type updateAccountRequest struct {
	Name     *string `json:"name"`
	IsActive *bool   `json:"is_active"`
}

func (h *Handler) UpdateAccount(w http.ResponseWriter, r *http.Request) {
	accID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || accID == uuid.Nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "ID akun tidak valid.")
		return
	}
	var req updateAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	acc, err := h.uc.UpdateAccount(r.Context(), usecase.UpdateAccountInput{
		AccountID: accID,
		Name:      req.Name,
		IsActive:  req.IsActive,
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, acc)
}

func (h *Handler) ListJournals(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	journals, err := h.uc.ListJournals(r.Context(), limit, offset)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	if journals == nil {
		journals = []entity.JournalEntry{}
	}
	writeSuccess(w, r, http.StatusOK, journals)
}

type incomeRequest struct {
	TransactionDate  string  `json:"transaction_date"`
	FundID           string  `json:"fund_id"`
	CashAccountID    string  `json:"cash_account_id"`
	RevenueAccountID string  `json:"revenue_account_id"`
	Amount           int64   `json:"amount"`
	Description      string  `json:"description"`
	ReceiptURL       *string `json:"receipt_url"`
	SaveAsDraft      bool    `json:"save_as_draft"`
}

func (h *Handler) RecordIncome(w http.ResponseWriter, r *http.Request) {
	idemKey := strings.TrimSpace(r.Header.Get(headerIdempotencyKey))
	if idemKey == "" {
		writeError(w, r, http.StatusBadRequest, "MISSING_IDEMPOTENCY_KEY", "Header Idempotency-Key wajib diisi.")
		return
	}

	var req incomeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}

	txDate, err := parseDateOrNow(req.TransactionDate)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_DATE", "Format transaction_date harus YYYY-MM-DD.")
		return
	}
	fundID, err := uuid.Parse(req.FundID)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "fund_id tidak valid.")
		return
	}
	cashID, err := uuid.Parse(req.CashAccountID)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "cash_account_id tidak valid.")
		return
	}
	revID, err := uuid.Parse(req.RevenueAccountID)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "revenue_account_id tidak valid.")
		return
	}

	entry, err := h.uc.RecordIncome(r.Context(), usecase.RecordIncomeInput{
		IdempotencyKey:   idemKey,
		TransactionDate:  txDate,
		FundID:           fundID,
		CashAccountID:    cashID,
		RevenueAccountID: revID,
		Amount:           req.Amount,
		Description:      req.Description,
		ReceiptURL:       req.ReceiptURL,
		SaveAsDraft:      req.SaveAsDraft,
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, entry)
}

type expenseRequest struct {
	TransactionDate  string  `json:"transaction_date"`
	FundID           string  `json:"fund_id"`
	ExpenseAccountID string  `json:"expense_account_id"`
	CashAccountID    string  `json:"cash_account_id"`
	Amount           int64   `json:"amount"`
	Description      string  `json:"description"`
	ReceiptURL       *string `json:"receipt_url"`
	SaveAsDraft      bool    `json:"save_as_draft"`
}

func (h *Handler) RecordExpense(w http.ResponseWriter, r *http.Request) {
	idemKey := strings.TrimSpace(r.Header.Get(headerIdempotencyKey))
	if idemKey == "" {
		writeError(w, r, http.StatusBadRequest, "MISSING_IDEMPOTENCY_KEY", "Header Idempotency-Key wajib diisi.")
		return
	}

	var req expenseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}

	txDate, err := parseDateOrNow(req.TransactionDate)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_DATE", "Format transaction_date harus YYYY-MM-DD.")
		return
	}
	fundID, err := uuid.Parse(req.FundID)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "fund_id tidak valid.")
		return
	}
	expID, err := uuid.Parse(req.ExpenseAccountID)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "expense_account_id tidak valid.")
		return
	}
	cashID, err := uuid.Parse(req.CashAccountID)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "cash_account_id tidak valid.")
		return
	}

	entry, err := h.uc.RecordExpense(r.Context(), usecase.RecordExpenseInput{
		IdempotencyKey:   idemKey,
		TransactionDate:  txDate,
		FundID:           fundID,
		ExpenseAccountID: expID,
		CashAccountID:    cashID,
		Amount:           req.Amount,
		Description:      req.Description,
		ReceiptURL:       req.ReceiptURL,
		SaveAsDraft:      req.SaveAsDraft,
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, entry)
}

type transferRequest struct {
	TransactionDate string `json:"transaction_date"`
	FundID          string `json:"fund_id"`
	FromAccountID   string `json:"from_account_id"`
	ToAccountID     string `json:"to_account_id"`
	Amount          int64  `json:"amount"`
	Description     string `json:"description"`
	SaveAsDraft     bool   `json:"save_as_draft"`
}

func (h *Handler) RecordTransfer(w http.ResponseWriter, r *http.Request) {
	idemKey := strings.TrimSpace(r.Header.Get(headerIdempotencyKey))
	if idemKey == "" {
		writeError(w, r, http.StatusBadRequest, "MISSING_IDEMPOTENCY_KEY", "Header Idempotency-Key wajib diisi.")
		return
	}

	var req transferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}

	txDate, err := parseDateOrNow(req.TransactionDate)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_DATE", "Format transaction_date harus YYYY-MM-DD.")
		return
	}
	fundID, err := uuid.Parse(req.FundID)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "fund_id tidak valid.")
		return
	}
	fromID, err := uuid.Parse(req.FromAccountID)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "from_account_id tidak valid.")
		return
	}
	toID, err := uuid.Parse(req.ToAccountID)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "to_account_id tidak valid.")
		return
	}

	entry, err := h.uc.RecordTransfer(r.Context(), usecase.RecordTransferInput{
		IdempotencyKey:  idemKey,
		TransactionDate: txDate,
		FundID:          fundID,
		FromAccountID:   fromID,
		ToAccountID:     toID,
		Amount:          req.Amount,
		Description:     req.Description,
		SaveAsDraft:     req.SaveAsDraft,
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, entry)
}

func (h *Handler) SubmitDraftJournal(w http.ResponseWriter, r *http.Request) {
	journalID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "ID jurnal tidak valid.")
		return
	}
	entry, err := h.uc.SubmitDraftJournal(r.Context(), journalID)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, entry)
}

func (h *Handler) ApproveJournal(w http.ResponseWriter, r *http.Request) {
	journalID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "ID jurnal tidak valid.")
		return
	}

	entry, err := h.uc.ApproveJournal(r.Context(), journalID)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, entry)
}

type rejectJournalRequest struct {
	Reason string `json:"reason"`
}

func (h *Handler) RejectJournal(w http.ResponseWriter, r *http.Request) {
	journalID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "ID jurnal tidak valid.")
		return
	}
	var req rejectJournalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	entry, err := h.uc.RejectJournal(r.Context(), usecase.RejectJournalInput{
		JournalID: journalID,
		Reason:    req.Reason,
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, entry)
}

type reverseRequest struct {
	Reason string `json:"reason"`
}

func (h *Handler) ReverseJournal(w http.ResponseWriter, r *http.Request) {
	idemKey := strings.TrimSpace(r.Header.Get(headerIdempotencyKey))
	if idemKey == "" {
		writeError(w, r, http.StatusBadRequest, "MISSING_IDEMPOTENCY_KEY", "Header Idempotency-Key wajib diisi.")
		return
	}

	journalID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "ID jurnal tidak valid.")
		return
	}

	var req reverseRequest
	_ = json.NewDecoder(r.Body).Decode(&req) // reason is optional

	entry, err := h.uc.ReverseJournal(r.Context(), usecase.ReverseJournalInput{
		IdempotencyKey:  idemKey,
		OriginalEntryID: journalID,
		Reason:          req.Reason,
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, entry)
}

type closePeriodRequest struct {
	Year  int `json:"year"`
	Month int `json:"month"`
}

func (h *Handler) ListClosedPeriods(w http.ResponseWriter, r *http.Request) {
	periods, err := h.uc.ListClosedFiscalPeriods(r.Context())
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	if periods == nil {
		periods = []entity.FiscalPeriod{}
	}
	writeSuccess(w, r, http.StatusOK, periods)
}

func (h *Handler) CloseFiscalPeriod(w http.ResponseWriter, r *http.Request) {
	var req closePeriodRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}

	fp, err := h.uc.CloseFiscalPeriod(r.Context(), req.Year, req.Month)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, fp)
}

func (h *Handler) ListReconciliations(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	items, err := h.uc.ListReconciliations(r.Context(), status)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	if items == nil {
		items = []entity.BankReconciliationItem{}
	}
	writeSuccess(w, r, http.StatusOK, items)
}

type reconciliationRowRequest struct {
	TransactionDate string `json:"transaction_date"`
	Description     string `json:"description"`
	Amount          int64  `json:"amount"`
	Direction       string `json:"direction"`
	ReferenceNo     string `json:"reference_no"`
}

type importReconciliationsRequest struct {
	AccountID *string                    `json:"account_id"`
	Rows      []reconciliationRowRequest `json:"rows"`
}

func (h *Handler) ImportReconciliations(w http.ResponseWriter, r *http.Request) {
	idemKey := strings.TrimSpace(r.Header.Get(headerIdempotencyKey))
	if idemKey == "" {
		writeError(w, r, http.StatusBadRequest, "MISSING_IDEMPOTENCY_KEY", "Header Idempotency-Key wajib diisi.")
		return
	}
	var req importReconciliationsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	var accountID *uuid.UUID
	if req.AccountID != nil && strings.TrimSpace(*req.AccountID) != "" {
		id, err := uuid.Parse(strings.TrimSpace(*req.AccountID))
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "account_id tidak valid.")
			return
		}
		accountID = &id
	}
	rows := make([]usecase.ReconciliationRowInput, 0, len(req.Rows))
	for _, row := range req.Rows {
		txDate, err := parseDateOrNow(row.TransactionDate)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_DATE", "Format transaction_date harus YYYY-MM-DD.")
			return
		}
		rows = append(rows, usecase.ReconciliationRowInput{
			TransactionDate: txDate,
			Description:     row.Description,
			Amount:          row.Amount,
			Direction:       entity.ReconciliationDirection(row.Direction),
			ReferenceNo:     row.ReferenceNo,
		})
	}
	saved, err := h.uc.ImportReconciliations(r.Context(), usecase.ImportReconciliationsInput{
		IdempotencyKey: idemKey,
		AccountID:      accountID,
		Rows:           rows,
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, saved)
}

type matchReconciliationRequest struct {
	JournalEntryID string `json:"journal_entry_id"`
}

func (h *Handler) MatchReconciliation(w http.ResponseWriter, r *http.Request) {
	recID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || recID == uuid.Nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "ID mutasi rekonsiliasi tidak valid.")
		return
	}
	var req matchReconciliationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	journalID, err := uuid.Parse(req.JournalEntryID)
	if err != nil || journalID == uuid.Nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "journal_entry_id tidak valid.")
		return
	}
	matched, err := h.uc.MatchReconciliation(r.Context(), recID, journalID)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, matched)
}

func (h *Handler) AutoMatchReconciliations(w http.ResponseWriter, r *http.Request) {
	res, err := h.uc.AutoMatchReconciliations(r.Context())
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, res)
}

func (h *Handler) handleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrUnbalancedJournal):
		writeError(w, r, http.StatusUnprocessableEntity, "LEDGER_UNBALANCED_JOURNAL", "Total debit dan kredit tidak seimbang.")
	case errors.Is(err, domain.ErrPeriodClosed):
		writeError(w, r, http.StatusUnprocessableEntity, "LEDGER_PERIOD_CLOSED", "Periode buku bulan ini sudah ditutup.")
	case errors.Is(err, domain.ErrInsufficientFund):
		writeError(w, r, http.StatusUnprocessableEntity, "LEDGER_INSUFFICIENT_FUND", "Saldo dana terikat tidak mencukupi.")
	case errors.Is(err, domain.ErrCannotDeactivateSystemFund):
		writeError(w, r, http.StatusUnprocessableEntity, "LEDGER_SYSTEM_FUND_PROTECTED", "Pos dana sistem default ISAK 35 tidak boleh dihapus atau dinonaktifkan.")
	case errors.Is(err, domain.ErrInvalidRejectionReason):
		writeError(w, r, http.StatusUnprocessableEntity, "LEDGER_INVALID_REJECTION_REASON", "Alasan penolakan wajib diisi minimal 5 karakter.")
	case errors.Is(err, domain.ErrInvalidAmount), errors.Is(err, domain.ErrInvalidLineAmount), errors.Is(err, domain.ErrInvalidTransfer), errors.Is(err, domain.ErrInvalidAccountType), errors.Is(err, domain.ErrInvalidPeriod), errors.Is(err, domain.ErrInactiveAccount), errors.Is(err, domain.ErrInvalidFundInput), errors.Is(err, domain.ErrInvalidAccountInput), errors.Is(err, domain.ErrInvalidReconciliation):
		writeError(w, r, http.StatusUnprocessableEntity, "LEDGER_INVALID_INPUT", err.Error())
	case errors.Is(err, domain.ErrAlreadyReversed), errors.Is(err, domain.ErrDuplicateIdempotency), errors.Is(err, domain.ErrFundCodeExists), errors.Is(err, domain.ErrAccountCodeExists), errors.Is(err, domain.ErrAlreadyMatched):
		writeError(w, r, http.StatusConflict, "LEDGER_CONFLICT", err.Error())
	case errors.Is(err, domain.ErrJournalNotPending), errors.Is(err, domain.ErrJournalNotDraft), errors.Is(err, domain.ErrJournalNotPosted):
		writeError(w, r, http.StatusConflict, "LEDGER_INVALID_STATUS", err.Error())
	case errors.Is(err, domain.ErrFundNotFound), errors.Is(err, domain.ErrAccountNotFound), errors.Is(err, domain.ErrJournalNotFound), errors.Is(err, domain.ErrReconciliationNotFound):
		writeError(w, r, http.StatusNotFound, "LEDGER_NOT_FOUND", err.Error())
	case errors.Is(err, domain.ErrPlanUpgradeRequired):
		msg := strings.TrimPrefix(err.Error(), domain.ErrPlanUpgradeRequired.Error()+": ")
		writeError(w, r, http.StatusForbidden, "PLAN_UPGRADE_REQUIRED", msg)
	case errors.Is(err, domain.ErrForbiddenRole):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN_ROLE", "Anda tidak memiliki izin peran keuangan untuk aksi ini.")
	case errors.Is(err, domain.ErrMissingTenantID), errors.Is(err, domain.ErrMissingUserID):
		writeError(w, r, http.StatusUnauthorized, "MISSING_CONTEXT", "Konteks tenant atau user tidak lengkap.")
	default:
		logger.FromContext(r.Context(), h.log).Error("ledger internal error", slog.String("error", err.Error()))
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Terjadi kesalahan internal pada server.")
	}
}

func parseDateOrNow(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Now().UTC(), nil
	}
	return time.Parse("2006-01-02", raw)
}

func writeSuccess(w http.ResponseWriter, r *http.Request, statusCode int, data any) {
	reqID, _ := tenantctx.RequestID(r.Context())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"data":    data,
		"meta": map[string]any{
			"request_id": reqID,
		},
	})
}

func writeError(w http.ResponseWriter, r *http.Request, statusCode int, code, message string) {
	reqID, _ := tenantctx.RequestID(r.Context())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": false,
		"error": map[string]any{
			"code":    code,
			"message": message,
			"details": []any{},
		},
		"meta": map[string]any{
			"request_id": reqID,
		},
	})
}
