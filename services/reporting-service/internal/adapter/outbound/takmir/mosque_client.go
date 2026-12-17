package takmir

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	// Default Kota Tangerang coordinates used only when TakmirDigital mosque profile has no lat/lng yet.
	DefaultLatitude  = -6.178306
	DefaultLongitude = 106.631889
	DefaultTimezone  = "Asia/Jakarta"
)

// MosqueLocation holds the mosque's public identity and GPS coordinates from TakmirDigital `/api/mosques/*`.
type MosqueLocation struct {
	Name             string
	Address          string
	Latitude         float64
	Longitude        float64
	Timezone         string
	CoordinateSource string // TAKMIR_DIGITAL_API | DEFAULT_FALLBACK
}

// MosqueLocationProvider abstracts fetching mosque lat/lng from TakmirDigital API.
type MosqueLocationProvider interface {
	GetMosqueLocation(ctx context.Context, mosqueID uuid.UUID, slug string) MosqueLocation
}

type cachedLocation struct {
	loc       MosqueLocation
	expiresAt time.Time
}

// MosqueClient queries TakmirDigital `/api/public/mosques/{slug}` and `/api/mosques/{id}`
// to retrieve exact latitude & longitude for astronomical 5-daily prayer time calculation.
type MosqueClient struct {
	baseURL    string
	httpClient *http.Client
	cacheTTL   time.Duration
	mu         sync.RWMutex
	cache      map[string]cachedLocation
}

// NewMosqueClient creates a TakmirDigital MosqueClient with 15-minute TTL caching.
func NewMosqueClient(baseURL string, cacheTTL time.Duration) *MosqueClient {
	if cacheTTL <= 0 {
		cacheTTL = 15 * time.Minute
	}
	return &MosqueClient{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: &http.Client{
			Timeout: 3 * time.Second,
		},
		cacheTTL: cacheTTL,
		cache:    make(map[string]cachedLocation),
	}
}

// GetMosqueLocation resolves mosque coordinates from TakmirDigital API:
// 1. Checks in-memory cache first (keyed by mosqueID/slug).
// 2. Queries GET /api/public/mosques/{slug} (PUBLIC) and falls back to GET /api/mosques/{id}.
// 3. If unreachable or coordinates unset, returns DefaultLatitude/DefaultLongitude with DEFAULT_FALLBACK.
func (c *MosqueClient) GetMosqueLocation(ctx context.Context, mosqueID uuid.UUID, slug string) MosqueLocation {
	cacheKey := mosqueID.String() + ":" + strings.ToLower(strings.TrimSpace(slug))

	c.mu.RLock()
	if item, ok := c.cache[cacheKey]; ok && time.Now().Before(item.expiresAt) {
		c.mu.RUnlock()
		return item.loc
	}
	c.mu.RUnlock()

	fallback := MosqueLocation{
		Latitude:         DefaultLatitude,
		Longitude:        DefaultLongitude,
		Timezone:         DefaultTimezone,
		CoordinateSource: "DEFAULT_FALLBACK",
	}

	if c.baseURL == "" {
		return fallback
	}

	endpoints := make([]string, 0, 2)
	if s := strings.TrimSpace(slug); s != "" {
		endpoints = append(endpoints, fmt.Sprintf("%s/api/public/mosques/%s", c.baseURL, s))
	}
	if mosqueID != uuid.Nil {
		endpoints = append(endpoints, fmt.Sprintf("%s/api/mosques/%s", c.baseURL, mosqueID.String()))
	}

	for _, ep := range endpoints {
		if loc, ok := c.fetchEndpoint(ctx, ep); ok {
			c.mu.Lock()
			c.cache[cacheKey] = cachedLocation{loc: loc, expiresAt: time.Now().Add(c.cacheTTL)}
			c.mu.Unlock()
			return loc
		}
	}

	return fallback
}

func (c *MosqueClient) fetchEndpoint(ctx context.Context, endpoint string) (MosqueLocation, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return MosqueLocation{}, false
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return MosqueLocation{}, false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return MosqueLocation{}, false
	}

	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return MosqueLocation{}, false
	}

	node := unwrapMosqueObject(raw)
	lat, okLat := extractFloat(node, "latitude", "lat")
	lng, okLng := extractFloat(node, "longitude", "lng", "lon")
	if !okLat || !okLng || (lat == 0 && lng == 0) {
		return MosqueLocation{}, false
	}

	tz := extractString(node, "timezone")
	if tz == "" {
		tz = inferIndonesiaTimezone(lng)
	}

	return MosqueLocation{
		Name:             extractString(node, "name", "mosqueName"),
		Address:          extractString(node, "fullAddress", "address"),
		Latitude:         lat,
		Longitude:        lng,
		Timezone:         tz,
		CoordinateSource: "TAKMIR_DIGITAL_API",
	}, true
}

func unwrapMosqueObject(root map[string]any) map[string]any {
	if data, ok := root["data"].(map[string]any); ok {
		if m, ok := data["mosque"].(map[string]any); ok {
			return m
		}
		return data
	}
	if m, ok := root["mosque"].(map[string]any); ok {
		return m
	}
	return root
}

func extractFloat(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		val, exists := m[k]
		if !exists || val == nil {
			continue
		}
		switch v := val.(type) {
		case float64:
			return v, true
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return f, true
			}
		}
	}
	return 0, false
}

func extractString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func inferIndonesiaTimezone(lng float64) string {
	switch {
	case lng >= 127.5:
		return "Asia/Jayapura" // WIT (UTC+9)
	case lng >= 115.0:
		return "Asia/Makassar" // WITA (UTC+8)
	default:
		return "Asia/Jakarta" // WIB (UTC+7)
	}
}
