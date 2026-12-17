package http

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/telemetry"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/domain/entity"
)

type Handler struct {
	repo *postgres.AuditRepository
	log  *slog.Logger
}

func NewHandler(repo *postgres.AuditRepository, log *slog.Logger) *Handler {
	if log == nil {
		log = slog.Default()
	}
	return &Handler{repo: repo, log: log}
}

func (h *Handler) Router(authMiddleware func(http.Handler) http.Handler, readinessChecks ...telemetry.ReadinessCheck) http.Handler {
	r := chi.NewRouter()
	r.Use(telemetry.HTTPMetricsMiddleware("audit-notif-service"))
	r.Use(telemetry.HTTPMiddleware("audit-notif-service"))

	r.Handle("/metrics", telemetry.MetricsHandler())
	r.Get("/healthz", telemetry.HealthzHandler("audit-notif-service"))
	r.Get("/readyz", telemetry.ReadyzHandler("audit-notif-service", readinessChecks...))
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, r, http.StatusOK, map[string]any{"success": true, "data": map[string]string{"status": "ok"}})
	})

	r.Route("/api/v1/audit", func(r chi.Router) {
		if authMiddleware != nil {
			r.Use(authMiddleware)
		}
		r.Get("/logs", h.ListLogs)
	})
	return r
}

func (h *Handler) ListLogs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	logs, err := h.repo.ListAuditLogs(r.Context(), limit, offset)
	if err != nil {
		logger.FromContext(r.Context(), h.log).Error("list audit logs error", slog.String("error", err.Error()))
		writeJSON(w, r, http.StatusInternalServerError, map[string]any{
			"success": false,
			"error":   map[string]any{"code": "INTERNAL_ERROR", "message": "Gagal memuat audit logs."},
		})
		return
	}
	if logs == nil {
		logs = []entity.AuditLog{}
	}
	reqID, _ := tenantctx.RequestID(r.Context())
	writeJSON(w, r, http.StatusOK, map[string]any{
		"success": true,
		"data":    logs,
		"meta":    map[string]any{"request_id": reqID},
	})
}

func writeJSON(w http.ResponseWriter, _ *http.Request, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
