package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	httpadapter "github.com/masjidfin/backend/services/reporting-service/internal/adapter/inbound/http"
	grpcoutbound "github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/grpc"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/kemenag"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/takmir"
	"github.com/masjidfin/backend/services/reporting-service/internal/domain/entity"
	"github.com/masjidfin/backend/services/reporting-service/internal/domain/islamic"
)

type stubReportStore struct {
	funds  []entity.FundBalance
	weekly *entity.WeeklyFridayReport
	daily  *entity.RamadanDailyReport
}

func (s *stubReportStore) GetFundBalances(context.Context) ([]entity.FundBalance, error) {
	return s.funds, nil
}
func (s *stubReportStore) GetWeeklyFridayReport(_ context.Context, startDate, endDate time.Time) (*entity.WeeklyFridayReport, error) {
	cp := *s.weekly
	cp.StartDate = startDate.Format("2006-01-02")
	cp.EndDate = endDate.Format("2006-01-02")
	return &cp, nil
}
func (s *stubReportStore) GetRamadanDailyReport(_ context.Context, date time.Time, hijri islamic.HijriDate) (*entity.RamadanDailyReport, error) {
	cp := *s.daily
	cp.Date = date.Format("2006-01-02")
	cp.HijriDate = hijri.Formatted
	cp.RamadanDay = hijri.RamadanDay
	return &cp, nil
}
func (s *stubReportStore) GetFinancialPosition(context.Context) (*entity.ISAK35FinancialPosition, error) {
	return &entity.ISAK35FinancialPosition{}, nil
}
func (s *stubReportStore) GetComprehensiveIncome(context.Context, time.Time, time.Time) (*entity.ISAK35ComprehensiveIncome, error) {
	return &entity.ISAK35ComprehensiveIncome{}, nil
}
func (s *stubReportStore) CreateReportJob(_ context.Context, job entity.ReportJob) (*entity.ReportJob, error) {
	job.ID = uuid.Must(uuid.NewV7())
	return &job, nil
}
func (s *stubReportStore) ListReportJobs(context.Context, int) ([]entity.ReportJob, error) {
	return []entity.ReportJob{}, nil
}
func (s *stubReportStore) GetReportJob(context.Context, uuid.UUID) (*entity.ReportJob, error) {
	return &entity.ReportJob{}, nil
}

type stubTenantLookup struct {
	tenants map[string]grpcoutbound.PublicTenantInfo
}

func (s *stubTenantLookup) GetTenantBySlug(_ context.Context, slug string) (grpcoutbound.PublicTenantInfo, error) {
	if t, ok := s.tenants[slug]; ok {
		return t, nil
	}
	return grpcoutbound.PublicTenantInfo{}, grpcoutbound.ErrTenantNotFound
}

type stubMosqueClient struct {
	loc takmir.MosqueLocation
}

func (s stubMosqueClient) GetMosqueLocation(context.Context, uuid.UUID, string) takmir.MosqueLocation {
	return s.loc
}

func TestPublicTVSummaryFridayAndRamadanModes(t *testing.T) {
	tid := uuid.Must(uuid.NewV7())
	store := &stubReportStore{
		funds: []entity.FundBalance{
			{FundID: uuid.Must(uuid.NewV7()), FundCode: "OPR", FundName: "Operasional", RestrictionType: "UNRESTRICTED", Balance: 5_000_000},
			{FundID: uuid.Must(uuid.NewV7()), FundCode: "ZKT", FundName: "Zakat", RestrictionType: "RESTRICTED", Balance: 3_500_000},
		},
		weekly: &entity.WeeklyFridayReport{
			TotalInflow:    1_200_000,
			TotalOutflow:   400_000,
			NetChange:      800_000,
			ClosingBalance: 8_500_000,
		},
		daily: &entity.RamadanDailyReport{
			OpeningBalance: 8_000_000,
			TodayInflow:    750_000,
			TodayOutflow:   250_000,
			TodayNetChange: 500_000,
			ClosingBalance: 8_500_000,
		},
	}
	tenants := &stubTenantLookup{
		tenants: map[string]grpcoutbound.PublicTenantInfo{
			"al-ikhlas": {TenantID: tid, Slug: "al-ikhlas", PublicTransparencyEnabled: true, Status: "ACTIVE"},
			"private":   {TenantID: tid, Slug: "private", PublicTransparencyEnabled: false, Status: "ACTIVE"},
		},
	}
	mosqueLoc := stubMosqueClient{
		loc: takmir.MosqueLocation{
			Name:             "Masjid Al-Ikhlas",
			Address:          "Kota Tangerang",
			Latitude:         -6.178306,
			Longitude:        106.631889,
			Timezone:         "Asia/Jakarta",
			CoordinateSource: "TAKMIR_DIGITAL_API",
		},
	}

	router := httpadapter.NewHandler(store, nil, tenants, nil).
		WithMosqueClient(mosqueLoc).
		Router(nil)

	// 1. Friday non-Ramadan (2026-12-18 = Jumat, Rajab 1448 H)
	recFri := httptest.NewRecorder()
	router.ServeHTTP(recFri, httptest.NewRequest(http.MethodGet, "/api/v1/public/al-ikhlas/tv-summary?date=2026-12-18", nil))
	if recFri.Code != http.StatusOK {
		t.Fatalf("Friday TV summary status = %d, body = %s", recFri.Code, recFri.Body.String())
	}
	var friResp struct {
		Success bool             `json:"success"`
		Data    entity.TVSummary `json:"data"`
	}
	if err := json.Unmarshal(recFri.Body.Bytes(), &friResp); err != nil {
		t.Fatalf("unmarshal Friday TV summary: %v", err)
	}
	d := friResp.Data
	if !d.IsFriday || d.DayNameID != "Jumat" || d.DisplayMode != "FRIDAY_WEEKLY" {
		t.Fatalf("expected FRIDAY_WEEKLY on 2026-12-18, got isFri=%v day=%q mode=%q", d.IsFriday, d.DayNameID, d.DisplayMode)
	}
	if d.HijriDate.MonthName == "" || d.HijriDate.IsRamadan {
		t.Fatalf("unexpected HijriDate on 2026-12-18: %+v", d.HijriDate)
	}
	if d.PrayerTimes.Subuh == "" || d.PrayerTimes.Dzuhur == "" || d.PrayerTimes.Ashar == "" || d.PrayerTimes.Maghrib == "" || d.PrayerTimes.Isya == "" {
		t.Fatalf("expected all 5 daily prayer times, got %+v", d.PrayerTimes)
	}
	if d.PrayerTimes.CoordinateSource != "TAKMIR_DIGITAL_API" {
		t.Fatalf("expected TAKMIR_DIGITAL_API coord source, got %q", d.PrayerTimes.CoordinateSource)
	}
	if d.WeeklyFridayReport == nil || d.WeeklyFridayReport.ClosingBalance != 8_500_000 {
		t.Fatalf("expected weekly_friday_report populated, got %+v", d.WeeklyFridayReport)
	}
	if d.RamadanDailyReport != nil {
		t.Fatalf("expected ramadan_daily_report nil outside Ramadan, got %+v", d.RamadanDailyReport)
	}

	// 2. Ramadan day (2026-02-25 = Ramadan 1447 H) -> MUST include ramadan_daily_report + weekly_friday_report
	recRam := httptest.NewRecorder()
	router.ServeHTTP(recRam, httptest.NewRequest(http.MethodGet, "/api/v1/public/al-ikhlas/tv-summary?date=2026-02-25", nil))
	if recRam.Code != http.StatusOK {
		t.Fatalf("Ramadan TV summary status = %d", recRam.Code)
	}
	var ramResp struct {
		Success bool             `json:"success"`
		Data    entity.TVSummary `json:"data"`
	}
	if err := json.Unmarshal(recRam.Body.Bytes(), &ramResp); err != nil {
		t.Fatalf("unmarshal Ramadan TV summary: %v", err)
	}
	rd := ramResp.Data
	if rd.DisplayMode != "RAMADAN_DAILY" || !rd.HijriDate.IsRamadan || rd.HijriDate.MonthName != "Ramadan" {
		t.Fatalf("expected RAMADAN_DAILY mode on 2026-02-25, got mode=%q hijri=%+v", rd.DisplayMode, rd.HijriDate)
	}
	if rd.RamadanDailyReport == nil || rd.RamadanDailyReport.TodayInflow != 750_000 || rd.RamadanDailyReport.RamadanDay <= 0 {
		t.Fatalf("expected ramadan_daily_report populated, got %+v", rd.RamadanDailyReport)
	}
	if rd.WeeklyFridayReport == nil {
		t.Fatal("expected weekly_friday_report also present during Ramadan")
	}

	// 3. Dedicated authenticated Ramadan daily endpoint
	recDaily := httptest.NewRecorder()
	router.ServeHTTP(recDaily, httptest.NewRequest(http.MethodGet, "/api/v1/reports/ramadan-daily?date=2026-02-25", nil))
	if recDaily.Code != http.StatusOK {
		t.Fatalf("ramadan-daily status = %d", recDaily.Code)
	}

	// 4. Transparency disabled -> 403, Unknown slug -> 404
	recPriv := httptest.NewRecorder()
	router.ServeHTTP(recPriv, httptest.NewRequest(http.MethodGet, "/api/v1/public/private/tv-summary", nil))
	if recPriv.Code != http.StatusForbidden {
		t.Fatalf("disabled transparency status = %d, want 403", recPriv.Code)
	}
	rec404 := httptest.NewRecorder()
	router.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v1/public/unknown/tv-summary", nil))
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("unknown slug status = %d, want 404", rec404.Code)
	}
}

type stubPrayerProvider struct {
	pt islamic.PrayerTimes
}

func (s stubPrayerProvider) GetPrayerTimes(_ context.Context, _ kemenag.PrayerQuery) islamic.PrayerTimes {
	return s.pt
}

func TestPublicPrayerTimesEndpoint(t *testing.T) {
	store := &stubReportStore{}
	provider := stubPrayerProvider{
		pt: islamic.PrayerTimes{
			Date:           "2026-12-19",
			Timezone:       "Asia/Jakarta",
			RegionName:     "Kota Tangerang",
			ScheduleSource: islamic.ScheduleSourceBimasIslam,
			Method:         "KEMENAG_RI",
			Imsak:          "04:11",
			Subuh:          "04:21",
			Terbit:         "05:39",
			Dhuha:          "06:07",
			Dzuhur:         "11:54",
			Ashar:          "15:19",
			Maghrib:        "18:07",
			Isya:           "19:22",
		},
	}

	router := httpadapter.NewHandler(store, nil, nil, nil).
		WithPrayerClient(provider).
		Router(nil)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/public/prayer-times?date=2026-12-19&hijri_offset=0", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/public/prayer-times status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			GregorianDate string              `json:"gregorian_date"`
			DayNameID     string              `json:"day_name_id"`
			HijriDate     islamic.HijriDate   `json:"hijri_date"`
			PrayerTimes   islamic.PrayerTimes `json:"prayer_times"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode prayer-times response: %v", err)
	}
	if !resp.Success || resp.Data.GregorianDate != "2026-12-19" || resp.Data.DayNameID != "Sabtu" ||
		resp.Data.PrayerTimes.ScheduleSource != islamic.ScheduleSourceBimasIslam || resp.Data.PrayerTimes.Dhuha != "06:07" {
		t.Fatalf("unexpected prayer-times payload: %+v", resp)
	}
}
