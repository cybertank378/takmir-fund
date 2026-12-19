package http

import (
	"context"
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
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/cache"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/exporter"
	grpcoutbound "github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/grpc"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/kemenag"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/takmir"
	"github.com/masjidfin/backend/services/reporting-service/internal/domain/entity"
	"github.com/masjidfin/backend/services/reporting-service/internal/domain/islamic"
)

// ReportStore abstracts reporting_db read queries & async job persistence for testability.
type ReportStore interface {
	GetFundBalances(ctx context.Context) ([]entity.FundBalance, error)
	GetWeeklyFridayReport(ctx context.Context, startDate, endDate time.Time) (*entity.WeeklyFridayReport, error)
	GetRamadanDailyReport(ctx context.Context, date time.Time, hijri islamic.HijriDate) (*entity.RamadanDailyReport, error)
	GetFinancialPosition(ctx context.Context) (*entity.ISAK35FinancialPosition, error)
	GetComprehensiveIncome(ctx context.Context, startDate, endDate time.Time) (*entity.ISAK35ComprehensiveIncome, error)
	CreateReportJob(ctx context.Context, job entity.ReportJob) (*entity.ReportJob, error)
	ListReportJobs(ctx context.Context, limit int) ([]entity.ReportJob, error)
	GetReportJob(ctx context.Context, id uuid.UUID) (*entity.ReportJob, error)
}

// TenantLookup resolves a mosque slug to its tenant UUID and public transparency flag.
type TenantLookup interface {
	GetTenantBySlug(ctx context.Context, slug string) (grpcoutbound.PublicTenantInfo, error)
}

type Handler struct {
	repo         ReportStore
	tvCache      *cache.TVSummaryCache
	tenantClient TenantLookup
	mosqueClient takmir.MosqueLocationProvider
	prayerClient kemenag.PrayerScheduleProvider
	log          *slog.Logger
}

func NewHandler(
	repo ReportStore,
	tvCache *cache.TVSummaryCache,
	tenantClient TenantLookup,
	log *slog.Logger,
) *Handler {
	if log == nil {
		log = slog.Default()
	}
	return &Handler{repo: repo, tvCache: tvCache, tenantClient: tenantClient, log: log}
}

// WithMosqueClient attaches a TakmirDigital MosqueLocationProvider for lat/lng prayer time calculation.
func (h *Handler) WithMosqueClient(mc takmir.MosqueLocationProvider) *Handler {
	h.mosqueClient = mc
	return h
}

// WithPrayerClient attaches a 3-Tier Kemenag RI PrayerScheduleProvider (SIHAT -> Bimas Islam -> Local Hisab).
func (h *Handler) WithPrayerClient(pc kemenag.PrayerScheduleProvider) *Handler {
	h.prayerClient = pc
	return h
}

func (h *Handler) Router(authMiddleware func(http.Handler) http.Handler, readinessChecks ...telemetry.ReadinessCheck) http.Handler {
	r := chi.NewRouter()
	r.Use(telemetry.HTTPMetricsMiddleware("reporting-service"))
	r.Use(telemetry.HTTPMiddleware("reporting-service"))

	r.Handle("/metrics", telemetry.MetricsHandler())
	r.Get("/healthz", telemetry.HealthzHandler("reporting-service"))
	r.Get("/readyz", telemetry.ReadyzHandler("reporting-service", readinessChecks...))
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		writeSuccess(w, r, http.StatusOK, map[string]string{"status": "ok"})
	})

	r.Route("/api/v1/reports", func(r chi.Router) {
		if authMiddleware != nil {
			r.Use(authMiddleware)
		}
		r.Get("/weekly-friday", h.WeeklyFriday)
		r.Get("/ramadan-daily", h.RamadanDaily)
		r.Get("/isak35/financial-position", h.FinancialPosition)
		r.Get("/isak35/comprehensive-income", h.ComprehensiveIncome)
		r.Post("/jobs", h.CreateReportJob)
		r.Post("/request", h.CreateReportJob)
		r.Get("/jobs", h.ListReportJobs)
		r.Get("/jobs/{id}", h.GetReportJob)
		r.Get("/status/{id}", h.GetReportJob)
	})

	// Public Mosque TV Display (cached in Redis) & standalone Kemenag RI prayer schedule.
	r.Get("/api/v1/public/{slug}/tv-summary", h.PublicTVSummary)
	r.Get("/api/v1/public/prayer-times", h.PublicPrayerTimes)

	return r
}

func (h *Handler) WeeklyFriday(w http.ResponseWriter, r *http.Request) {
	startDate, endDate := parseDateRange(r, 7)
	rep, err := h.repo.GetWeeklyFridayReport(r.Context(), startDate, endDate)
	if err != nil {
		logger.FromContext(r.Context(), h.log).Error("weekly friday report error", slog.String("error", err.Error()))
		writeError(w, r, http.StatusInternalServerError, "REPORT_ERROR", "Gagal menyusun laporan Jumat.")
		return
	}

	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format"))) {
	case "xlsx", "excel":
		data, err := exporter.ExportWeeklyExcel(exporter.DefaultReportHeader, rep)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "EXPORT_ERROR", "Gagal membuat file Excel.")
			return
		}
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="laporan-jumat.xlsx"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	case "pdf":
		data, err := exporter.ExportWeeklyPDF(exporter.DefaultReportHeader, rep)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "EXPORT_ERROR", "Gagal membuat file PDF.")
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="laporan-jumat.pdf"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}

	writeSuccess(w, r, http.StatusOK, rep)
}

func (h *Handler) FinancialPosition(w http.ResponseWriter, r *http.Request) {
	pos, err := h.repo.GetFinancialPosition(r.Context())
	if err != nil {
		logger.FromContext(r.Context(), h.log).Error("financial position report error", slog.String("error", err.Error()))
		writeError(w, r, http.StatusInternalServerError, "REPORT_ERROR", "Gagal menyusun Neraca ISAK 35.")
		return
	}
	writeSuccess(w, r, http.StatusOK, pos)
}

func (h *Handler) ComprehensiveIncome(w http.ResponseWriter, r *http.Request) {
	startDate, endDate := parseDateRange(r, 30)
	rep, err := h.repo.GetComprehensiveIncome(r.Context(), startDate, endDate)
	if err != nil {
		logger.FromContext(r.Context(), h.log).Error("comprehensive income report error", slog.String("error", err.Error()))
		writeError(w, r, http.StatusInternalServerError, "REPORT_ERROR", "Gagal menyusun Laporan Aktivitas ISAK 35.")
		return
	}
	writeSuccess(w, r, http.StatusOK, rep)
}

type createReportJobRequest struct {
	JobType      string          `json:"job_type"`
	OutputFormat string          `json:"output_format"`
	Parameters   json.RawMessage `json:"parameters"`
}

func (h *Handler) CreateReportJob(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := tenantctx.TenantID(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "MISSING_TENANT", "Konteks tenant tidak ditemukan.")
		return
	}
	userID, ok := tenantctx.UserID(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "MISSING_USER", "Konteks user tidak ditemukan.")
		return
	}

	var req createReportJobRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "Format JSON tidak valid.")
		return
	}
	jobType := strings.ToUpper(strings.TrimSpace(req.JobType))
	if jobType == "" {
		jobType = "FINANCIAL_STATEMENT"
	}
	outFmt := strings.ToUpper(strings.TrimSpace(req.OutputFormat))
	if outFmt == "" {
		outFmt = "PDF"
	}

	job, err := h.repo.CreateReportJob(r.Context(), entity.ReportJob{
		TenantID:     tenantID,
		JobType:      jobType,
		OutputFormat: outFmt,
		RequestedBy:  userID,
		Parameters:   req.Parameters,
	})
	if err != nil {
		logger.FromContext(r.Context(), h.log).Error("create report job error", slog.String("error", err.Error()))
		writeError(w, r, http.StatusUnprocessableEntity, "JOB_ERROR", "Gagal membuat permintaan laporan asinkron.")
		return
	}
	writeSuccess(w, r, http.StatusAccepted, map[string]any{
		"job_id": job.ID,
		"job":    job,
	})
}

func (h *Handler) ListReportJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := h.repo.ListReportJobs(r.Context(), 20)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "REPORT_ERROR", "Gagal memuat daftar job laporan.")
		return
	}
	if jobs == nil {
		jobs = []entity.ReportJob{}
	}
	writeSuccess(w, r, http.StatusOK, jobs)
}

func (h *Handler) GetReportJob(w http.ResponseWriter, r *http.Request) {
	jobID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_UUID", "ID job tidak valid.")
		return
	}
	job, err := h.repo.GetReportJob(r.Context(), jobID)
	if err != nil {
		if errors.Is(err, postgres.ErrReportJobNotFound) {
			writeError(w, r, http.StatusNotFound, "JOB_NOT_FOUND", "Job laporan tidak ditemukan.")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "REPORT_ERROR", "Gagal mengambil status job laporan.")
		return
	}
	writeSuccess(w, r, http.StatusOK, job)
}

func (h *Handler) RamadanDaily(w http.ResponseWriter, r *http.Request) {
	loc := loadTimezoneLocation(r.URL.Query().Get("timezone"))
	targetDate := time.Now().In(loc)
	if raw := strings.TrimSpace(r.URL.Query().Get("date")); raw != "" {
		if parsed, err := time.ParseInLocation("2006-01-02", raw, loc); err == nil {
			targetDate = parsed
		}
	}
	hijriOffset := parseHijriOffset(r.URL.Query().Get("hijri_offset"))
	hijri := islamic.GregorianToHijri(targetDate, hijriOffset)

	rep, err := h.repo.GetRamadanDailyReport(r.Context(), targetDate, hijri)
	if err != nil {
		logger.FromContext(r.Context(), h.log).Error("ramadan daily report error", slog.String("error", err.Error()))
		writeError(w, r, http.StatusInternalServerError, "REPORT_ERROR", "Gagal menyusun laporan harian Ramadan.")
		return
	}
	writeSuccess(w, r, http.StatusOK, rep)
}

func (h *Handler) PublicTVSummary(w http.ResponseWriter, r *http.Request) {
	if h.tenantClient == nil {
		writeError(w, r, http.StatusServiceUnavailable, "TENANT_UNAVAILABLE", "Layanan tenant tidak tersedia.")
		return
	}
	slug := chi.URLParam(r, "slug")
	info, err := h.tenantClient.GetTenantBySlug(r.Context(), slug)
	if err != nil {
		if errors.Is(err, grpcoutbound.ErrTenantNotFound) {
			writeError(w, r, http.StatusNotFound, "TENANT_NOT_FOUND", "Masjid tidak ditemukan.")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "TENANT_ERROR", "Gagal mengambil data masjid.")
		return
	}
	if !info.PublicTransparencyEnabled {
		writeError(w, r, http.StatusForbidden, "TRANSPARENCY_DISABLED", "Transparansi publik dinonaktifkan oleh pengurus masjid.")
		return
	}

	customDateRaw := strings.TrimSpace(r.URL.Query().Get("date"))
	hijriOffsetRaw := strings.TrimSpace(r.URL.Query().Get("hijri_offset"))
	useCache := customDateRaw == "" && hijriOffsetRaw == ""

	if useCache && h.tvCache != nil {
		if cached, ok := h.tvCache.Get(r.Context(), info.TenantID); ok {
			w.Header().Set("X-Cache", "HIT")
			writeSuccess(w, r, http.StatusOK, cached)
			return
		}
	}

	// 1. Resolve mosque GPS coordinates (latitude/longitude) from TakmirDigital /api/mosques/*
	mosqueLoc := takmir.MosqueLocation{
		Latitude:         takmir.DefaultLatitude,
		Longitude:        takmir.DefaultLongitude,
		Timezone:         takmir.DefaultTimezone,
		CoordinateSource: "DEFAULT_FALLBACK",
	}
	if h.mosqueClient != nil {
		mosqueLoc = h.mosqueClient.GetMosqueLocation(r.Context(), info.TenantID, info.Slug)
	}

	tzLoc := loadTimezoneLocation(mosqueLoc.Timezone)
	nowLocal := time.Now().In(tzLoc)
	if customDateRaw != "" {
		if parsed, err := time.ParseInLocation("2006-01-02", customDateRaw, tzLoc); err == nil {
			nowLocal = parsed
		}
	}

	// 2. Calculate Islamic Hijri date (with Islamic month name) & 5-daily prayer times (3-Tier Kemenag RI)
	hijri := islamic.GregorianToHijri(nowLocal, parseHijriOffset(hijriOffsetRaw))
	prayers := h.resolvePrayerTimes(r.Context(), nowLocal, mosqueLoc, tzLoc)
	friStart, friEnd, isFriday := islamic.WeeklyFridayWindow(nowLocal)

	// 3. Query fund balances & weekly Friday financial report (RLS-scoped to tenant)
	tenantCtx := tenantctx.WithTenantID(r.Context(), info.TenantID)
	funds, err := h.repo.GetFundBalances(tenantCtx)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "REPORT_ERROR", "Gagal mengambil saldo masjid.")
		return
	}
	if funds == nil {
		funds = []entity.FundBalance{}
	}

	weeklyFriday, err := h.repo.GetWeeklyFridayReport(tenantCtx, friStart, friEnd)
	if err != nil {
		logger.FromContext(r.Context(), h.log).Warn("tv summary weekly friday report failed", slog.String("error", err.Error()))
	}

	// 4. During Ramadan, automatically include today's daily financial report for TV Display
	var ramadanDaily *entity.RamadanDailyReport
	displayMode := "STANDARD_WEEKLY"
	if isFriday {
		displayMode = "FRIDAY_WEEKLY"
	}
	if hijri.IsRamadan {
		displayMode = "RAMADAN_DAILY"
		if daily, err := h.repo.GetRamadanDailyReport(tenantCtx, nowLocal, hijri); err == nil {
			ramadanDaily = daily
		} else {
			logger.FromContext(r.Context(), h.log).Warn("tv summary ramadan daily report failed", slog.String("error", err.Error()))
		}
	}

	summary := entity.TVSummary{
		Slug:               info.Slug,
		MosqueName:         mosqueLoc.Name,
		MosqueAddress:      mosqueLoc.Address,
		UpdatedAt:          time.Now().UTC(),
		GregorianDate:      nowLocal.Format("2006-01-02"),
		DayNameID:          islamic.IndonesianDayName(nowLocal),
		IsFriday:           isFriday,
		DisplayMode:        displayMode,
		HijriDate:          hijri,
		PrayerTimes:        prayers,
		Funds:              funds,
		WeeklyFridayReport: weeklyFriday,
		RamadanDailyReport: ramadanDaily,
	}
	for _, f := range funds {
		if f.RestrictionType == "RESTRICTED" {
			summary.TotalRestricted += f.Balance
		} else {
			summary.TotalUnrestricted += f.Balance
		}
		summary.TotalBalance += f.Balance
	}

	if useCache && h.tvCache != nil {
		h.tvCache.Set(r.Context(), info.TenantID, summary)
	}
	w.Header().Set("X-Cache", "MISS")
	writeSuccess(w, r, http.StatusOK, summary)
}

// PublicPrayerTimes serves standalone Kemenag RI prayer times + Hijri date for takmir-financial & public widgets.
// Supports optional query parameters: ?slug=<slug>&date=YYYY-MM-DD&hijri_offset=0
func (h *Handler) PublicPrayerTimes(w http.ResponseWriter, r *http.Request) {
	mosqueLoc := takmir.MosqueLocation{
		Latitude:         takmir.DefaultLatitude,
		Longitude:        takmir.DefaultLongitude,
		Timezone:         takmir.DefaultTimezone,
		CoordinateSource: "DEFAULT_FALLBACK",
	}

	if slug := strings.TrimSpace(r.URL.Query().Get("slug")); slug != "" && h.tenantClient != nil {
		if info, err := h.tenantClient.GetTenantBySlug(r.Context(), slug); err == nil && h.mosqueClient != nil {
			mosqueLoc = h.mosqueClient.GetMosqueLocation(r.Context(), info.TenantID, info.Slug)
		}
	}

	tzLoc := loadTimezoneLocation(mosqueLoc.Timezone)
	nowLocal := time.Now().In(tzLoc)
	if customDateRaw := strings.TrimSpace(r.URL.Query().Get("date")); customDateRaw != "" {
		if parsed, err := time.ParseInLocation("2006-01-02", customDateRaw, tzLoc); err == nil {
			nowLocal = parsed
		}
	}

	hijri := islamic.GregorianToHijri(nowLocal, parseHijriOffset(r.URL.Query().Get("hijri_offset")))
	prayers := h.resolvePrayerTimes(r.Context(), nowLocal, mosqueLoc, tzLoc)

	writeSuccess(w, r, http.StatusOK, map[string]any{
		"gregorian_date": nowLocal.Format("2006-01-02"),
		"day_name_id":    islamic.IndonesianDayName(nowLocal),
		"hijri_date":     hijri,
		"prayer_times":   prayers,
	})
}

func (h *Handler) resolvePrayerTimes(
	ctx context.Context,
	nowLocal time.Time,
	mosqueLoc takmir.MosqueLocation,
	tzLoc *time.Location,
) islamic.PrayerTimes {
	if h.prayerClient != nil {
		return h.prayerClient.GetPrayerTimes(ctx, kemenag.PrayerQuery{
			Date:             nowLocal,
			Latitude:         mosqueLoc.Latitude,
			Longitude:        mosqueLoc.Longitude,
			Location:         tzLoc,
			CoordinateSource: mosqueLoc.CoordinateSource,
		})
	}
	return islamic.CalculatePrayerTimes(nowLocal, mosqueLoc.Latitude, mosqueLoc.Longitude, tzLoc, mosqueLoc.CoordinateSource)
}

func loadTimezoneLocation(tz string) *time.Location {
	tz = strings.TrimSpace(tz)
	if tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	switch tz {
	case "Asia/Makassar", "WITA":
		return time.FixedZone("Asia/Makassar", 8*3600)
	case "Asia/Jayapura", "WIT":
		return time.FixedZone("Asia/Jayapura", 9*3600)
	default:
		return time.FixedZone("Asia/Jakarta", 7*3600)
	}
}

func parseHijriOffset(raw string) int {
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0
	}
	if n < -2 {
		return -2
	}
	if n > 2 {
		return 2
	}
	return n
}

func parseDateRange(r *http.Request, defaultDays int) (time.Time, time.Time) {
	end := time.Now().UTC()
	start := end.AddDate(0, 0, -defaultDays)
	if raw := strings.TrimSpace(r.URL.Query().Get("start_date")); raw != "" {
		if t, err := time.Parse("2006-01-02", raw); err == nil {
			start = t
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("end_date")); raw != "" {
		if t, err := time.Parse("2006-01-02", raw); err == nil {
			end = t
		}
	}
	return start, end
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
