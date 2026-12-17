package http

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/telemetry"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

// Handler exposes tenant-iam-service REST endpoints following docs/API.md.
type Handler struct {
	uc  *usecase.TenantUseCase
	log *slog.Logger
}

// NewHandler creates a new HTTP Handler.
func NewHandler(uc *usecase.TenantUseCase, log *slog.Logger) *Handler {
	if log == nil {
		log = slog.Default()
	}
	return &Handler{uc: uc, log: log}
}

// Router builds a chi.Router with healthcheck and TakmirDigital-authenticated tenant routes.
func (h *Handler) Router(authMiddleware func(http.Handler) http.Handler, readinessChecks ...telemetry.ReadinessCheck) http.Handler {
	r := chi.NewRouter()
	r.Use(telemetry.HTTPMetricsMiddleware("tenant-iam-service"))
	r.Use(telemetry.HTTPMiddleware("tenant-iam-service"))

	r.Handle("/metrics", telemetry.MetricsHandler())
	r.Get("/healthz", telemetry.HealthzHandler("tenant-iam-service"))
	r.Get("/readyz", telemetry.ReadyzHandler("tenant-iam-service", readinessChecks...))
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		writeSuccess(w, r, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Route("/api/v1/tenants", func(r chi.Router) {
		if authMiddleware != nil {
			r.Use(authMiddleware)
		}
		r.Post("/activate", h.ActivateTenant)
		r.Get("/me", h.GetMe)
		r.Patch("/me/config", h.UpdateConfig)
		r.Get("/members", h.ListMembers)
		r.Post("/members", h.UpsertMember)
	})

	return r
}

type activateTenantRequest struct {
	Slug                      string `json:"slug"`
	Timezone                  string `json:"timezone"`
	ApprovalThreshold         *int64 `json:"approval_threshold"`
	PublicTransparencyEnabled *bool  `json:"public_transparency_enabled"`
}

func (h *Handler) ActivateTenant(w http.ResponseWriter, r *http.Request) {
	var req activateTenantRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}

	cfg, err := h.uc.ActivateTenant(r.Context(), usecase.ActivateTenantInput{
		Slug:                      req.Slug,
		Timezone:                  req.Timezone,
		ApprovalThreshold:         req.ApprovalThreshold,
		PublicTransparencyEnabled: req.PublicTransparencyEnabled,
	})
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}

	writeSuccess(w, r, http.StatusCreated, cfg)
}

func (h *Handler) GetMe(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.uc.GetTenantConfig(r.Context())
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, cfg)
}

type updateConfigRequest struct {
	Timezone                  *string `json:"timezone"`
	ApprovalThreshold         *int64  `json:"approval_threshold"`
	PublicTransparencyEnabled *bool   `json:"public_transparency_enabled"`
	CustomDomain              *string `json:"custom_domain"`
}

func (h *Handler) UpdateConfig(w http.ResponseWriter, r *http.Request) {
	var req updateConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}

	cfg, err := h.uc.UpdateTenantConfig(r.Context(), usecase.UpdateTenantConfigInput{
		Timezone:                  req.Timezone,
		ApprovalThreshold:         req.ApprovalThreshold,
		PublicTransparencyEnabled: req.PublicTransparencyEnabled,
		CustomDomain:              req.CustomDomain,
	})
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}

	writeSuccess(w, r, http.StatusOK, cfg)
}

func (h *Handler) ListMembers(w http.ResponseWriter, r *http.Request) {
	members, err := h.uc.ListMembers(r.Context())
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	if members == nil {
		members = []entity.FinanceMember{}
	}
	writeSuccess(w, r, http.StatusOK, members)
}

type upsertMemberRequest struct {
	UserID      string `json:"user_id"`
	FinanceRole string `json:"finance_role"`
	IsActive    *bool  `json:"is_active"`
}

func (h *Handler) UpsertMember(w http.ResponseWriter, r *http.Request) {
	var req upsertMemberRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}

	userID, err := uuid.Parse(req.UserID)
	if err != nil || userID == uuid.Nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_USER_ID", "Format user_id harus berupa UUID valid.")
		return
	}

	member, err := h.uc.UpsertMember(r.Context(), usecase.UpsertMemberInput{
		UserID:      userID,
		FinanceRole: entity.FinanceRole(req.FinanceRole),
		IsActive:    req.IsActive,
	})
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}

	writeSuccess(w, r, http.StatusOK, member)
}

func (h *Handler) handleDomainError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrTenantNotFound):
		writeError(w, r, http.StatusNotFound, "TENANT_NOT_FOUND", "Konfigurasi keuangan masjid belum diaktifkan.")
	case errors.Is(err, domain.ErrTenantAlreadyActive):
		writeError(w, r, http.StatusConflict, "TENANT_ALREADY_ACTIVE", "Modul keuangan masjid ini sudah aktif.")
	case errors.Is(err, domain.ErrSlugAlreadyUsed):
		writeError(w, r, http.StatusConflict, "SLUG_ALREADY_USED", "Subdomain/slug masjid sudah digunakan.")
	case errors.Is(err, domain.ErrForbiddenRole):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN_ROLE", "Anda tidak memiliki izin peran keuangan untuk aksi ini.")
	case errors.Is(err, domain.ErrInvalidSlug):
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_SLUG", "Slug harus huruf kecil/angka/strip (3-100 karakter).")
	case errors.Is(err, domain.ErrInvalidThreshold):
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_THRESHOLD", "Batas nominal approval tidak boleh negatif.")
	case errors.Is(err, domain.ErrInvalidFinanceRole):
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FINANCE_ROLE", "Peran keuangan harus OWNER, TREASURER, AUDITOR, atau STAFF.")
	case errors.Is(err, domain.ErrMissingTenantID), errors.Is(err, domain.ErrMissingUserID):
		writeError(w, r, http.StatusUnauthorized, "MISSING_CONTEXT", "Konteks tenant atau user tidak lengkap.")
	default:
		logger.FromContext(r.Context(), h.log).Error("internal error", slog.String("error", err.Error()))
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
