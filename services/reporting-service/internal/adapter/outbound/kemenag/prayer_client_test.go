package kemenag_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/kemenag"
	"github.com/masjidfin/backend/services/reporting-service/internal/domain/islamic"
)

func TestPrayerClientTier1SIHATAndCacheHit(t *testing.T) {
	var sihatCalls atomic.Int32
	var gotAuth, gotWilayah, gotTanggal string

	sihatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sihatCalls.Add(1)
		gotAuth = r.Header.Get("Authorization")
		gotWilayah = r.URL.Query().Get("wilayah")
		gotTanggal = r.URL.Query().Get("tanggal")

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"wilayah": "Kota Tangerang",
				"imsak":   "04:12",
				"subuh":   "04:22",
				"terbit":  "05:40",
				"dhuha":   "06:08",
				"dzuhur":  "11:55",
				"ashar":   "15:20",
				"maghrib": "18:08",
				"isya":    "19:23",
			},
		})
	}))
	defer sihatSrv.Close()

	client := kemenag.NewPrayerClient(kemenag.Config{
		SIHATAPIURL:       sihatSrv.URL,
		SIHATAPIToken:     "secret-sihat-token",
		MyQuranAPIURL:     "http://127.0.0.1:1",
		DefaultWilayahBPS: "3671",
		CacheTTL:          24 * time.Hour,
		HTTPTimeout:       3 * time.Second,
	})

	loc := time.FixedZone("Asia/Jakarta", 7*3600)
	date := time.Date(2026, 12, 19, 8, 0, 0, 0, loc)
	q := kemenag.PrayerQuery{
		Date:             date,
		Latitude:         -6.178306,
		Longitude:        106.631889,
		Location:         loc,
		CoordinateSource: "TAKMIR_DIGITAL_API",
	}

	// First call hits Tier 1 SIHAT
	pt1 := client.GetPrayerTimes(context.Background(), q)
	if pt1.ScheduleSource != islamic.ScheduleSourceSIHATOfficial {
		t.Fatalf("ScheduleSource = %q, want %q", pt1.ScheduleSource, islamic.ScheduleSourceSIHATOfficial)
	}
	if gotAuth != "Bearer secret-sihat-token" || gotWilayah != "3671" || gotTanggal != "2026-12-19" {
		t.Fatalf("unexpected SIHAT request: auth=%q wilayah=%q tanggal=%q", gotAuth, gotWilayah, gotTanggal)
	}
	if pt1.Subuh != "04:22" || pt1.Dhuha != "06:08" || pt1.Maghrib != "18:08" || pt1.RegionName != "Kota Tangerang" {
		t.Fatalf("unexpected prayer times: %+v", pt1)
	}
	if sihatCalls.Load() != 1 {
		t.Fatalf("expected 1 SIHAT call, got %d", sihatCalls.Load())
	}

	// Second call for same (wilayah, date) must hit cache (no extra HTTP call)
	pt2 := client.GetPrayerTimes(context.Background(), q)
	if pt2.ScheduleSource != islamic.ScheduleSourceSIHATOfficial || pt2.Subuh != "04:22" {
		t.Fatalf("cached result mismatch: %+v", pt2)
	}
	if sihatCalls.Load() != 1 {
		t.Fatalf("expected cache hit with still 1 SIHAT call, got %d", sihatCalls.Load())
	}
}

func TestPrayerClientTier2BimasIslamFallback(t *testing.T) {
	var lookupCalls, scheduleCalls atomic.Int32

	myQuranSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/sholat/kabkota/cari/") {
			lookupCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": true,
				"data": []map[string]any{
					{"id": "kab-tng", "lokasi": "KAB. TANGERANG"},
					{"id": "kota-tng-1108", "lokasi": "KOTA TANGERANG"},
				},
			})
			return
		}
		if r.URL.Path == "/sholat/jadwal/kota-tng-1108/2026-12-19" {
			scheduleCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": true,
				"data": map[string]any{
					"id":     "kota-tng-1108",
					"kabko":  "KOTA TANGERANG",
					"lokasi": "KOTA TANGERANG",
					"jadwal": map[string]any{
						"2026-12-19": map[string]any{
							"imsak":   "04:11",
							"subuh":   "04:21",
							"terbit":  "05:39",
							"dhuha":   "06:07",
							"dzuhur":  "11:54",
							"ashar":   "15:19",
							"maghrib": "18:07",
							"isya":    "19:22",
						},
					},
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer myQuranSrv.Close()

	// Case A: Empty SIHAT token -> goes straight to Tier 2 with auto-lookup
	clientNoToken := kemenag.NewPrayerClient(kemenag.Config{
		SIHATAPIURL:       "http://127.0.0.1:1",
		SIHATAPIToken:     "",
		MyQuranAPIURL:     myQuranSrv.URL,
		DefaultWilayahBPS: "3671",
	})
	loc := time.FixedZone("Asia/Jakarta", 7*3600)
	date := time.Date(2026, 12, 19, 8, 0, 0, 0, loc)
	pt := clientNoToken.GetPrayerTimes(context.Background(), kemenag.PrayerQuery{
		Date:      date,
		Latitude:  -6.178306,
		Longitude: 106.631889,
		Location:  loc,
	})
	if pt.ScheduleSource != islamic.ScheduleSourceBimasIslam || pt.Subuh != "04:21" || pt.Dhuha != "06:07" || pt.RegionName != "KOTA TANGERANG" {
		t.Fatalf("Tier 2 empty token mismatch: %+v", pt)
	}
	if lookupCalls.Load() != 1 || scheduleCalls.Load() != 1 {
		t.Fatalf("expected 1 lookup & 1 schedule call, got lookup=%d schedule=%d", lookupCalls.Load(), scheduleCalls.Load())
	}

	// Case B: SIHAT returns 503 -> falls back cleanly to Tier 2
	sihat503 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer sihat503.Close()

	client503 := kemenag.NewPrayerClient(kemenag.Config{
		SIHATAPIURL:       sihat503.URL,
		SIHATAPIToken:     "some-token",
		MyQuranAPIURL:     myQuranSrv.URL,
		DefaultWilayahBPS: "3671",
		DefaultCityID:     "kota-tng-1108",
	})
	pt503 := client503.GetPrayerTimes(context.Background(), kemenag.PrayerQuery{
		Date:      date,
		Latitude:  -6.178306,
		Longitude: 106.631889,
		Location:  loc,
	})
	if pt503.ScheduleSource != islamic.ScheduleSourceBimasIslam || pt503.Subuh != "04:21" {
		t.Fatalf("Tier 2 on SIHAT 503 mismatch: %+v", pt503)
	}
}

func TestPrayerClientTier3OfflineLocalHisabFallback(t *testing.T) {
	// Both Tier 1 and Tier 2 return 503 / unreachable
	downSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer downSrv.Close()

	client := kemenag.NewPrayerClient(kemenag.Config{
		SIHATAPIURL:       downSrv.URL,
		SIHATAPIToken:     "some-token",
		MyQuranAPIURL:     downSrv.URL,
		DefaultWilayahBPS: "3671",
		DefaultCityID:     "kota-tng-1108",
		HTTPTimeout:       1 * time.Second,
	})

	loc := time.FixedZone("Asia/Jakarta", 7*3600)
	date := time.Date(2026, 12, 19, 8, 0, 0, 0, loc)
	pt := client.GetPrayerTimes(context.Background(), kemenag.PrayerQuery{
		Date:             date,
		Latitude:         -6.178306,
		Longitude:        106.631889,
		Location:         loc,
		CoordinateSource: "TAKMIR_DIGITAL_API",
	})
	if pt.ScheduleSource != islamic.ScheduleSourceHisabLocal {
		t.Fatalf("ScheduleSource = %q, want %q", pt.ScheduleSource, islamic.ScheduleSourceHisabLocal)
	}
	if pt.Subuh == "" || pt.Dhuha == "" || pt.Dzuhur == "" || pt.Ashar == "" || pt.Maghrib == "" || pt.Isya == "" {
		t.Fatalf("expected all local hisab prayer times populated, got %+v", pt)
	}
	if pt.Method != "KEMENAG_RI" || pt.RegionName != "Kota Tangerang" {
		t.Fatalf("unexpected fallback metadata: %+v", pt)
	}
}
