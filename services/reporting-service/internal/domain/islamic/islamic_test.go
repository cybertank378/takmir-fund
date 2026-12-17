package islamic_test

import (
	"strings"
	"testing"
	"time"

	"github.com/masjidfin/backend/services/reporting-service/internal/domain/islamic"
)

func TestGregorianToHijriAndRamadanDetection(t *testing.T) {
	// 2026-02-20 falls in Ramadan 1447 H
	ramadanDate := time.Date(2026, 2, 25, 10, 0, 0, 0, time.UTC)
	h := islamic.GregorianToHijri(ramadanDate, 0)
	if !h.IsRamadan || h.Month != 9 || h.MonthName != "Ramadan" || h.RamadanDay <= 0 {
		t.Fatalf("expected Ramadan 1447 H for 2026-02-25, got %+v", h)
	}
	if !strings.Contains(h.Formatted, "Ramadan") || !strings.HasSuffix(h.Formatted, "H") {
		t.Fatalf("unexpected formatted Hijri date: %q", h.Formatted)
	}

	// Offset +1 day shifts RamadanDay by +1
	hNext := islamic.GregorianToHijri(ramadanDate, 1)
	if hNext.RamadanDay != h.RamadanDay+1 {
		t.Fatalf("offset +1 expected day %d, got %d", h.RamadanDay+1, hNext.RamadanDay)
	}

	// Non-Ramadan date (e.g. 2026-12-16 -> Rajab 1448 H)
	nonRamadan := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	h2 := islamic.GregorianToHijri(nonRamadan, 0)
	if h2.IsRamadan || h2.RamadanDay != 0 || h2.MonthName == "" {
		t.Fatalf("expected non-Ramadan date for 2026-12-16, got %+v", h2)
	}

	// Verify all 12 Islamic month names are populated
	if len(islamic.HijriMonthNames) != 12 || islamic.HijriMonthNames[0] != "Muharram" || islamic.HijriMonthNames[8] != "Ramadan" || islamic.HijriMonthNames[11] != "Zulhijjah" {
		t.Fatalf("invalid HijriMonthNames: %v", islamic.HijriMonthNames)
	}
}

func TestCalculatePrayerTimesKemenagRI(t *testing.T) {
	wib := time.FixedZone("Asia/Jakarta", 7*3600)
	// Kota Tangerang coordinates: -6.178306, 106.631889
	date := time.Date(2026, 3, 10, 12, 0, 0, 0, wib)
	pt := islamic.CalculatePrayerTimes(date, -6.178306, 106.631889, wib, "TAKMIR_DIGITAL_API")

	if pt.Method != "KEMENAG_RI" || pt.CoordinateSource != "TAKMIR_DIGITAL_API" {
		t.Fatalf("unexpected metadata: %+v", pt)
	}
	// Sanity-check chronological ordering of 5 daily prayers in Tangerang (WIB)
	if !(pt.Imsak < pt.Subuh && pt.Subuh < pt.Terbit && pt.Terbit < pt.Dzuhur &&
		pt.Dzuhur < pt.Ashar && pt.Ashar < pt.Maghrib && pt.Maghrib < pt.Isya) {
		t.Fatalf("prayer times out of chronological order: %+v", pt)
	}
	// Tangerang Subuh should be around 04:35..04:50, Maghrib around 18:00..18:15 in March
	if pt.Subuh < "04:20" || pt.Subuh > "05:00" {
		t.Errorf("Subuh out of expected Tangerang range: %s", pt.Subuh)
	}
	if pt.Maghrib < "17:45" || pt.Maghrib > "18:25" {
		t.Errorf("Maghrib out of expected Tangerang range: %s", pt.Maghrib)
	}

	// Different longitude (Makassar WITA: -5.147665, 119.432731) produces valid WITA times
	wita := time.FixedZone("Asia/Makassar", 8*3600)
	ptWita := islamic.CalculatePrayerTimes(date, -5.147665, 119.432731, wita, "")
	if ptWita.CoordinateSource != "TAKMIR_DIGITAL_API" || ptWita.Subuh == "" || ptWita.Isya == "" {
		t.Fatalf("unexpected WITA prayer times: %+v", ptWita)
	}
}

func TestWeeklyFridayWindowAndDayName(t *testing.T) {
	friday := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	start, end, isFri := islamic.WeeklyFridayWindow(friday)
	if !isFri || islamic.IndonesianDayName(friday) != "Jumat" {
		t.Fatalf("expected Friday / Jumat, got isFri=%v day=%s", isFri, islamic.IndonesianDayName(friday))
	}
	if start.Format("2006-01-02") != "2026-12-12" || end.Format("2006-01-02") != "2026-12-18" {
		t.Fatalf("unexpected Friday window: %s .. %s", start.Format("2006-01-02"), end.Format("2006-01-02"))
	}
}
