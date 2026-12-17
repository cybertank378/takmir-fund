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
		r.Get("/funds", h.ListFunds)
		r.Get("/funds/summary", h.GetFundSummary)
		r.Get("/accounts", h.ListAccounts)
		r.Get("/journals", h.ListJournals)
		r.Post("/transactions/income", h.RecordIncome)
		r.Post("/transactions/expense", h.RecordExpense)
		r.Post("/transactions/transfer", h.RecordTransfer)
		r.Post("/journals/{id}/approve", h.ApproveJournal)
		r.Post("/journals/{id}/reverse", h.ReverseJournal)
		r.Post("/periods/close", h.CloseFiscalPeriod)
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
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, entry)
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

func (h *Handler) handleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrUnbalancedJournal):
		writeError(w, r, http.StatusUnprocessableEntity, "LEDGER_UNBALANCED_JOURNAL", "Total debit dan kredit tidak seimbang.")
	case errors.Is(err, domain.ErrPeriodClosed):
		writeError(w, r, http.StatusUnprocessableEntity, "LEDGER_PERIOD_CLOSED", "Periode buku bulan ini sudah ditutup.")
	case errors.Is(err, domain.ErrInsufficientFund):
		writeError(w, r, http.StatusUnprocessableEntity, "LEDGER_INSUFFICIENT_FUND", "Saldo dana terikat tidak mencukupi.")
	case errors.Is(err, domain.ErrInvalidAmount), errors.Is(err, domain.ErrInvalidLineAmount), errors.Is(err, domain.ErrInvalidTransfer), errors.Is(err, domain.ErrInvalidAccountType), errors.Is(err, domain.ErrInvalidPeriod), errors.Is(err, domain.ErrInactiveAccount):
		writeError(w, r, http.StatusUnprocessableEntity, "LEDGER_INVALID_INPUT", err.Error())
	case errors.Is(err, domain.ErrAlreadyReversed), errors.Is(err, domain.ErrDuplicateIdempotency):
		writeError(w, r, http.StatusConflict, "LEDGER_CONFLICT", err.Error())
	case errors.Is(err, domain.ErrJournalNotPending), errors.Is(err, domain.ErrJournalNotPosted):
		writeError(w, r, http.StatusConflict, "LEDGER_INVALID_STATUS", err.Error())
	case errors.Is(err, domain.ErrFundNotFound), errors.Is(err, domain.ErrAccountNotFound), errors.Is(err, domain.ErrJournalNotFound):
		writeError(w, r, http.StatusNotFound, "LEDGER_NOT_FOUND", err.Error())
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
