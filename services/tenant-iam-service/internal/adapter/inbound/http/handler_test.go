package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
	httpadapter "github.com/masjidfin/backend/services/tenant-iam-service/internal/adapter/inbound/http"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/adapter/outbound/takmir"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

type httpStubRepo struct {
	configs map[uuid.UUID]entity.TenantConfig
	members map[uuid.UUID]map[uuid.UUID]entity.FinanceMember
}

func (r *httpStubRepo) ActivateTenant(_ context.Context, cfg entity.TenantConfig, _ entity.FinanceMember, _ entity.Subscription, _ []byte) (*entity.TenantConfig, error) {
	r.configs[cfg.TenantID] = cfg
	return &cfg, nil
}
func (r *httpStubRepo) GetTenantConfig(ctx context.Context) (*entity.TenantConfig, error) {
	tid, _ := tenantctx.TenantID(ctx)
	cfg, ok := r.configs[tid]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	return &cfg, nil
}
func (r *httpStubRepo) GetTenantBySlug(_ context.Context, slug string) (*entity.TenantConfig, error) {
	for _, c := range r.configs {
		if c.Slug == slug {
			cp := c
			return &cp, nil
		}
	}
	return nil, domain.ErrTenantNotFound
}
func (r *httpStubRepo) UpdateTenantConfig(_ context.Context, cfg entity.TenantConfig) (*entity.TenantConfig, error) {
	r.configs[cfg.TenantID] = cfg
	return &cfg, nil
}
func (r *httpStubRepo) ListMembers(context.Context) ([]entity.FinanceMember, error) { return nil, nil }
func (r *httpStubRepo) GetMember(ctx context.Context, userID uuid.UUID) (*entity.FinanceMember, error) {
	tid, _ := tenantctx.TenantID(ctx)
	if r.members != nil {
		if m, ok := r.members[tid][userID]; ok {
			cp := m
			return &cp, nil
		}
	}
	return nil, domain.ErrMemberNotFound
}
func (r *httpStubRepo) UpsertMember(_ context.Context, m entity.FinanceMember) (*entity.FinanceMember, error) {
	return &m, nil
}
func (r *httpStubRepo) ListTenants(_ context.Context, _ entity.TenantListFilter) (*entity.TenantListResult, error) {
	items := make([]entity.TenantConfig, 0, len(r.configs))
	for _, c := range r.configs {
		items = append(items, c)
	}
	return &entity.TenantListResult{Items: items, Page: 1, Limit: 20, Total: int64(len(items)), TotalPages: 1}, nil
}
func (r *httpStubRepo) GetTenantByID(_ context.Context, id uuid.UUID) (*entity.TenantConfig, error) {
	cfg, ok := r.configs[id]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	cp := cfg
	return &cp, nil
}
func (r *httpStubRepo) UpdateTenantStatus(_ context.Context, id uuid.UUID, st entity.TenantStatus) (*entity.TenantConfig, error) {
	cfg, ok := r.configs[id]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	cfg.Status = st
	r.configs[id] = cfg
	cp := cfg
	return &cp, nil
}
func (r *httpStubRepo) UpsertMosqueMetadata(_ context.Context, meta entity.MosqueMetadata) (*entity.TenantConfig, error) {
	cfg := entity.TenantConfig{
		TenantID:   meta.TenantID,
		Slug:       meta.Slug,
		MosqueName: meta.MosqueName,
		MosqueType: meta.MosqueType,
		Status:     entity.TenantStatusPending,
	}
	r.configs[meta.TenantID] = cfg
	return &cfg, nil
}
func (r *httpStubRepo) GetAdoptionStats(_ context.Context) ([]entity.RegionAdoptionStat, error) {
	return []entity.RegionAdoptionStat{}, nil
}
func (r *httpStubRepo) CreateSubscriptionUpgradeRequest(_ context.Context, req entity.SubscriptionUpgradeRequest, _ []byte) (*entity.SubscriptionUpgradeRequest, error) {
	return &req, nil
}

type httpStubDir struct {
	records []takmir.MosqueRecord
}

func (d *httpStubDir) ListDirectory(context.Context, int, int) (*takmir.DirectoryPage, error) {
	return &takmir.DirectoryPage{Items: d.records}, nil
}
func (d *httpStubDir) ListAllDirectory(context.Context) ([]takmir.MosqueRecord, error) {
	return d.records, nil
}
func (d *httpStubDir) GetMosqueByCode(context.Context, string) (*takmir.MosqueRecord, error) {
	return &d.records[0], nil
}

func withRoleMW(role string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := tenantctx.WithRole(tenantctx.WithUserID(r.Context(), uuid.Must(uuid.NewV7())), role)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func TestSuperAdminTenantHTTPEndpoints(t *testing.T) {
	mosqueID := uuid.Must(uuid.NewV7())
	repo := &httpStubRepo{configs: make(map[uuid.UUID]entity.TenantConfig)}
	dir := &httpStubDir{
		records: []takmir.MosqueRecord{
			{ID: mosqueID, Name: "Masjid Agung Al-Ittihad", Code: "LTMNU-TNG-001", Type: "MASJID"},
		},
	}
	uc := usecase.NewTenantUseCase(repo).WithDirectoryClient(dir)
	handler := httpadapter.NewHandler(uc, nil)

	adminRouter := handler.Router(withRoleMW(tenantctx.RoleSuperAdmin))
	userRouter := handler.Router(withRoleMW(tenantctx.RolePengurusMasjid))

	// 1. Non-SUPER_ADMIN blocked with 403
	rec403 := httptest.NewRecorder()
	userRouter.ServeHTTP(rec403, httptest.NewRequest(http.MethodGet, "/api/v1/tenants", nil))
	if rec403.Code != http.StatusForbidden {
		t.Fatalf("non-admin GET /api/v1/tenants = %d, want 403", rec403.Code)
	}

	// 2. POST /api/v1/tenants/sync
	recSync := httptest.NewRecorder()
	adminRouter.ServeHTTP(recSync, httptest.NewRequest(http.MethodPost, "/api/v1/tenants/sync", nil))
	if recSync.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/tenants/sync = %d, body = %s", recSync.Code, recSync.Body.String())
	}

	// 3. GET /api/v1/tenants
	recList := httptest.NewRecorder()
	adminRouter.ServeHTTP(recList, httptest.NewRequest(http.MethodGet, "/api/v1/tenants?page=1&limit=10", nil))
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tenants = %d, body = %s", recList.Code, recList.Body.String())
	}

	// 4. GET /api/v1/tenants/{id}
	recGet := httptest.NewRecorder()
	adminRouter.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/"+mosqueID.String(), nil))
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tenants/{id} = %d, body = %s", recGet.Code, recGet.Body.String())
	}

	// 5. PATCH /api/v1/tenants/{id}/status -> ACTIVE
	body, _ := json.Marshal(map[string]string{"status": "ACTIVE"})
	recStatus := httptest.NewRecorder()
	adminRouter.ServeHTTP(recStatus, httptest.NewRequest(http.MethodPatch, "/api/v1/tenants/"+mosqueID.String()+"/status", bytes.NewReader(body)))
	if recStatus.Code != http.StatusOK {
		t.Fatalf("PATCH /api/v1/tenants/{id}/status = %d, body = %s", recStatus.Code, recStatus.Body.String())
	}

	// 6. Invalid UUID -> 400
	recBadID := httptest.NewRecorder()
	adminRouter.ServeHTTP(recBadID, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/not-a-uuid", nil))
	if recBadID.Code != http.StatusBadRequest {
		t.Fatalf("invalid UUID status = %d, want 400", recBadID.Code)
	}
}

func TestSessionAndPublicIdentityHTTPEndpoints(t *testing.T) {
	mosqueID := uuid.Must(uuid.NewV7())
	unactivatedID := uuid.Must(uuid.NewV7())
	userID := uuid.Must(uuid.NewV7())

	repo := &httpStubRepo{
		configs: map[uuid.UUID]entity.TenantConfig{
			mosqueID: {
				TenantID:   mosqueID,
				Slug:       "masjid-al-ikhlas",
				MosqueName: "Masjid Jami Al-Ikhlas",
				MosqueType: "MASJID",
				Region:     "Tangerang",
				Status:     entity.TenantStatusActive,
			},
		},
	}
	uc := usecase.NewTenantUseCase(repo)
	handler := httpadapter.NewHandler(uc, nil)

	// Auth middleware that always returns 401 — proves /api/v1/public/{slug}/identity bypasses auth.
	rejectAuth := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
	}
	publicRouter := handler.Router(rejectAuth)

	recPub := httptest.NewRecorder()
	publicRouter.ServeHTTP(recPub, httptest.NewRequest(http.MethodGet, "/api/v1/public/masjid-al-ikhlas/identity", nil))
	if recPub.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/public/masjid-al-ikhlas/identity = %d, body = %s", recPub.Code, recPub.Body.String())
	}
	var pubResp struct {
		Success bool                        `json:"success"`
		Data    entity.PublicTenantIdentity `json:"data"`
	}
	if err := json.Unmarshal(recPub.Body.Bytes(), &pubResp); err != nil {
		t.Fatalf("decode public identity response: %v", err)
	}
	if !pubResp.Success || pubResp.Data.MosqueName != "Masjid Jami Al-Ikhlas" || pubResp.Data.Region != "Tangerang" {
		t.Fatalf("unexpected public identity payload: %+v", pubResp)
	}

	// Unknown slug -> 404
	rec404 := httptest.NewRecorder()
	publicRouter.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v1/public/masjid-unknown/identity", nil))
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("unknown slug status = %d, want 404", rec404.Code)
	}

	// GET /api/v1/tenants/session for PENGURUS_MASJID needing onboarding -> 200 OK with onboarding_required=true
	onboardingRouter := handler.Router(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := tenantctx.WithUserID(r.Context(), userID)
			ctx = tenantctx.WithTenantID(ctx, unactivatedID)
			ctx = tenantctx.WithRole(ctx, tenantctx.RolePengurusMasjid)
			ctx = tenantctx.WithActorProfile(ctx, tenantctx.ActorProfile{
				ID: userID, Name: "Takmir Baru", Email: "takmir@masjid.id", Username: "takmir_baru", Role: tenantctx.RolePengurusMasjid, MosqueID: &unactivatedID,
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	})

	recSess := httptest.NewRecorder()
	onboardingRouter.ServeHTTP(recSess, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/session", nil))
	if recSess.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tenants/session = %d, body = %s", recSess.Code, recSess.Body.String())
	}
	var sessResp struct {
		Success bool                  `json:"success"`
		Data    entity.SessionContext `json:"data"`
	}
	if err := json.Unmarshal(recSess.Body.Bytes(), &sessResp); err != nil {
		t.Fatalf("decode session response: %v", err)
	}
	if !sessResp.Success || !sessResp.Data.OnboardingRequired || sessResp.Data.EffectiveRole != "OWNER" || sessResp.Data.User.Username != "takmir_baru" {
		t.Fatalf("unexpected session payload: %+v", sessResp)
	}
}

type stubMasterReader struct {
	profiles    map[uuid.UUID]entity.MasterMosqueProfile
	invalidated []uuid.UUID
}

func (s *stubMasterReader) GetByID(_ context.Context, id uuid.UUID, _ string) (*entity.MasterMosqueProfile, error) {
	if dp, ok := takmir.DemoMasterProfile(id); ok {
		return &dp, nil
	}
	if p, ok := s.profiles[id]; ok {
		cp := p
		return &cp, nil
	}
	return nil, domain.ErrTenantNotFound
}
func (s *stubMasterReader) GetByIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]entity.MasterMosqueProfile, error) {
	out := make(map[uuid.UUID]entity.MasterMosqueProfile)
	for _, id := range ids {
		if dp, ok := takmir.DemoMasterProfile(id); ok {
			out[id] = dp
			continue
		}
		if p, ok := s.profiles[id]; ok {
			out[id] = p
		}
	}
	return out, nil
}
func (s *stubMasterReader) ListVerifiedDirectory(_ context.Context, filter entity.PublicDirectoryFilter) ([]entity.MasterMosqueProfile, int64, error) {
	var out []entity.MasterMosqueProfile
	for _, p := range s.profiles {
		if p.VerificationStatus != "TERVERIFIKASI" || p.PublicationStatus != "DISETUJUI" {
			continue
		}
		if filter.Type != "" && !strings.EqualFold(p.MosqueType, filter.Type) {
			continue
		}
		if filter.DistrictCode != "" && p.DistrictCode != filter.DistrictCode {
			continue
		}
		if filter.Search != "" && !strings.Contains(strings.ToLower(p.MosqueName+" "+p.LTMNUCode), strings.ToLower(filter.Search)) {
			continue
		}
		out = append(out, p)
	}
	return out, int64(len(out)), nil
}
func (s *stubMasterReader) InvalidateCache(id uuid.UUID) {
	s.invalidated = append(s.invalidated, id)
}

func TestEnrichedProfileRBACAndPublicDirectory(t *testing.T) {
	demoID := usecase.DemoActiveTenantID
	ownerID := uuid.Must(uuid.NewV7())
	treasurerID := uuid.Must(uuid.NewV7())
	staffID := uuid.Must(uuid.NewV7())

	otherMosqueID := uuid.Must(uuid.NewV7())
	otherMushollaID := uuid.Must(uuid.NewV7())

	repo := &httpStubRepo{
		configs: map[uuid.UUID]entity.TenantConfig{
			demoID: {
				TenantID:                  demoID,
				Slug:                      usecase.DemoActiveTenantSlug,
				Timezone:                  "Asia/Jakarta",
				ApprovalThreshold:         1_000_000,
				PublicTransparencyEnabled: true,
				Status:                    entity.TenantStatusActive,
				PlanCode:                  "PRO",
				SubscriptionStatus:        "ACTIVE",
			},
			otherMosqueID: {
				TenantID:                  otherMosqueID,
				Slug:                      "masjid-cibodas",
				Status:                    entity.TenantStatusActive,
				PublicTransparencyEnabled: true,
			},
		},
		members: map[uuid.UUID]map[uuid.UUID]entity.FinanceMember{
			demoID: {
				ownerID:     {TenantID: demoID, UserID: ownerID, FinanceRole: entity.FinanceRoleOwner, IsActive: true},
				treasurerID: {TenantID: demoID, UserID: treasurerID, FinanceRole: entity.FinanceRoleTreasurer, IsActive: true},
				staffID:     {TenantID: demoID, UserID: staffID, FinanceRole: entity.FinanceRoleStaff, IsActive: true},
			},
		},
	}

	masterReader := &stubMasterReader{
		profiles: map[uuid.UUID]entity.MasterMosqueProfile{
			otherMosqueID: {
				MosqueID:           otherMosqueID,
				LTMNUCode:          "T1-36.71.09.1001-M-00010",
				MosqueName:         "Masjid Jami Cibodas",
				MosqueType:         "MASJID",
				DistrictCode:       "36.71.09",
				DistrictName:       "Cibodas",
				Phone:              "081299999999",
				Email:              "private@cibodas.id",
				VerificationStatus: "TERVERIFIKASI",
				PublicationStatus:  "DISETUJUI",
			},
			otherMushollaID: {
				MosqueID:           otherMushollaID,
				LTMNUCode:          "T1-36.71.01.1003-S-00020",
				MosqueName:         "Musholla Al-Falah",
				MosqueType:         "MUSHOLLA",
				DistrictCode:       "36.71.01",
				DistrictName:       "Tangerang",
				Phone:              "081288888888",
				Email:              "private@alfalah.id",
				VerificationStatus: "TERVERIFIKASI",
				PublicationStatus:  "DISETUJUI",
			},
		},
	}

	uc := usecase.NewTenantUseCase(repo).WithMasterReader(masterReader)
	handler := httpadapter.NewHandler(uc, nil)

	var currentUserID uuid.UUID
	router := handler.Router(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := tenantctx.WithTenantID(tenantctx.WithUserID(r.Context(), currentUserID), demoID)
			ctx = tenantctx.WithRole(ctx, tenantctx.RolePengurusMasjid)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	})

	// 1. GET /api/v1/tenants/me returns complete EnrichedTenantProfile for demo tenant
	currentUserID = ownerID
	recMe := httptest.NewRecorder()
	router.ServeHTTP(recMe, httptest.NewRequest(http.MethodGet, "/api/v1/tenants/me", nil))
	if recMe.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tenants/me = %d, body = %s", recMe.Code, recMe.Body.String())
	}
	var meResp struct {
		Success bool                         `json:"success"`
		Data    entity.EnrichedTenantProfile `json:"data"`
	}
	if err := json.Unmarshal(recMe.Body.Bytes(), &meResp); err != nil {
		t.Fatalf("decode me: %v", err)
	}
	if meResp.Data.LTMNUCode != "LTMNU-MA-T2 367101100100001" || meResp.Data.MosqueName != "Masjid Agung Al-Ikhlas (Demo)" ||
		meResp.Data.DistrictCode != "367101" || meResp.Data.DistrictName != "Tangerang" ||
		meResp.Data.SubDistrictCode != "3671011001" || meResp.Data.SubDistrictName != "Sukarasa" ||
		!meResp.Data.SimasRegistered || meResp.Data.VerificationStatus != "TERVERIFIKASI" ||
		meResp.Data.CompletionPercentage != 100 || meResp.Data.LTMNUTier != "T2" ||
		!meResp.Data.QREligible || meResp.Data.PublicProfileURL != "https://takmirdigital.ltmnukotatangerang.com/profil/LTMNU-MA-T2%20367101100100001" ||
		meResp.Data.VerifiedAt == nil || meResp.Data.PublishedAt == nil {
		t.Fatalf("unexpected enriched demo profile: %+v", meResp.Data)
	}

	// 2. PATCH /api/v1/tenants/me/config rejects STAFF & TREASURER with 403 FORBIDDEN_ROLE
	for _, uid := range []uuid.UUID{staffID, treasurerID} {
		currentUserID = uid
		rec403 := httptest.NewRecorder()
		router.ServeHTTP(rec403, httptest.NewRequest(http.MethodPatch, "/api/v1/tenants/me/config", bytes.NewBufferString(`{"approval_threshold":2000000}`)))
		if rec403.Code != http.StatusForbidden {
			t.Fatalf("PATCH /me/config for non-OWNER = %d, want 403", rec403.Code)
		}
	}

	// 3. PATCH /api/v1/tenants/me/config succeeds for OWNER and still returns full EnrichedTenantProfile
	currentUserID = ownerID
	recPatch := httptest.NewRecorder()
	router.ServeHTTP(recPatch, httptest.NewRequest(http.MethodPatch, "/api/v1/tenants/me/config", bytes.NewBufferString(`{"approval_threshold":2500000}`)))
	if recPatch.Code != http.StatusOK {
		t.Fatalf("PATCH /me/config OWNER = %d, body = %s", recPatch.Code, recPatch.Body.String())
	}
	var patchResp struct {
		Success bool                         `json:"success"`
		Data    entity.EnrichedTenantProfile `json:"data"`
	}
	if err := json.Unmarshal(recPatch.Body.Bytes(), &patchResp); err != nil {
		t.Fatalf("decode patch: %v", err)
	}
	if patchResp.Data.ApprovalThreshold != 2_500_000 || patchResp.Data.MosqueName != "Masjid Agung Al-Ikhlas (Demo)" || patchResp.Data.FullAddress == "" {
		t.Fatalf("expected enriched profile preserved after PATCH, got: %+v", patchResp.Data)
	}

	// 4. POST /api/v1/tenants/me/refresh-master invalidates cache
	recRef := httptest.NewRecorder()
	router.ServeHTTP(recRef, httptest.NewRequest(http.MethodPost, "/api/v1/tenants/me/refresh-master", nil))
	if recRef.Code != http.StatusOK || len(masterReader.invalidated) != 1 || masterReader.invalidated[0] != demoID {
		t.Fatalf("POST /me/refresh-master = %d, invalidated=%v", recRef.Code, masterReader.invalidated)
	}

	// 5. GET /api/v1/public/directory filters by type & district_code and never leaks phone/email PII
	recDir := httptest.NewRecorder()
	router.ServeHTTP(recDir, httptest.NewRequest(http.MethodGet, "/api/v1/public/directory?type=MASJID&district_code=36.71.09", nil))
	if recDir.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/public/directory = %d, body = %s", recDir.Code, recDir.Body.String())
	}
	bodyStr := recDir.Body.String()
	if strings.Contains(bodyStr, "081299999999") || strings.Contains(bodyStr, "private@cibodas.id") {
		t.Fatalf("public directory leaked private phone/email PII: %s", bodyStr)
	}
	var dirResp struct {
		Success bool                         `json:"success"`
		Data    entity.PublicDirectoryResult `json:"data"`
	}
	if err := json.Unmarshal(recDir.Body.Bytes(), &dirResp); err != nil {
		t.Fatalf("decode public directory: %v", err)
	}
	if len(dirResp.Data.Items) != 1 || dirResp.Data.Items[0].Slug != "masjid-cibodas" ||
		!dirResp.Data.Items[0].PublicTransparencyEnabled || !dirResp.Data.Items[0].QREligible ||
		dirResp.Data.Items[0].LTMNUTier != "T2" || dirResp.Data.Items[0].PublicProfileURL == "" {
		t.Fatalf("unexpected public directory items: %+v", dirResp.Data)
	}
}
