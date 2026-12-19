package kemenag

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/masjidfin/backend/services/reporting-service/internal/domain/islamic"
)

const (
	defaultHTTPTimeout = 3 * time.Second
	defaultCacheTTL    = 24 * time.Hour
	defaultRegionName  = "Kota Tangerang"
)

// PrayerQuery specifies date, region, and fallback GPS coordinates for prayer schedule lookup.
type PrayerQuery struct {
	Date             time.Time
	WilayahBPS       string // e.g. "3671" (Kota Tangerang)
	CityID           string // optional Bimas Islam / MyQuran city ID
	RegionName       string // optional display region name
	Latitude         float64
	Longitude        float64
	Location         *time.Location
	CoordinateSource string
}

// PrayerScheduleProvider resolves official Kemenag RI prayer times with offline-safe fallback.
type PrayerScheduleProvider interface {
	GetPrayerTimes(ctx context.Context, q PrayerQuery) islamic.PrayerTimes
}

// Config configures the 3-Tier Hybrid Kemenag RI Prayer Client.
type Config struct {
	SIHATAPIURL       string
	SIHATAPIToken     string
	MyQuranAPIURL     string
	DefaultWilayahBPS string
	DefaultCityID     string
	RedisAddr         string
	RedisPassword     string
	CacheTTL          time.Duration
	HTTPTimeout       time.Duration
	Logger            *slog.Logger
}

type memEntry struct {
	value     islamic.PrayerTimes
	expiresAt time.Time
}

// PrayerClient implements 3-Tier Hybrid prayer time resolution:
//  1. Tier 1 (Primary):   SIHAT Kemenag RI official API (when Bearer token is configured)
//  2. Tier 2 (Secondary): Bimas Islam Kemenag table via MyQuran v3 API
//  3. Tier 3 (Tertiary):  Offline-safe local astronomical hisab (islamic.CalculatePrayerTimes)
//
// Results from Tier 1 & Tier 2 are cached for 24 hours per (wilayah, YYYY-MM-DD) in Redis and memory.
type PrayerClient struct {
	sihatURL       string
	sihatToken     string
	myQuranURL     string
	defaultWilayah string
	defaultCityID  string
	cacheTTL       time.Duration
	httpClient     *http.Client
	rdb            *redis.Client
	log            *slog.Logger

	mu             sync.RWMutex
	memCache       map[string]memEntry
	resolvedCityID string
}

// NewPrayerClient constructs a 3-Tier Kemenag RI PrayerClient.
func NewPrayerClient(cfg Config) *PrayerClient {
	ttl := cfg.CacheTTL
	if ttl <= 0 {
		ttl = defaultCacheTTL
	}
	timeout := cfg.HTTPTimeout
	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	wilayah := strings.TrimSpace(cfg.DefaultWilayahBPS)
	if wilayah == "" {
		wilayah = "3671"
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}

	var rdb *redis.Client
	if addr := strings.TrimSpace(cfg.RedisAddr); addr != "" {
		rdb = redis.NewClient(&redis.Options{
			Addr:         addr,
			Password:     cfg.RedisPassword,
			DialTimeout:  1 * time.Second,
			ReadTimeout:  1 * time.Second,
			WriteTimeout: 1 * time.Second,
		})
	}

	return &PrayerClient{
		sihatURL:       strings.TrimRight(strings.TrimSpace(cfg.SIHATAPIURL), "/"),
		sihatToken:     strings.TrimSpace(cfg.SIHATAPIToken),
		myQuranURL:     strings.TrimRight(strings.TrimSpace(cfg.MyQuranAPIURL), "/"),
		defaultWilayah: wilayah,
		defaultCityID:  strings.TrimSpace(cfg.DefaultCityID),
		cacheTTL:       ttl,
		httpClient:     &http.Client{Timeout: timeout},
		rdb:            rdb,
		log:            log,
		memCache:       make(map[string]memEntry),
	}
}

// Close releases the underlying Redis client if configured.
func (c *PrayerClient) Close() error {
	if c.rdb != nil {
		return c.rdb.Close()
	}
	return nil
}

// GetPrayerTimes resolves prayer times using 24h cache + 3-Tier Hybrid fallback.
// It never returns an error so TV Display remains operational even when external networks are offline.
func (c *PrayerClient) GetPrayerTimes(ctx context.Context, q PrayerQuery) islamic.PrayerTimes {
	loc := q.Location
	if loc == nil {
		loc = time.FixedZone("Asia/Jakarta", 7*3600)
	}
	localDate := q.Date
	if localDate.IsZero() {
		localDate = time.Now().In(loc)
	} else {
		localDate = localDate.In(loc)
	}
	dateStr := localDate.Format("2006-01-02")

	wilayah := strings.TrimSpace(q.WilayahBPS)
	if wilayah == "" {
		wilayah = c.defaultWilayah
	}
	cacheKey := fmt.Sprintf("kemenag:prayer:%s:%s", wilayah, dateStr)

	if cached, ok := c.getCache(ctx, cacheKey); ok {
		return applyQueryMetadata(cached, q, loc, dateStr)
	}

	// Tier 1: SIHAT Kemenag RI Official API (when Bearer token is configured)
	if c.sihatToken != "" && c.sihatURL != "" {
		if pt, err := c.fetchSIHAT(ctx, wilayah, dateStr); err == nil {
			pt = applyQueryMetadata(pt, q, loc, dateStr)
			pt.ScheduleSource = islamic.ScheduleSourceSIHATOfficial
			c.setCache(ctx, cacheKey, pt)
			return pt
		} else {
			c.log.Warn("kemenag tier-1 SIHAT failed, falling back to tier-2 Bimas Islam",
				slog.String("wilayah", wilayah),
				slog.String("date", dateStr),
				slog.String("error", err.Error()),
			)
		}
	}

	// Tier 2: Bimas Islam Kemenag via MyQuran v3 API
	if c.myQuranURL != "" {
		if pt, err := c.fetchMyQuran(ctx, strings.TrimSpace(q.CityID), dateStr); err == nil {
			pt = applyQueryMetadata(pt, q, loc, dateStr)
			pt.ScheduleSource = islamic.ScheduleSourceBimasIslam
			c.setCache(ctx, cacheKey, pt)
			return pt
		} else {
			c.log.Warn("kemenag tier-2 MyQuran failed, falling back to tier-3 local hisab",
				slog.String("wilayah", wilayah),
				slog.String("date", dateStr),
				slog.String("error", err.Error()),
			)
		}
	}

	// Tier 3: Offline-Safe Local Kemenag RI Astronomical Hisab
	fallback := islamic.CalculatePrayerTimes(localDate, q.Latitude, q.Longitude, loc, q.CoordinateSource)
	if rn := strings.TrimSpace(q.RegionName); rn != "" {
		fallback.RegionName = rn
	}
	fallback.ScheduleSource = islamic.ScheduleSourceHisabLocal
	return fallback
}

func (c *PrayerClient) fetchSIHAT(ctx context.Context, wilayah, dateStr string) (islamic.PrayerTimes, error) {
	endpoint := fmt.Sprintf("%s/api/v1/public/jadwal-salat/harian?wilayah=%s&tanggal=%s",
		c.sihatURL, url.QueryEscape(wilayah), url.QueryEscape(dateStr))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return islamic.PrayerTimes{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.sihatToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return islamic.PrayerTimes{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return islamic.PrayerTimes{}, fmt.Errorf("sihat http %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return islamic.PrayerTimes{}, err
	}

	return parsePrayerScheduleJSON(body, dateStr)
}

func (c *PrayerClient) fetchMyQuran(ctx context.Context, explicitCityID, dateStr string) (islamic.PrayerTimes, error) {
	cityID := explicitCityID
	if cityID == "" {
		cityID = c.defaultCityID
	}
	if cityID == "" {
		c.mu.RLock()
		cityID = c.resolvedCityID
		c.mu.RUnlock()
	}
	if cityID == "" {
		lookedUp, err := c.lookupMyQuranCityID(ctx, "kota tangerang")
		if err != nil {
			return islamic.PrayerTimes{}, fmt.Errorf("lookup city id: %w", err)
		}
		cityID = lookedUp
		c.mu.Lock()
		c.resolvedCityID = cityID
		c.mu.Unlock()
	}

	endpoint := fmt.Sprintf("%s/sholat/jadwal/%s/%s", c.myQuranURL, url.PathEscape(cityID), url.PathEscape(dateStr))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return islamic.PrayerTimes{}, err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return islamic.PrayerTimes{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return islamic.PrayerTimes{}, fmt.Errorf("myquran http %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return islamic.PrayerTimes{}, err
	}

	return parsePrayerScheduleJSON(body, dateStr)
}

func (c *PrayerClient) lookupMyQuranCityID(ctx context.Context, keyword string) (string, error) {
	endpoint := fmt.Sprintf("%s/sholat/kabkota/cari/%s", c.myQuranURL, url.PathEscape(keyword))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("city search http %d", resp.StatusCode)
	}

	var payload struct {
		Status bool `json:"status"`
		Data   []struct {
			ID     string `json:"id"`
			Lokasi string `json:"lokasi"`
			Kabko  string `json:"kabko"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return "", err
	}
	if len(payload.Data) == 0 {
		return "", fmt.Errorf("no city matched %q", keyword)
	}
	for _, item := range payload.Data {
		name := strings.ToUpper(strings.TrimSpace(firstNonEmpty(item.Lokasi, item.Kabko)))
		if strings.Contains(name, "KOTA TANGERANG") && !strings.Contains(name, "SELATAN") {
			if item.ID != "" {
				return item.ID, nil
			}
		}
	}
	if payload.Data[0].ID != "" {
		return payload.Data[0].ID, nil
	}
	return "", fmt.Errorf("empty city id in search result")
}

// parsePrayerScheduleJSON flexibly parses SIHAT Kemenag RI and MyQuran v2/v3 prayer JSON payloads.
func parsePrayerScheduleJSON(body []byte, dateStr string) (islamic.PrayerTimes, error) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return islamic.PrayerTimes{}, err
	}

	// Unwrap {"data": ...} if present.
	container := root
	if dataObj, ok := root["data"].(map[string]any); ok {
		container = dataObj
	}

	regionName := firstNonEmpty(
		strField(container, "wilayah"),
		strField(container, "kabko"),
		strField(container, "lokasi"),
		strField(container, "region_name"),
		strField(root, "wilayah"),
	)

	// Locate schedule map: either container["jadwal"][dateStr], container["jadwal"], or container itself.
	sched := container
	if jadwalObj, ok := container["jadwal"].(map[string]any); ok {
		if byDate, ok := jadwalObj[dateStr].(map[string]any); ok {
			sched = byDate
		} else {
			sched = jadwalObj
		}
	}

	pt := islamic.PrayerTimes{
		Date:       dateStr,
		RegionName: regionName,
		Method:     "KEMENAG_RI",
		Imsak:      normalizeClock(firstNonEmpty(strField(sched, "imsak"))),
		Subuh:      normalizeClock(firstNonEmpty(strField(sched, "subuh"), strField(sched, "fajr"))),
		Terbit:     normalizeClock(firstNonEmpty(strField(sched, "terbit"), strField(sched, "syuruq"), strField(sched, "sunrise"))),
		Dhuha:      normalizeClock(firstNonEmpty(strField(sched, "dhuha"), strField(sched, "duha"))),
		Dzuhur:     normalizeClock(firstNonEmpty(strField(sched, "dzuhur"), strField(sched, "zuhur"), strField(sched, "dhuhr"))),
		Ashar:      normalizeClock(firstNonEmpty(strField(sched, "ashar"), strField(sched, "asar"), strField(sched, "asr"))),
		Maghrib:    normalizeClock(firstNonEmpty(strField(sched, "maghrib"))),
		Isya:       normalizeClock(firstNonEmpty(strField(sched, "isya"), strField(sched, "isha"))),
	}

	if pt.Subuh == "" || pt.Dzuhur == "" || pt.Ashar == "" || pt.Maghrib == "" || pt.Isya == "" {
		return islamic.PrayerTimes{}, fmt.Errorf("incomplete prayer schedule payload")
	}
	if pt.Imsak == "" {
		pt.Imsak = addMinutesToClock(pt.Subuh, -10)
	}
	if pt.Dhuha == "" && pt.Terbit != "" {
		pt.Dhuha = addMinutesToClock(pt.Terbit, 28)
	}
	return pt, nil
}

func applyQueryMetadata(pt islamic.PrayerTimes, q PrayerQuery, loc *time.Location, dateStr string) islamic.PrayerTimes {
	pt.Date = dateStr
	pt.Timezone = loc.String()
	pt.Latitude = math.Round(q.Latitude*1e6) / 1e6
	pt.Longitude = math.Round(q.Longitude*1e6) / 1e6
	if q.CoordinateSource != "" {
		pt.CoordinateSource = q.CoordinateSource
	} else if pt.CoordinateSource == "" {
		pt.CoordinateSource = "DEFAULT_FALLBACK"
	}
	if pt.RegionName == "" {
		if rn := strings.TrimSpace(q.RegionName); rn != "" {
			pt.RegionName = rn
		} else {
			pt.RegionName = defaultRegionName
		}
	}
	if pt.Method == "" {
		pt.Method = "KEMENAG_RI"
	}
	return pt
}

func (c *PrayerClient) getCache(ctx context.Context, key string) (islamic.PrayerTimes, bool) {
	c.mu.RLock()
	if ent, ok := c.memCache[key]; ok && time.Now().Before(ent.expiresAt) {
		c.mu.RUnlock()
		return ent.value, true
	}
	c.mu.RUnlock()

	if c.rdb == nil {
		return islamic.PrayerTimes{}, false
	}
	raw, err := c.rdb.Get(ctx, key).Bytes()
	if err != nil {
		return islamic.PrayerTimes{}, false
	}
	var pt islamic.PrayerTimes
	if err := json.Unmarshal(raw, &pt); err != nil {
		return islamic.PrayerTimes{}, false
	}
	c.mu.Lock()
	c.memCache[key] = memEntry{value: pt, expiresAt: time.Now().Add(c.cacheTTL)}
	c.mu.Unlock()
	return pt, true
}

func (c *PrayerClient) setCache(ctx context.Context, key string, pt islamic.PrayerTimes) {
	c.mu.Lock()
	c.memCache[key] = memEntry{value: pt, expiresAt: time.Now().Add(c.cacheTTL)}
	c.mu.Unlock()

	if c.rdb == nil {
		return
	}
	if raw, err := json.Marshal(pt); err == nil {
		_ = c.rdb.Set(ctx, key, raw, c.cacheTTL).Err()
	}
}

func strField(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func normalizeClock(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 5 && raw[2] == ':' {
		return raw[:5]
	}
	return raw
}

func addMinutesToClock(hhmm string, deltaMin int) string {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return ""
	}
	return t.Add(time.Duration(deltaMin) * time.Minute).Format("15:04")
}
