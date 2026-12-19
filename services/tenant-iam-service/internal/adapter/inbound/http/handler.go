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

	// Public mosque identity, verified directory & On-Demand TLS domain check endpoints (no auth required)
	r.Get("/api/v1/public/directory", h.ListPublicDirectory)
	r.Get("/api/v1/public/domains/check", h.CheckPublicDomain)
	r.Get("/api/v1/public/{slug}/identity", h.GetPublicIdentity)

	// Public Demo Access endpoints (strictly gated by DEMO_MODE_ENABLED=true; 404 when disabled)
	r.Get("/api/v1/auth/demo-personas", h.GetDemoPersonas)
	r.Post("/api/v1/auth/demo-login", h.DemoLogin)

	r.Route("/api/v1/tenants", func(r chi.Router) {
		if authMiddleware != nil {
			r.Use(authMiddleware)
		}
		// Authenticated session aggregation (user profile + effective role + onboarding + tenant)
		r.Get("/session", h.GetSession)

		// SUPER_ADMIN & ADMIN_LTMNU platform adoption analytics (non-financial)
		r.Get("/adoption-stats", h.GetAdoptionStats)

		// SUPER_ADMIN cross-tenant management, billing & TakmirDigital sync
		r.Get("/", h.ListTenants)
		r.Post("/sync", h.SyncTenants)
		r.Get("/subscription-upgrades", h.ListSubscriptionUpgrades)
		r.Post("/subscription-upgrades/{requestId}/review", h.ReviewSubscriptionUpgrade)

		// Tenant-scoped onboarding, config & finance RBAC
		r.Post("/activate", h.ActivateTenant)
		r.Get("/me", h.GetMe)
		r.Patch("/me/config", h.UpdateConfig)
		r.Post("/me/refresh-master", h.RefreshMasterProfile)
		r.Put("/me/custom-domain", h.SetCustomDomain)
		r.Post("/me/custom-domain/verify", h.VerifyCustomDomain)
		r.Delete("/me/custom-domain", h.RemoveCustomDomain)
		r.Post("/me/subscription-upgrade", h.RequestSubscriptionUpgrade)
		r.Get("/me/subscription-upgrades", h.ListMySubscriptionUpgrades)
		r.Get("/members", h.ListMembers)
		r.Post("/members", h.UpsertMember)

		// SUPER_ADMIN tenant detail, status & direct subscription management
		r.Get("/{id}", h.GetTenantByID)
		r.Patch("/{id}/status", h.UpdateTenantStatus)
		r.Patch("/{id}/subscription", h.UpdateTenantSubscription)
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
	profile, err := h.uc.GetEnrichedTenantMe(r.Context())
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, profile)
}

func (h *Handler) RefreshMasterProfile(w http.ResponseWriter, r *http.Request) {
	profile, err := h.uc.RefreshMasterProfile(r.Context())
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, profile)
}

func (h *Handler) ListPublicDirectory(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page")))
	limit, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
	res, err := h.uc.ListPublicDirectory(r.Context(), entity.PublicDirectoryFilter{
		Search:       strings.TrimSpace(r.URL.Query().Get("search")),
		DistrictCode: strings.TrimSpace(r.URL.Query().Get("district_code")),
		Type:         strings.TrimSpace(r.URL.Query().Get("type")),
		Page:         page,
		Limit:        limit,
	})
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, res)
}

func (h *Handler) GetSession(w http.ResponseWriter, r *http.Request) {
	session, err := h.uc.GetSessionContext(r.Context())
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, session)
}

func (h *Handler) GetPublicIdentity(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	identity, err := h.uc.GetPublicIdentity(r.Context(), slug)
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, identity)
}

func (h *Handler) GetDemoPersonas(w http.ResponseWriter, r *http.Request) {
	personas, err := h.uc.ListDemoPersonas()
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, map[string]any{
		"demo_mode_enabled": true,
		"personas":          personas,
	})
}

type demoLoginRequest struct {
	Persona string `json:"persona"`
}

func (h *Handler) DemoLogin(w http.ResponseWriter, r *http.Request) {
	var req demoLoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}

	res, err := h.uc.DemoLogin(r.Context(), req.Persona)
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     res.CookieName,
		Value:    res.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   res.MaxAge,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	})

	writeSuccess(w, r, http.StatusOK, res.Session)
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

	profile, err := h.uc.UpdateTenantConfigEnriched(r.Context(), usecase.UpdateTenantConfigInput{
		Timezone:                  req.Timezone,
		ApprovalThreshold:         req.ApprovalThreshold,
		PublicTransparencyEnabled: req.PublicTransparencyEnabled,
		CustomDomain:              req.CustomDomain,
	})
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}

	writeSuccess(w, r, http.StatusOK, profile)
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

func (h *Handler) ListTenants(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page")))
	limit, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
	res, err := h.uc.ListEnrichedTenants(r.Context(), entity.TenantListFilter{
		Search: strings.TrimSpace(r.URL.Query().Get("search")),
		Status: strings.TrimSpace(r.URL.Query().Get("status")),
		Page:   page,
		Limit:  limit,
	})
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, res)
}

func (h *Handler) GetTenantByID(w http.ResponseWriter, r *http.Request) {
	tenantID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || tenantID == uuid.Nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_TENANT_ID", "Format tenant id harus berupa UUID valid.")
		return
	}
	profile, err := h.uc.GetEnrichedTenantByID(r.Context(), tenantID)
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, profile)
}

type updateTenantStatusRequest struct {
	Status string `json:"status"`
}

func (h *Handler) UpdateTenantStatus(w http.ResponseWriter, r *http.Request) {
	tenantID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || tenantID == uuid.Nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_TENANT_ID", "Format tenant id harus berupa UUID valid.")
		return
	}
	var req updateTenantStatusRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	cfg, err := h.uc.UpdateTenantStatus(r.Context(), tenantID, entity.TenantStatus(req.Status))
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, cfg)
}

func (h *Handler) SyncTenants(w http.ResponseWriter, r *http.Request) {
	res, err := h.uc.SyncMosquesFromTakmirDigital(r.Context())
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, res)
}

func (h *Handler) GetAdoptionStats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.uc.GetAdoptionStats(r.Context())
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, stats)
}

type subscriptionUpgradeRequest struct {
	TargetPlan   string `json:"target_plan"`
	ContactName  string `json:"contact_name"`
	ContactPhone string `json:"contact_phone"`
	Notes        string `json:"notes"`
}

func (h *Handler) RequestSubscriptionUpgrade(w http.ResponseWriter, r *http.Request) {
	var req subscriptionUpgradeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	res, err := h.uc.RequestSubscriptionUpgrade(r.Context(), usecase.SubscriptionUpgradeInput{
		TargetPlan:   req.TargetPlan,
		ContactName:  req.ContactName,
		ContactPhone: req.ContactPhone,
		Notes:        req.Notes,
	})
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusCreated, res)
}

func (h *Handler) ListMySubscriptionUpgrades(w http.ResponseWriter, r *http.Request) {
	items, err := h.uc.ListMySubscriptionUpgrades(r.Context())
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	if items == nil {
		items = []entity.SubscriptionUpgradeRequest{}
	}
	writeSuccess(w, r, http.StatusOK, items)
}

func (h *Handler) ListSubscriptionUpgrades(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page")))
	limit, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	res, err := h.uc.ListSubscriptionUpgrades(r.Context(), status, page, limit)
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, res)
}

type reviewSubscriptionUpgradeRequest struct {
	Action string `json:"action"`
	Notes  string `json:"notes"`
}

func (h *Handler) ReviewSubscriptionUpgrade(w http.ResponseWriter, r *http.Request) {
	requestID, err := uuid.Parse(chi.URLParam(r, "requestId"))
	if err != nil || requestID == uuid.Nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_REQUEST_ID", "Format requestId harus berupa UUID valid.")
		return
	}
	var req reviewSubscriptionUpgradeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	res, err := h.uc.ReviewSubscriptionUpgrade(r.Context(), usecase.ReviewSubscriptionUpgradeInput{
		RequestID: requestID,
		Action:    req.Action,
		Notes:     req.Notes,
	})
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, res)
}

type updateTenantSubscriptionRequest struct {
	PlanCode         string  `json:"plan_code"`
	Status           string  `json:"status"`
	CurrentPeriodEnd *string `json:"current_period_end"`
}

func (h *Handler) UpdateTenantSubscription(w http.ResponseWriter, r *http.Request) {
	tenantID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || tenantID == uuid.Nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_TENANT_ID", "Format tenant id harus berupa UUID valid.")
		return
	}
	var req updateTenantSubscriptionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	var periodEnd *time.Time
	if req.CurrentPeriodEnd != nil && strings.TrimSpace(*req.CurrentPeriodEnd) != "" {
		raw := strings.TrimSpace(*req.CurrentPeriodEnd)
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			t, err = time.Parse("2006-01-02", raw)
			if err != nil {
				writeError(w, r, http.StatusBadRequest, "INVALID_DATE", "Format current_period_end harus RFC3339 atau YYYY-MM-DD.")
				return
			}
		}
		u := t.UTC()
		periodEnd = &u
	}
	sub, err := h.uc.UpdateTenantSubscription(r.Context(), usecase.UpdateTenantSubscriptionInput{
		TenantID:         tenantID,
		PlanCode:         entity.PlanCode(req.PlanCode),
		Status:           entity.SubscriptionStatus(req.Status),
		CurrentPeriodEnd: periodEnd,
	})
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, sub)
}

type setCustomDomainRequest struct {
	CustomDomain string `json:"custom_domain"`
	Domain       string `json:"domain"`
	VerifyToken  string `json:"verify_token"`
}

func (h *Handler) SetCustomDomain(w http.ResponseWriter, r *http.Request) {
	var req setCustomDomainRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	rawDomain := strings.TrimSpace(req.CustomDomain)
	if rawDomain == "" {
		rawDomain = strings.TrimSpace(req.Domain)
	}
	profile, err := h.uc.SetCustomDomain(r.Context(), rawDomain, req.VerifyToken)
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, profile)
}

func (h *Handler) VerifyCustomDomain(w http.ResponseWriter, r *http.Request) {
	profile, err := h.uc.VerifyCustomDomain(r.Context())
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, profile)
}

func (h *Handler) RemoveCustomDomain(w http.ResponseWriter, r *http.Request) {
	profile, err := h.uc.RemoveCustomDomain(r.Context())
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, profile)
}

func (h *Handler) CheckPublicDomain(w http.ResponseWriter, r *http.Request) {
	rawDomain := strings.TrimSpace(r.URL.Query().Get("domain"))
	if rawDomain == "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_CUSTOM_DOMAIN", "Parameter query domain wajib diisi.")
		return
	}
	identity, err := h.uc.GetPublicIdentityByDomain(r.Context(), rawDomain)
	if err != nil {
		h.handleDomainError(w, r, err)
		return
	}
	writeSuccess(w, r, http.StatusOK, map[string]any{
		"verified": true,
		"tenant":   identity,
	})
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
	case errors.Is(err, domain.ErrInvalidTenantStatus):
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_TENANT_STATUS", "Status tenant harus ACTIVE atau SUSPENDED.")
	case errors.Is(err, domain.ErrMissingTenantID), errors.Is(err, domain.ErrMissingUserID):
		writeError(w, r, http.StatusUnauthorized, "MISSING_CONTEXT", "Konteks tenant atau user tidak lengkap.")
	case errors.Is(err, domain.ErrDemoModeDisabled):
		writeError(w, r, http.StatusNotFound, "DEMO_MODE_DISABLED", "Mode demo tidak aktif pada lingkungan ini.")
	case errors.Is(err, domain.ErrInvalidDemoPersona):
		writeError(w, r, http.StatusBadRequest, "INVALID_DEMO_PERSONA", "Persona demo harus salah satu dari SUPER_ADMIN, ADMIN_LTMNU, OWNER, TREASURER, AUDITOR, atau STAFF.")
	case errors.Is(err, domain.ErrInvalidTargetPlan):
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_TARGET_PLAN", "Paket tujuan upgrade harus PRO atau ENTERPRISE.")
	case errors.Is(err, domain.ErrPlanUpgradeRequired):
		writeError(w, r, http.StatusForbidden, "PLAN_UPGRADE_REQUIRED", err.Error())
	case errors.Is(err, domain.ErrMemberQuotaExceeded):
		writeError(w, r, http.StatusForbidden, "MEMBER_QUOTA_EXCEEDED", err.Error())
	case errors.Is(err, domain.ErrInvalidPlanCode), errors.Is(err, domain.ErrInvalidSubscriptionStatus), errors.Is(err, domain.ErrInvalidReviewAction):
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_BILLING_INPUT", err.Error())
	case errors.Is(err, domain.ErrUpgradeRequestNotFound):
		writeError(w, r, http.StatusNotFound, "UPGRADE_REQUEST_NOT_FOUND", "Pengajuan upgrade paket tidak ditemukan.")
	case errors.Is(err, domain.ErrUpgradeAlreadyReviewed):
		writeError(w, r, http.StatusConflict, "UPGRADE_ALREADY_REVIEWED", "Pengajuan upgrade paket ini sudah diproses sebelumnya.")
	case errors.Is(err, domain.ErrInvalidCustomDomain):
		writeError(w, r, http.StatusBadRequest, "INVALID_CUSTOM_DOMAIN", err.Error())
	case errors.Is(err, domain.ErrCustomDomainNotConfigured):
		writeError(w, r, http.StatusUnprocessableEntity, "CUSTOM_DOMAIN_NOT_CONFIGURED", "Custom domain belum dikonfigurasi untuk masjid ini.")
	case errors.Is(err, domain.ErrDNSVerificationFailed):
		writeError(w, r, http.StatusUnprocessableEntity, "DNS_VERIFICATION_FAILED", err.Error())
	case errors.Is(err, domain.ErrDomainNotVerified):
		writeError(w, r, http.StatusNotFound, "DOMAIN_NOT_VERIFIED", "Domain tidak terdaftar atau belum terverifikasi.")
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
