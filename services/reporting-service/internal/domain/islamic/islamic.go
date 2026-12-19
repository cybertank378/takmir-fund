package islamic

import (
	"fmt"
	"math"
	"time"
)

// HijriMonthNames holds the 12 Islamic lunar month names in Bahasa Indonesia (1-indexed via month-1).
var HijriMonthNames = [12]string{
	"Muharram",
	"Safar",
	"Rabiul Awal",
	"Rabiul Akhir",
	"Jumadil Awal",
	"Jumadil Akhir",
	"Rajab",
	"Syaban",
	"Ramadan",
	"Syawal",
	"Zulkaidah",
	"Zulhijjah",
}

// IndonesianDayNames maps time.Weekday (Sunday=0..Saturday=6) to Indonesian day names.
var IndonesianDayNames = [7]string{
	"Ahad",
	"Senin",
	"Selasa",
	"Rabu",
	"Kamis",
	"Jumat",
	"Sabtu",
}

// HijriDate represents an Islamic calendar date with Ramadan detection.
type HijriDate struct {
	Year       int    `json:"year"`
	Month      int    `json:"month"`       // 1..12 (9 = Ramadan)
	Day        int    `json:"day"`         // 1..30
	MonthName  string `json:"month_name"`  // Nama bulan Islami (e.g. "Ramadan", "Syawal")
	Formatted  string `json:"formatted"`   // e.g. "15 Ramadan 1448 H"
	IsRamadan  bool   `json:"is_ramadan"`  // true when Month == 9
	RamadanDay int    `json:"ramadan_day"` // 1..30 during Ramadan, 0 otherwise
}

const (
	ScheduleSourceSIHATOfficial = "SIHAT_KEMENAG_OFFICIAL"
	ScheduleSourceBimasIslam    = "BIMAS_ISLAM_KEMENAG"
	ScheduleSourceHisabLocal    = "HISAB_KEMENAG_LOCAL"
)

// PrayerTimes holds the 5 obligatory daily prayer times (plus Imsak, Terbit & Dhuha)
// from Kemenag RI official/mirror APIs or local astronomical calculation.
type PrayerTimes struct {
	Date             string  `json:"date"`
	Timezone         string  `json:"timezone"`
	Latitude         float64 `json:"latitude"`
	Longitude        float64 `json:"longitude"`
	CoordinateSource string  `json:"coordinate_source"` // TAKMIR_DIGITAL_API | DEFAULT_FALLBACK
	RegionName       string  `json:"region_name"`
	ScheduleSource   string  `json:"schedule_source"` // SIHAT_KEMENAG_OFFICIAL | BIMAS_ISLAM_KEMENAG | HISAB_KEMENAG_LOCAL
	Method           string  `json:"method"`          // KEMENAG_RI
	Imsak            string  `json:"imsak"`           // HH:MM (Subuh - 10m)
	Subuh            string  `json:"subuh"`           // HH:MM (Fajr 20°)
	Terbit           string  `json:"terbit"`          // HH:MM (Sunrise)
	Dhuha            string  `json:"dhuha"`           // HH:MM (Terbit + 28m)
	Dzuhur           string  `json:"dzuhur"`          // HH:MM (Solar noon + ihtiyat)
	Ashar            string  `json:"ashar"`           // HH:MM (Syafi'i shadow=1 + ihtiyat)
	Maghrib          string  `json:"maghrib"`         // HH:MM (Sunset + ihtiyat)
	Isya             string  `json:"isya"`            // HH:MM (Isha 18° + ihtiyat)
}

// GregorianToHijri converts a Gregorian date to a HijriDate using the Kuwaiti tabular astronomical algorithm.
// offsetDays (-2..+2) allows DKM/LTMNU adjustment for Rukyatul Hilal / Sidang Isbat Kemenag RI.
func GregorianToHijri(t time.Time, offsetDays int) HijriDate {
	if offsetDays != 0 {
		t = t.AddDate(0, 0, offsetDays)
	}
	y, m, d := t.Year(), int(t.Month()), t.Day()

	// Convert Gregorian date to Julian Day Number (JDN).
	if m < 3 {
		y--
		m += 12
	}
	a := y / 100
	b := 2 - a + (a / 4)
	jd := int(math.Floor(365.25*float64(y+4716))) + int(math.Floor(30.6001*float64(m+1))) + d + b - 1524

	// Convert JDN to Islamic (Hijri) date.
	l := jd - 1948440 + 10632
	n := (l - 1) / 10631
	l = l - 10631*n + 354
	j := ((10985 - l) / 5316) * ((50 * l) / 17719) + (l / 5670) * ((43 * l) / 15238)
	l = l - ((30 - j) / 15) * ((17719 * j) / 50) - (j / 16) * ((15238 * j) / 43) + 29
	hMonth := (24 * l) / 709
	hDay := l - (709*hMonth)/24
	hYear := 30*n + j - 30

	if hMonth < 1 {
		hMonth = 1
	}
	if hMonth > 12 {
		hMonth = 12
	}
	monthName := HijriMonthNames[hMonth-1]
	isRamadan := hMonth == 9
	ramadanDay := 0
	if isRamadan {
		ramadanDay = hDay
	}

	return HijriDate{
		Year:       hYear,
		Month:      hMonth,
		Day:        hDay,
		MonthName:  monthName,
		Formatted:  fmt.Sprintf("%d %s %d H", hDay, monthName, hYear),
		IsRamadan:  isRamadan,
		RamadanDay: ramadanDay,
	}
}

// IndonesianDayName returns the Indonesian weekday name (e.g. "Jumat").
func IndonesianDayName(t time.Time) string {
	return IndonesianDayNames[int(t.Weekday())]
}

// WeeklyFridayWindow computes the 7-day Friday financial report window ending on or before `now`
// (if today is Friday, ends today; otherwise covers the most recent Friday cycle up to `now`).
func WeeklyFridayWindow(now time.Time) (startDate, endDate time.Time, isFriday bool) {
	localDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	isFriday = localDay.Weekday() == time.Friday
	endDate = localDay
	startDate = localDay.AddDate(0, 0, -6)
	return startDate, endDate, isFriday
}

// CalculatePrayerTimes computes the 5 obligatory daily prayer times (Subuh, Dzuhur, Ashar, Maghrib, Isya)
// plus Imsak & Terbit for a given date and mosque coordinates (latitude, longitude) using Kemenag RI standards:
// - Fajr (Subuh) angle: 20°
// - Isha (Isya) angle:  18°
// - Asr (Ashar):        Syafi'i (shadow length factor = 1)
// - Ihtiyat margin:     +2 minutes on obligatory prayers, Imsak = Subuh - 10 minutes.
func CalculatePrayerTimes(date time.Time, lat, lng float64, loc *time.Location, coordSource string) PrayerTimes {
	if loc == nil {
		loc = time.FixedZone("WIB", 7*3600)
	}
	localDate := date.In(loc)
	_, tzOffsetSec := localDate.Zone()
	tzHours := float64(tzOffsetSec) / 3600.0

	jd := julianDay(localDate.Year(), int(localDate.Month()), localDate.Day()) - lng/(15.0*24.0)
	decl, eqt := sunPosition(jd)

	// Solar noon (local clock time in hours).
	dhuhrHours := 12.0 + tzHours - lng/15.0 - eqt

	// Hour angles for Fajr (20°), Sunrise (0.833°), Sunset (0.833°), Isha (18°).
	fajrHA := sunHourAngle(lat, decl, -20.0)
	sunriseHA := sunHourAngle(lat, decl, -0.833)
	ishaHA := sunHourAngle(lat, decl, -18.0)

	// Syafi'i Asr altitude: arccot(1 + tan(|lat - decl|)).
	asrAlt := radToDeg(math.Atan(1.0 / (1.0 + math.Tan(degToRad(math.Abs(lat-decl))))))
	asrHA := sunHourAngle(lat, decl, asrAlt)

	// Apply Kemenag RI +2 min ihtiyat margin to obligatory prayers.
	const ihtiyat = 2.0 / 60.0
	subuhH := dhuhrHours - fajrHA + ihtiyat
	terbitH := dhuhrHours - sunriseHA
	dhuhaH := terbitH + (28.0 / 60.0)
	dzuhurH := dhuhrHours + ihtiyat
	asharH := dhuhrHours + asrHA + ihtiyat
	maghribH := dhuhrHours + sunriseHA + ihtiyat
	isyaH := dhuhrHours + ishaHA + ihtiyat
	imsakH := subuhH - (10.0 / 60.0)

	if coordSource == "" {
		coordSource = "TAKMIR_DIGITAL_API"
	}

	return PrayerTimes{
		Date:             localDate.Format("2006-01-02"),
		Timezone:         loc.String(),
		Latitude:         math.Round(lat*1e6) / 1e6,
		Longitude:        math.Round(lng*1e6) / 1e6,
		CoordinateSource: coordSource,
		RegionName:       "Kota Tangerang",
		ScheduleSource:   ScheduleSourceHisabLocal,
		Method:           "KEMENAG_RI",
		Imsak:            formatClockHours(imsakH),
		Subuh:            formatClockHours(subuhH),
		Terbit:           formatClockHours(terbitH),
		Dhuha:            formatClockHours(dhuhaH),
		Dzuhur:           formatClockHours(dzuhurH),
		Ashar:            formatClockHours(asharH),
		Maghrib:          formatClockHours(maghribH),
		Isya:             formatClockHours(isyaH),
	}
}

func julianDay(year, month, day int) float64 {
	if month <= 2 {
		year--
		month += 12
	}
	a := math.Floor(float64(year) / 100.0)
	b := 2.0 - a + math.Floor(a/4.0)
	return math.Floor(365.25*float64(year+4716)) + math.Floor(30.6001*float64(month+1)) + float64(day) + b - 1524.5
}

// sunPosition computes solar declination (degrees) and equation of time (hours) for Julian day jd.
func sunPosition(jd float64) (declDeg, eqtHours float64) {
	d := jd - 2451545.0
	g := fixAngle(357.529 + 0.98560028*d)
	q := fixAngle(280.459 + 0.98564736*d)
	l := fixAngle(q + 1.915*math.Sin(degToRad(g)) + 0.020*math.Sin(degToRad(2*g)))

	e := 23.439 - 0.00000036*d
	ra := radToDeg(math.Atan2(math.Cos(degToRad(e))*math.Sin(degToRad(l)), math.Cos(degToRad(l)))) / 15.0
	ra = fixHour(ra)

	declDeg = radToDeg(math.Asin(math.Sin(degToRad(e)) * math.Sin(degToRad(l))))
	eqtHours = q/15.0 - ra
	if eqtHours > 12 {
		eqtHours -= 24
	}
	if eqtHours < -12 {
		eqtHours += 24
	}
	return declDeg, eqtHours
}

func sunHourAngle(latDeg, declDeg, altDeg float64) float64 {
	cosH := (math.Sin(degToRad(altDeg)) - math.Sin(degToRad(latDeg))*math.Sin(degToRad(declDeg))) /
		(math.Cos(degToRad(latDeg)) * math.Cos(degToRad(declDeg)))
	if cosH > 1 {
		cosH = 1
	}
	if cosH < -1 {
		cosH = -1
	}
	return radToDeg(math.Acos(cosH)) / 15.0
}

func formatClockHours(h float64) string {
	h = fixHour(h)
	totalMin := int(math.Round(h * 60.0))
	hh := (totalMin / 60) % 24
	mm := totalMin % 60
	return fmt.Sprintf("%02d:%02d", hh, mm)
}

func degToRad(d float64) float64 { return d * math.Pi / 180.0 }
func radToDeg(r float64) float64 { return r * 180.0 / math.Pi }

func fixAngle(a float64) float64 {
	a = math.Mod(a, 360.0)
	if a < 0 {
		a += 360.0
	}
	return a
}

func fixHour(h float64) float64 {
	h = math.Mod(h, 24.0)
	if h < 0 {
		h += 24.0
	}
	return h
}
