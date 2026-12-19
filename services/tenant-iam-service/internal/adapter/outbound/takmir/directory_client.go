package takmir

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	defaultBaseURL  = "http://takmir-digital-app:4000"
	defaultTimeout  = 5 * time.Second
	defaultCacheTTL = 2 * time.Minute
	maxSyncPages    = 100
)

// MosqueRecord represents a normalized master mosque/musholla record fetched from TakmirDigital.
type MosqueRecord struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Code      string    `json:"code"`
	Type      string    `json:"type"` // MASJID | MUSHOLLA
	Address   string    `json:"address"`
	Region    string    `json:"region"` // district / region
	Latitude  *float64  `json:"latitude,omitempty"`
	Longitude *float64  `json:"longitude,omitempty"`
}

// DirectoryPage represents a single paginated response from GET /api/public/directory.
type DirectoryPage struct {
	Items      []MosqueRecord `json:"items"`
	Page       int            `json:"page"`
	Limit      int            `json:"limit"`
	Total      int            `json:"total"`
	TotalPages int            `json:"total_pages"`
}

// DirectoryClient abstracts fetching master mosque/musholla data from TakmirDigital.
type DirectoryClient interface {
	ListDirectory(ctx context.Context, page, limit int) (*DirectoryPage, error)
	ListAllDirectory(ctx context.Context) ([]MosqueRecord, error)
	GetMosqueByCode(ctx context.Context, code string) (*MosqueRecord, error)
}

type cachedPage struct {
	page      *DirectoryPage
	expiresAt time.Time
}

type cachedMosque struct {
	record    *MosqueRecord
	expiresAt time.Time
}

// HTTPDirectoryClient calls TakmirDigital `/api/public/directory` and `/api/public/mosques/{code}`
// with a strict 5-second timeout and short in-memory TTL cache to avoid overloading TakmirDigital.
type HTTPDirectoryClient struct {
	baseURL    string
	httpClient *http.Client
	cacheTTL   time.Duration

	mu          sync.RWMutex
	pageCache   map[string]cachedPage
	mosqueCache map[string]cachedMosque
}

// NewDirectoryClient constructs an HTTPDirectoryClient.
func NewDirectoryClient(baseURL string, cacheTTL time.Duration) *HTTPDirectoryClient {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	if cacheTTL <= 0 {
		cacheTTL = defaultCacheTTL
	}
	return &HTTPDirectoryClient{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: defaultTimeout,
		},
		cacheTTL:    cacheTTL,
		pageCache:   make(map[string]cachedPage),
		mosqueCache: make(map[string]cachedMosque),
	}
}

// ListDirectory fetches a single page of mosques/mushollas from GET /api/public/directory.
func (c *HTTPDirectoryClient) ListDirectory(ctx context.Context, page, limit int) (*DirectoryPage, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 50
	}
	cacheKey := fmt.Sprintf("p=%d&l=%d", page, limit)

	c.mu.RLock()
	if hit, ok := c.pageCache[cacheKey]; ok && time.Now().Before(hit.expiresAt) {
		c.mu.RUnlock()
		return hit.page, nil
	}
	c.mu.RUnlock()

	endpoint := fmt.Sprintf("%s/api/public/directory?page=%d&limit=%d", c.baseURL, page, limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("takmir directory: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("takmir directory: call %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("takmir directory: unexpected HTTP %d", resp.StatusCode)
	}

	var root map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&root); err != nil {
		return nil, fmt.Errorf("takmir directory: decode json: %w", err)
	}

	out := parseDirectoryPage(root, page, limit)

	c.mu.Lock()
	c.pageCache[cacheKey] = cachedPage{page: out, expiresAt: time.Now().Add(c.cacheTTL)}
	c.mu.Unlock()
	return out, nil
}

// ListAllDirectory fetches all pages from GET /api/public/directory (bounded by maxSyncPages).
func (c *HTTPDirectoryClient) ListAllDirectory(ctx context.Context) ([]MosqueRecord, error) {
	const pageSize = 50
	var all []MosqueRecord
	seen := make(map[uuid.UUID]struct{})

	for page := 1; page <= maxSyncPages; page++ {
		dp, err := c.ListDirectory(ctx, page, pageSize)
		if err != nil {
			return nil, err
		}
		if len(dp.Items) == 0 {
			break
		}
		added := 0
		for _, item := range dp.Items {
			if item.ID == uuid.Nil {
				continue
			}
			if _, exists := seen[item.ID]; exists {
				continue
			}
			seen[item.ID] = struct{}{}
			all = append(all, item)
			added++
		}
		if added == 0 || (dp.TotalPages > 0 && page >= dp.TotalPages) || len(dp.Items) < pageSize {
			break
		}
	}
	return all, nil
}

// GetMosqueByCode fetches a single mosque/musholla profile from GET /api/public/mosques/{code}.
func (c *HTTPDirectoryClient) GetMosqueByCode(ctx context.Context, code string) (*MosqueRecord, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, fmt.Errorf("takmir directory: mosque code is required")
	}
	cacheKey := strings.ToLower(code)

	c.mu.RLock()
	if hit, ok := c.mosqueCache[cacheKey]; ok && time.Now().Before(hit.expiresAt) {
		c.mu.RUnlock()
		return hit.record, nil
	}
	c.mu.RUnlock()

	endpoint := fmt.Sprintf("%s/api/public/mosques/%s", c.baseURL, url.PathEscape(code))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("takmir mosque detail: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("takmir mosque detail: call %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("takmir mosque detail: unexpected HTTP %d", resp.StatusCode)
	}

	var root map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&root); err != nil {
		return nil, fmt.Errorf("takmir mosque detail: decode json: %w", err)
	}

	node := unwrapNode(root)
	rec, ok := parseMosqueRecord(node)
	if !ok {
		return nil, fmt.Errorf("takmir mosque detail: invalid mosque payload for code %q", code)
	}

	c.mu.Lock()
	c.mosqueCache[cacheKey] = cachedMosque{record: &rec, expiresAt: time.Now().Add(c.cacheTTL)}
	c.mu.Unlock()
	return &rec, nil
}

func parseDirectoryPage(root map[string]any, reqPage, reqLimit int) *DirectoryPage {
	dp := &DirectoryPage{
		Items: []MosqueRecord{},
		Page:  reqPage,
		Limit: reqLimit,
	}

	container := root
	if dataMap, ok := root["data"].(map[string]any); ok {
		container = dataMap
	}

	var rawItems []any
	switch v := root["data"].(type) {
	case []any:
		rawItems = v
	default:
		for _, k := range []string{"items", "mosques", "rows", "data"} {
			if arr, ok := container[k].([]any); ok {
				rawItems = arr
				break
			}
		}
	}

	for _, item := range rawItems {
		if m, ok := item.(map[string]any); ok {
			if rec, valid := parseMosqueRecord(m); valid {
				dp.Items = append(dp.Items, rec)
			}
		}
	}

	// Extract pagination metadata if present
	meta := container
	if p, ok := container["pagination"].(map[string]any); ok {
		meta = p
	} else if m, ok := root["meta"].(map[string]any); ok {
		meta = m
	}

	if total := extractInt(meta, "total", "totalItems", "count"); total > 0 {
		dp.Total = total
	} else {
		dp.Total = len(dp.Items)
	}
	if tp := extractInt(meta, "totalPages", "total_pages"); tp > 0 {
		dp.TotalPages = tp
	} else if dp.Limit > 0 && dp.Total > 0 {
		dp.TotalPages = (dp.Total + dp.Limit - 1) / dp.Limit
	} else {
		dp.TotalPages = 1
	}

	return dp
}

func unwrapNode(root map[string]any) map[string]any {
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

func parseMosqueRecord(m map[string]any) (MosqueRecord, bool) {
	rawID := extractStr(m, "id", "mosqueId", "mosque_id")
	id, err := uuid.Parse(rawID)
	if err != nil || id == uuid.Nil {
		return MosqueRecord{}, false
	}

	region := extractStr(m, "districtName", "district", "region")
	if region == "" {
		if dMap, ok := m["district"].(map[string]any); ok {
			region = extractStr(dMap, "name")
		}
	}
	if sub := extractStr(m, "subDistrictName", "subDistrict"); sub != "" && region != "" && !strings.Contains(region, sub) {
		region = sub + ", " + region
	}

	mType := strings.ToUpper(extractStr(m, "type", "worshipPlaceType", "mosqueType"))
	if mType == "" {
		mType = "MASJID"
	}

	rec := MosqueRecord{
		ID:        id,
		Name:      extractStr(m, "name", "mosqueName"),
		Code:      extractStr(m, "ltmnuCode", "code"),
		Type:      mType,
		Address:   extractStr(m, "fullAddress", "address"),
		Region:    region,
		Latitude:  extractFloatPtr(m, "latitude", "lat"),
		Longitude: extractFloatPtr(m, "longitude", "lng", "lon"),
	}
	return rec, true
}

func extractStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok {
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func extractInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return int(v)
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return n
			}
		}
	}
	return 0
}

func extractFloatPtr(m map[string]any, keys ...string) *float64 {
	for _, k := range keys {
		val, exists := m[k]
		if !exists || val == nil {
			continue
		}
		switch v := val.(type) {
		case float64:
			cp := v
			return &cp
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return &f
			}
		}
	}
	return nil
}
