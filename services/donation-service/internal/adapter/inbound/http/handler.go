package http

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/telemetry"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/donation-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/donation-service/internal/domain"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

const headerIdempotencyKey = "Idempotency-Key"

type Handler struct {
	uc  *usecase.DonationUseCase
	log *slog.Logger
}

func NewHandler(uc *usecase.DonationUseCase, log *slog.Logger) *Handler {
	if log == nil {
		log = slog.Default()
	}
	return &Handler{uc: uc, log: log}
}

func (h *Handler) Router(authMiddleware func(http.Handler) http.Handler, readinessChecks ...telemetry.ReadinessCheck) http.Handler {
	r := chi.NewRouter()
	r.Use(telemetry.HTTPMetricsMiddleware("donation-service"))
	r.Use(telemetry.HTTPMiddleware("donation-service"))

	r.Handle("/metrics", telemetry.MetricsHandler())
	r.Get("/healthz", telemetry.HealthzHandler("donation-service"))
	r.Get("/readyz", telemetry.ReadyzHandler("donation-service", readinessChecks...))
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		writeSuccess(w, r, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Authenticated campaign, receipt & recurring pledge endpoints (DKM / TakmirDigital session).
	r.Route("/api/v1/donations", func(r chi.Router) {
		if authMiddleware != nil {
			r.Use(authMiddleware)
		}
		r.Post("/campaigns", h.CreateCampaign)
		r.Get("/campaigns", h.ListCampaigns)
		r.Get("/pledges", h.ListPledges)
		r.Post("/pledges", h.CreatePledge)
		r.Get("/{id}/receipt", h.GetDonationReceipt)
	})

	// Public donor endpoints (no login required, tenant resolved by mosque slug).
	r.Route("/api/v1/public/{slug}", func(r chi.Router) {
		r.Get("/campaigns", h.ListPublicCampaigns)
		r.Post("/donations", h.InitiatePublicDonation)
	})

	// Payment Gateway Webhook receiver (verified via constant-time signature).
	r.Post("/api/v1/webhooks/payments/{provider}", h.HandleWebhook)

	return r
}

type createCampaignRequest struct {
	FundID       string     `json:"fund_id"`
	Title        string     `json:"title"`
	Slug         string     `json:"slug"`
	TargetAmount int64      `json:"target_amount"`
	StartAt      *time.Time `json:"start_at"`
	EndAt        *time.Time `json:"end_at"`
}

func (h *Handler) CreateCampaign(w http.ResponseWriter, r *http.Request) {
	var req createCampaignRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	fundID, err := uuid.Parse(req.FundID)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "fund_id tidak valid.")
		return
	}

	camp, err := h.uc.CreateCampaign(r.Context(), usecase.CreateCampaignInput{
		FundID:       fundID,
		Title:        req.Title,
		Slug:         req.Slug,
		TargetAmount: req.TargetAmount,
		StartAt:      req.StartAt,
		EndAt:        req.EndAt,
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, camp)
}

func (h *Handler) ListCampaigns(w http.ResponseWriter, r *http.Request) {
	items, err := h.uc.ListCampaigns(r.Context())
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	if items == nil {
		items = []entity.Campaign{}
	}
	writeSuccess(w, r, http.StatusOK, items)
}

func (h *Handler) GetDonationReceipt(w http.ResponseWriter, r *http.Request) {
	donationID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || donationID == uuid.Nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "ID donasi tidak valid.")
		return
	}
	receipt, err := h.uc.GetDonationReceipt(r.Context(), donationID)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, receipt)
}

func (h *Handler) ListPledges(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	pledges, err := h.uc.ListPledges(r.Context(), status)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	if pledges == nil {
		pledges = []entity.DonationPledge{}
	}
	writeSuccess(w, r, http.StatusOK, pledges)
}

type createPledgeRequest struct {
	FundID      string  `json:"fund_id"`
	CampaignID  *string `json:"campaign_id"`
	DonorName   string  `json:"donor_name"`
	DonorPhone  *string `json:"donor_phone"`
	DonorEmail  *string `json:"donor_email"`
	Amount      int64   `json:"amount"`
	Frequency   string  `json:"frequency"`
	NextDueDate string  `json:"next_due_date"`
	Notes       string  `json:"notes"`
}

func (h *Handler) CreatePledge(w http.ResponseWriter, r *http.Request) {
	var req createPledgeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	fundID, err := uuid.Parse(req.FundID)
	if err != nil || fundID == uuid.Nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "fund_id tidak valid.")
		return
	}
	var campaignID *uuid.UUID
	if req.CampaignID != nil && strings.TrimSpace(*req.CampaignID) != "" {
		id, err := uuid.Parse(strings.TrimSpace(*req.CampaignID))
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "campaign_id tidak valid.")
			return
		}
		campaignID = &id
	}
	var nextDue time.Time
	if raw := strings.TrimSpace(req.NextDueDate); raw != "" {
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_DATE", "Format next_due_date harus YYYY-MM-DD.")
			return
		}
		nextDue = t
	}
	pledge, err := h.uc.CreatePledge(r.Context(), usecase.CreatePledgeInput{
		IdempotencyKey: strings.TrimSpace(r.Header.Get(headerIdempotencyKey)),
		FundID:         fundID,
		CampaignID:     campaignID,
		DonorName:      req.DonorName,
		DonorPhone:     req.DonorPhone,
		DonorEmail:     req.DonorEmail,
		Amount:         req.Amount,
		Frequency:      entity.PledgeFrequency(req.Frequency),
		NextDueDate:    nextDue,
		Notes:          req.Notes,
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, pledge)
}

func (h *Handler) ListPublicCampaigns(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	items, err := h.uc.ListPublicCampaigns(r.Context(), slug)
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	if items == nil {
		items = []entity.Campaign{}
	}
	writeSuccess(w, r, http.StatusOK, items)
}

type initiateDonationRequest struct {
	CampaignID    *string `json:"campaign_id"`
	FundID        *string `json:"fund_id"`
	DonorName     string  `json:"donor_name"`
	DonorPhone    *string `json:"donor_phone"`
	IsAnonymous   bool    `json:"is_anonymous"`
	Amount        int64   `json:"amount"`
	PaymentMethod string  `json:"payment_method"`
	Provider      string  `json:"provider"`
}

func (h *Handler) InitiatePublicDonation(w http.ResponseWriter, r *http.Request) {
	idemKey := strings.TrimSpace(r.Header.Get(headerIdempotencyKey))
	if idemKey == "" {
		writeError(w, r, http.StatusBadRequest, "MISSING_IDEMPOTENCY_KEY", "Header Idempotency-Key wajib diisi.")
		return
	}

	var req initiateDonationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}

	var campaignID *uuid.UUID
	if req.CampaignID != nil && *req.CampaignID != "" {
		id, err := uuid.Parse(*req.CampaignID)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "campaign_id tidak valid.")
			return
		}
		campaignID = &id
	}
	var fundID *uuid.UUID
	if req.FundID != nil && *req.FundID != "" {
		id, err := uuid.Parse(*req.FundID)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "fund_id tidak valid.")
			return
		}
		fundID = &id
	}

	don, err := h.uc.InitiatePublicDonation(r.Context(), usecase.InitiateDonationInput{
		TenantSlug:     chi.URLParam(r, "slug"),
		IdempotencyKey: idemKey,
		CampaignID:     campaignID,
		FundID:         fundID,
		DonorName:      req.DonorName,
		DonorPhone:     req.DonorPhone,
		IsAnonymous:    req.IsAnonymous,
		Amount:         req.Amount,
		PaymentMethod:  req.PaymentMethod,
		Provider:       entity.PaymentProviderName(strings.ToUpper(strings.TrimSpace(req.Provider))),
	})
	if err != nil {
		h.handleError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, don)
}

func (h *Handler) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	providerName := entity.PaymentProviderName(strings.ToUpper(strings.TrimSpace(chi.URLParam(r, "provider"))))
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_BODY", "Gagal membaca body webhook.")
		return
	}

	res, err := h.uc.HandlePaymentWebhook(r.Context(), providerName, r.Header, body)
	if err != nil {
		h.handleError(w, r, err)
		return
	}

	// Never log donor PII or raw_payload; log only non-PII identifiers.
	h.log.Info("payment webhook processed",
		slog.String("provider", string(providerName)),
		slog.String("donation_id", res.DonationID.String()),
		slog.String("status", string(res.Status)),
		slog.Bool("duplicate", res.Duplicate),
	)

	writeSuccess(w, r, http.StatusOK, map[string]any{
		"donation_id": res.DonationID,
		"status":      res.Status,
		"duplicate":   res.Duplicate,
	})
}

func (h *Handler) handleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidSignature):
		writeError(w, r, http.StatusUnauthorized, "INVALID_SIGNATURE", "Signature webhook tidak valid.")
	case errors.Is(err, domain.ErrCampaignNotFound), errors.Is(err, domain.ErrDonationNotFound), errors.Is(err, domain.ErrTenantNotFound):
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", err.Error())
	case errors.Is(err, domain.ErrSlugAlreadyUsed):
		writeError(w, r, http.StatusConflict, "SLUG_ALREADY_USED", "Slug kampanye sudah digunakan.")
	case errors.Is(err, domain.ErrInvalidStateTransition), errors.Is(err, domain.ErrDonationNotPaid):
		writeError(w, r, http.StatusConflict, "INVALID_STATE_TRANSITION", err.Error())
	case errors.Is(err, domain.ErrInvalidAmount), errors.Is(err, domain.ErrInvalidSlug), errors.Is(err, domain.ErrCampaignInactive), errors.Is(err, domain.ErrInvalidExternalID), errors.Is(err, domain.ErrUnsupportedProvider), errors.Is(err, domain.ErrInvalidPledgeInput):
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_INPUT", err.Error())
	case errors.Is(err, domain.ErrPlanUpgradeRequired):
		msg := strings.TrimPrefix(err.Error(), domain.ErrPlanUpgradeRequired.Error()+": ")
		writeError(w, r, http.StatusForbidden, "PLAN_UPGRADE_REQUIRED", msg)
	case errors.Is(err, domain.ErrForbiddenRole), errors.Is(err, domain.ErrTenantSuspended):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", err.Error())
	case errors.Is(err, domain.ErrMissingTenantID), errors.Is(err, domain.ErrMissingUserID):
		writeError(w, r, http.StatusUnauthorized, "MISSING_CONTEXT", "Konteks autentikasi tidak lengkap.")
	default:
		logger.FromContext(r.Context(), h.log).Error("donation internal error", slog.String("error", err.Error()))
		writeError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Terjadi kesalahan internal pada server.")
	}
}

func writeSuccess(w http.ResponseWriter, r *http.Request, statusCode int, data any) {
	reqID, _ := tenantctx.RequestID(r.Context())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"data":    data,
		"meta":    map[string]any{"request_id": reqID},
	})
}

func writeError(w http.ResponseWriter, r *http.Request, statusCode int, code, message string) {
	reqID, _ := tenantctx.RequestID(r.Context())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": false,
		"error":   map[string]any{"code": code, "message": message, "details": []any{}},
		"meta":    map[string]any{"request_id": reqID},
	})
}
