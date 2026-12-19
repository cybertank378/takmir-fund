package takmir

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

var (
	demoActiveID  = uuid.MustParse("01950000-0000-7000-8000-000000000001")
	demoPendingID = uuid.MustParse("01950000-0000-7000-8000-000000000002")
)

// MasterMosqueReader abstracts authoritative master mosque profile lookups from TakmirDigital.
type MasterMosqueReader interface {
	GetByID(ctx context.Context, mosqueID uuid.UUID, fallbackCode string) (*entity.MasterMosqueProfile, error)
	GetByIDs(ctx context.Context, mosqueIDs []uuid.UUID) (map[uuid.UUID]entity.MasterMosqueProfile, error)
	ListVerifiedDirectory(ctx context.Context, filter entity.PublicDirectoryFilter) ([]entity.MasterMosqueProfile, int64, error)
	InvalidateCache(mosqueID uuid.UUID)
}

type cachedProfile struct {
	profile   entity.MasterMosqueProfile
	expiresAt time.Time
}

// TakmirDigitalDirectoryReader reads official mosque master profiles from `db_takmir` (read-only)
// with automatic HTTP fallback to `TAKMIR_AUTH_API_URL` and built-in complete demo profiles.
type TakmirDigitalDirectoryReader struct {
	pool       *pgxpool.Pool
	httpBase   string
	httpClient *http.Client
	cacheTTL   time.Duration

	mu    sync.RWMutex
	cache map[uuid.UUID]cachedProfile
}

// NewDirectoryReader constructs a TakmirDigitalDirectoryReader.
// `pool` may be nil; when nil, the reader automatically falls back to HTTP calls against `httpBaseURL`.
func NewDirectoryReader(pool *pgxpool.Pool, httpBaseURL string, cacheTTL time.Duration) *TakmirDigitalDirectoryReader {
	httpBaseURL = strings.TrimRight(strings.TrimSpace(httpBaseURL), "/")
	if httpBaseURL == "" {
		httpBaseURL = defaultBaseURL
	}
	if cacheTTL <= 0 {
		cacheTTL = 5 * time.Minute
	}
	return &TakmirDigitalDirectoryReader{
		pool:       pool,
		httpBase:   httpBaseURL,
		httpClient: &http.Client{Timeout: defaultTimeout},
		cacheTTL:   cacheTTL,
		cache:      make(map[uuid.UUID]cachedProfile),
	}
}

// DemoMasterProfile returns complete TakmirDigital-compatible metadata for the 2 deterministic demo tenants.
func DemoMasterProfile(mosqueID uuid.UUID) (entity.MasterMosqueProfile, bool) {
	demoVerifiedAt := time.Date(2026, 1, 15, 8, 0, 0, 0, time.UTC)
	switch mosqueID {
	case demoActiveID:
		simas := "01.4.11.05.01.000012"
		founded := 1978
		capVal := 1500
		lat := -6.178306
		lng := 106.631889
		verifiedAt := demoVerifiedAt
		publishedAt := demoVerifiedAt
		code := "LTMNU-MA-T2 367101100100001"
		qrEligible, publicURL := entity.ResolveMosqueQRMetadata(entity.DefaultTakmirDigitalPublicURL, code, "TERVERIFIKASI")
		return entity.MasterMosqueProfile{
			MosqueID:             demoActiveID,
			LTMNUCode:            code,
			MosqueName:           "Masjid Agung Al-Ikhlas (Demo)",
			PopularName:          "Masjid Al-Ikhlas Kisamaun",
			MosqueType:           "MASJID",
			SimasRegistered:      true,
			SimasNumber:          &simas,
			FoundedYear:          &founded,
			DistrictCode:         "367101",
			DistrictName:         "Tangerang",
			SubDistrictCode:      "3671011001",
			SubDistrictName:      "Sukarasa",
			FullAddress:          "Jl. Kisamaun No. 1, Kel. Sukarasa, Kec. Tangerang, Kota Tangerang",
			PostalCode:           "15111",
			Phone:                "021-5523100",
			Email:                "dkm@al-ikhlas.demo.id",
			GoogleMapsURL:        "https://maps.google.com/?q=-6.178306,106.631889",
			Latitude:             &lat,
			Longitude:            &lng,
			Typology:             "Masjid Jami",
			Capacity:             &capVal,
			KeNUanIdentity:       "Masjid Nahdlatul Ulama (LTMNU)",
			LandStatus:           "Wakaf Bersertifikat",
			BuildingStatus:       "Permanen",
			CompletionPercentage: 100,
			VerificationStatus:   "TERVERIFIKASI",
			PublicationStatus:    "DISETUJUI",
			VerifiedAt:           &verifiedAt,
			PublishedAt:          &publishedAt,
			LTMNUTier:            entity.ParseLTMNUTier(code, "TERVERIFIKASI", "DISETUJUI"),
			QREligible:           qrEligible,
			PublicProfileURL:     publicURL,
		}, true
	case demoPendingID:
		simas := "01.4.11.05.01.000045"
		founded := 1996
		capVal := 250
		lat := -6.176510
		lng := 106.630120
		verifiedAt := demoVerifiedAt
		code := "LTMNU-MU-T1 367101100200002"
		qrEligible, publicURL := entity.ResolveMosqueQRMetadata(entity.DefaultTakmirDigitalPublicURL, code, "TERVERIFIKASI")
		return entity.MasterMosqueProfile{
			MosqueID:             demoPendingID,
			LTMNUCode:            code,
			MosqueName:           "Musholla An-Nur (Demo)",
			PopularName:          "Musholla An-Nur Pasar Lama",
			MosqueType:           "MUSHOLLA",
			SimasRegistered:      true,
			SimasNumber:          &simas,
			FoundedYear:          &founded,
			DistrictCode:         "367101",
			DistrictName:         "Tangerang",
			SubDistrictCode:      "3671011002",
			SubDistrictName:      "Sukasari",
			FullAddress:          "Jl. Ki Samaun Gg. An-Nur No. 12, Kel. Sukasari, Kec. Tangerang, Kota Tangerang",
			PostalCode:           "15118",
			Phone:                "021-5523200",
			Email:                "takmir@annur.demo.id",
			GoogleMapsURL:        "https://maps.google.com/?q=-6.176510,106.630120",
			Latitude:             &lat,
			Longitude:            &lng,
			Typology:             "Musholla Lingkungan",
			Capacity:             &capVal,
			KeNUanIdentity:       "Musholla Nahdlatul Ulama (LTMNU)",
			LandStatus:           "Wakaf",
			BuildingStatus:       "Permanen",
			CompletionPercentage: 95,
			VerificationStatus:   "TERVERIFIKASI",
			PublicationStatus:    "MENUNGGU_PERSETUJUAN",
			VerifiedAt:           &verifiedAt,
			PublishedAt:          nil,
			LTMNUTier:            entity.ParseLTMNUTier(code, "TERVERIFIKASI", "MENUNGGU_PERSETUJUAN"),
			QREligible:           qrEligible,
			PublicProfileURL:     publicURL,
		}, true
	default:
		return entity.MasterMosqueProfile{}, false
	}
}

func (r *TakmirDigitalDirectoryReader) InvalidateCache(mosqueID uuid.UUID) {
	r.mu.Lock()
	delete(r.cache, mosqueID)
	r.mu.Unlock()
}

func (r *TakmirDigitalDirectoryReader) GetByID(ctx context.Context, mosqueID uuid.UUID, fallbackCode string) (*entity.MasterMosqueProfile, error) {
	if dp, ok := DemoMasterProfile(mosqueID); ok {
		return &dp, nil
	}

	r.mu.RLock()
	if hit, ok := r.cache[mosqueID]; ok && time.Now().Before(hit.expiresAt) {
		r.mu.RUnlock()
		cp := hit.profile
		return &cp, nil
	}
	r.mu.RUnlock()

	if r.pool != nil {
		p, err := r.queryByID(ctx, mosqueID)
		if err == nil && p != nil {
			r.putCache(*p)
			return p, nil
		}
	}

	if code := strings.TrimSpace(fallbackCode); code != "" {
		p, err := r.fetchHTTPByCode(ctx, code, mosqueID)
		if err == nil && p != nil {
			r.putCache(*p)
			return p, nil
		}
	}

	return nil, pgx.ErrNoRows
}

func (r *TakmirDigitalDirectoryReader) GetByIDs(ctx context.Context, mosqueIDs []uuid.UUID) (map[uuid.UUID]entity.MasterMosqueProfile, error) {
	out := make(map[uuid.UUID]entity.MasterMosqueProfile, len(mosqueIDs))
	var missing []uuid.UUID

	now := time.Now()
	r.mu.RLock()
	for _, id := range mosqueIDs {
		if id == uuid.Nil {
			continue
		}
		if dp, ok := DemoMasterProfile(id); ok {
			out[id] = dp
			continue
		}
		if hit, ok := r.cache[id]; ok && now.Before(hit.expiresAt) {
			out[id] = hit.profile
			continue
		}
		missing = append(missing, id)
	}
	r.mu.RUnlock()

	if len(missing) == 0 || r.pool == nil {
		return out, nil
	}

	rows, err := r.pool.Query(ctx, baseSelectSQL+` WHERE m.id = ANY($1)`, missing)
	if err != nil {
		return out, nil // non-fatal: caller falls back to tenant_configs cached metadata
	}
	defer rows.Close()

	for rows.Next() {
		p, err := scanMasterProfile(rows)
		if err != nil {
			continue
		}
		out[p.MosqueID] = p
		r.putCache(p)
	}
	return out, nil
}

func (r *TakmirDigitalDirectoryReader) ListVerifiedDirectory(
	ctx context.Context,
	filter entity.PublicDirectoryFilter,
) ([]entity.MasterMosqueProfile, int64, error) {
	if filter.Page <= 0 {
		filter.Page = 1
	}
	if filter.Limit <= 0 {
		filter.Limit = 20
	}
	if filter.Limit > 100 {
		filter.Limit = 100
	}

	if r.pool != nil {
		return r.queryVerifiedDirectory(ctx, filter)
	}
	return r.fetchHTTPVerifiedDirectory(ctx, filter)
}

const baseSelectSQL = `
SELECT
	m.id,
	COALESCE(m.ltmnu_code, ''),
	COALESCE(m.name, ''),
	COALESCE(m.popular_name, ''),
	COALESCE(m.type::text, 'MASJID'),
	COALESCE(m.simas_registered, false),
	m.simas_number,
	m.founded_year,
	COALESCE(m.district_code, ''),
	COALESCE(d.name, ''),
	COALESCE(m.sub_district_code, ''),
	COALESCE(sd.name, ''),
	COALESCE(m.full_address, ''),
	COALESCE(m.postal_code, ''),
	COALESCE(m.phone, ''),
	COALESCE(m.email, ''),
	COALESCE(m.google_maps_url, ''),
	m.latitude,
	m.longitude,
	COALESCE(m.typology, ''),
	m.capacity,
	COALESCE(m.ke_nuan_identity, ''),
	COALESCE(m.land_status, ''),
	COALESCE(m.building_status, ''),
	COALESCE(m.completion_percentage, 0),
	COALESCE(m.verification_status::text, ''),
	COALESCE(m.publication_status::text, ''),
	m.verified_at,
	m.published_at
FROM mosques m
LEFT JOIN districts d ON d.code = m.district_code
LEFT JOIN sub_districts sd ON sd.code = m.sub_district_code
`

func (r *TakmirDigitalDirectoryReader) queryByID(ctx context.Context, mosqueID uuid.UUID) (*entity.MasterMosqueProfile, error) {
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	row := r.pool.QueryRow(qCtx, baseSelectSQL+` WHERE m.id = $1 LIMIT 1`, mosqueID)
	p, err := scanMasterProfileRow(row)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *TakmirDigitalDirectoryReader) queryVerifiedDirectory(
	ctx context.Context,
	filter entity.PublicDirectoryFilter,
) ([]entity.MasterMosqueProfile, int64, error) {
	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	search := strings.TrimSpace(filter.Search)
	districtCode := strings.TrimSpace(filter.DistrictCode)
	mType := strings.ToUpper(strings.TrimSpace(filter.Type))
	offset := (filter.Page - 1) * filter.Limit

	const whereClause = `
		WHERE m.verification_status = 'TERVERIFIKASI'
		  AND m.publication_status = 'DISETUJUI'
		  AND ($1 = '' OR m.district_code = $1)
		  AND ($2 = '' OR m.type::text = $2)
		  AND (
			  $3 = ''
			  OR m.name ILIKE '%' || $3 || '%'
			  OR COALESCE(m.popular_name, '') ILIKE '%' || $3 || '%'
			  OR m.ltmnu_code ILIKE '%' || $3 || '%'
			  OR m.full_address ILIKE '%' || $3 || '%'
			  OR COALESCE(d.name, '') ILIKE '%' || $3 || '%'
			  OR COALESCE(sd.name, '') ILIKE '%' || $3 || '%'
		  )
	`

	var total int64
	countSQL := `
		SELECT COUNT(*)
		FROM mosques m
		LEFT JOIN districts d ON d.code = m.district_code
		LEFT JOIN sub_districts sd ON sd.code = m.sub_district_code
	` + whereClause
	if err := r.pool.QueryRow(qCtx, countSQL, districtCode, mType, search).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count verified mosques: %w", err)
	}

	listSQL := baseSelectSQL + whereClause + ` ORDER BY m.name ASC LIMIT $4 OFFSET $5`
	rows, err := r.pool.Query(qCtx, listSQL, districtCode, mType, search, filter.Limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list verified mosques: %w", err)
	}
	defer rows.Close()

	items := make([]entity.MasterMosqueProfile, 0, filter.Limit)
	for rows.Next() {
		p, err := scanMasterProfile(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *TakmirDigitalDirectoryReader) fetchHTTPByCode(ctx context.Context, code string, fallbackID uuid.UUID) (*entity.MasterMosqueProfile, error) {
	endpoint := fmt.Sprintf("%s/api/public/mosques/%s", r.httpBase, url.PathEscape(code))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("takmir http %d", resp.StatusCode)
	}
	var root map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&root); err != nil {
		return nil, err
	}
	node := unwrapNode(root)
	p := parseMasterProfileFromMap(node, fallbackID)
	if p.MosqueID == uuid.Nil {
		return nil, errors.New("missing mosque id")
	}
	return &p, nil
}

func (r *TakmirDigitalDirectoryReader) fetchHTTPVerifiedDirectory(
	ctx context.Context,
	filter entity.PublicDirectoryFilter,
) ([]entity.MasterMosqueProfile, int64, error) {
	q := url.Values{}
	q.Set("page", fmt.Sprintf("%d", filter.Page))
	q.Set("limit", fmt.Sprintf("%d", filter.Limit))
	if s := strings.TrimSpace(filter.Search); s != "" {
		q.Set("search", s)
	}
	if d := strings.TrimSpace(filter.DistrictCode); d != "" {
		q.Set("districtCode", d)
	}
	if t := strings.ToUpper(strings.TrimSpace(filter.Type)); t != "" {
		q.Set("type", t)
	}

	endpoint := fmt.Sprintf("%s/api/public/directory?%s", r.httpBase, q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("takmir directory http %d", resp.StatusCode)
	}

	var root map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&root); err != nil {
		return nil, 0, err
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

	items := make([]entity.MasterMosqueProfile, 0, len(rawItems))
	for _, raw := range rawItems {
		if m, ok := raw.(map[string]any); ok {
			p := parseMasterProfileFromMap(m, uuid.Nil)
			if p.MosqueID == uuid.Nil {
				continue
			}
			if p.VerificationStatus == "" {
				p.VerificationStatus = "TERVERIFIKASI"
			}
			if p.PublicationStatus == "" {
				p.PublicationStatus = "DISETUJUI"
			}
			items = append(items, p)
		}
	}

	total := int64(len(items))
	if t := extractInt(container, "total", "totalItems", "count"); t > 0 {
		total = int64(t)
	}
	return items, total, nil
}

func parseMasterProfileFromMap(m map[string]any, fallbackID uuid.UUID) entity.MasterMosqueProfile {
	id, err := uuid.Parse(extractStr(m, "id", "mosqueId", "mosque_id"))
	if err != nil || id == uuid.Nil {
		id = fallbackID
	}
	districtCode := extractStr(m, "districtCode", "district_code")
	districtName := extractStr(m, "districtName", "district_name")
	if dMap, ok := m["district"].(map[string]any); ok {
		if districtCode == "" {
			districtCode = extractStr(dMap, "code")
		}
		if districtName == "" {
			districtName = extractStr(dMap, "name")
		}
	}
	subCode := extractStr(m, "subDistrictCode", "sub_district_code")
	subName := extractStr(m, "subDistrictName", "sub_district_name")
	if sdMap, ok := m["subDistrict"].(map[string]any); ok {
		if subCode == "" {
			subCode = extractStr(sdMap, "code")
		}
		if subName == "" {
			subName = extractStr(sdMap, "name")
		}
	}

	var simasNum *string
	if s := extractStr(m, "simasNumber", "simas_number"); s != "" {
		simasNum = &s
	}
	var foundedYear *int
	if y := extractInt(m, "foundedYear", "founded_year"); y > 0 {
		foundedYear = &y
	}
	var capacity *int
	if c := extractInt(m, "capacity"); c > 0 {
		capacity = &c
	}
	simasReg, _ := m["simasRegistered"].(bool)
	if !simasReg {
		simasReg, _ = m["simas_registered"].(bool)
	}
	mType := strings.ToUpper(extractStr(m, "type", "mosqueType", "mosque_type"))
	if mType == "" {
		mType = "MASJID"
	}

	return entity.MasterMosqueProfile{
		MosqueID:             id,
		LTMNUCode:            extractStr(m, "ltmnuCode", "ltmnu_code", "code"),
		MosqueName:           extractStr(m, "name", "mosqueName", "mosque_name"),
		PopularName:          extractStr(m, "popularName", "popular_name"),
		MosqueType:           mType,
		SimasRegistered:      simasReg,
		SimasNumber:          simasNum,
		FoundedYear:          foundedYear,
		DistrictCode:         districtCode,
		DistrictName:         districtName,
		SubDistrictCode:      subCode,
		SubDistrictName:      subName,
		FullAddress:          extractStr(m, "fullAddress", "full_address", "address"),
		PostalCode:           extractStr(m, "postalCode", "postal_code"),
		Phone:                extractStr(m, "phone"),
		Email:                extractStr(m, "email"),
		GoogleMapsURL:        extractStr(m, "googleMapsUrl", "google_maps_url"),
		Latitude:             extractFloatPtr(m, "latitude", "lat"),
		Longitude:            extractFloatPtr(m, "longitude", "lng", "lon"),
		Typology:             extractStr(m, "typology"),
		Capacity:             capacity,
		KeNUanIdentity:       extractStr(m, "keNuanIdentity", "ke_nuan_identity"),
		LandStatus:           extractStr(m, "landStatus", "land_status"),
		BuildingStatus:       extractStr(m, "buildingStatus", "building_status"),
		CompletionPercentage: extractInt(m, "completionPercentage", "completion_percentage"),
		VerificationStatus:   extractStr(m, "verificationStatus", "verification_status"),
		PublicationStatus:    extractStr(m, "publicationStatus", "publication_status"),
		VerifiedAt:           extractTimePtr(m, "verifiedAt", "verified_at"),
		PublishedAt:          extractTimePtr(m, "publishedAt", "published_at"),
	}
}

func extractTimePtr(m map[string]any, keys ...string) *time.Time {
	for _, k := range keys {
		raw := extractStr(m, k)
		if raw == "" {
			continue
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, raw); err == nil {
				u := t.UTC()
				return &u
			}
		}
	}
	return nil
}

func scanMasterProfile(rows pgx.Rows) (entity.MasterMosqueProfile, error) {
	return scanMasterProfileRow(rows)
}

func scanMasterProfileRow(row pgx.Row) (entity.MasterMosqueProfile, error) {
	var p entity.MasterMosqueProfile
	err := row.Scan(
		&p.MosqueID,
		&p.LTMNUCode,
		&p.MosqueName,
		&p.PopularName,
		&p.MosqueType,
		&p.SimasRegistered,
		&p.SimasNumber,
		&p.FoundedYear,
		&p.DistrictCode,
		&p.DistrictName,
		&p.SubDistrictCode,
		&p.SubDistrictName,
		&p.FullAddress,
		&p.PostalCode,
		&p.Phone,
		&p.Email,
		&p.GoogleMapsURL,
		&p.Latitude,
		&p.Longitude,
		&p.Typology,
		&p.Capacity,
		&p.KeNUanIdentity,
		&p.LandStatus,
		&p.BuildingStatus,
		&p.CompletionPercentage,
		&p.VerificationStatus,
		&p.PublicationStatus,
		&p.VerifiedAt,
		&p.PublishedAt,
	)
	return p, err
}

func (r *TakmirDigitalDirectoryReader) putCache(p entity.MasterMosqueProfile) {
	r.mu.Lock()
	r.cache[p.MosqueID] = cachedProfile{profile: p, expiresAt: time.Now().Add(r.cacheTTL)}
	r.mu.Unlock()
}
