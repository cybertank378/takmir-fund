package usecase_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/adapter/outbound/takmir"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

type memRepo struct {
	configs         map[uuid.UUID]entity.TenantConfig
	members         map[uuid.UUID]map[uuid.UUID]entity.FinanceMember
	upgradeRequests []entity.SubscriptionUpgradeRequest
	events          [][]byte
}

func newMemRepo() *memRepo {
	return &memRepo{
		configs: make(map[uuid.UUID]entity.TenantConfig),
		members: make(map[uuid.UUID]map[uuid.UUID]entity.FinanceMember),
	}
}

func (r *memRepo) ActivateTenant(ctx context.Context, cfg entity.TenantConfig, owner entity.FinanceMember, _ entity.Subscription, payload []byte) (*entity.TenantConfig, error) {
	if _, exists := r.configs[cfg.TenantID]; exists {
		return nil, domain.ErrTenantAlreadyActive
	}
	r.configs[cfg.TenantID] = cfg
	r.members[cfg.TenantID] = map[uuid.UUID]entity.FinanceMember{owner.UserID: owner}
	r.events = append(r.events, payload)
	cp := cfg
	return &cp, nil
}

func (r *memRepo) GetTenantConfig(ctx context.Context) (*entity.TenantConfig, error) {
	tid, _ := tenantctx.TenantID(ctx)
	cfg, ok := r.configs[tid]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	return &cfg, nil
}

func (r *memRepo) GetTenantBySlug(_ context.Context, slug string) (*entity.TenantConfig, error) {
	for _, cfg := range r.configs {
		if cfg.Slug == slug {
			cp := cfg
			return &cp, nil
		}
	}
	return nil, domain.ErrTenantNotFound
}

func (r *memRepo) GetTenantByCustomDomain(_ context.Context, customDomain string) (*entity.TenantConfig, error) {
	for _, cfg := range r.configs {
		if cfg.CustomDomain != nil && strings.EqualFold(*cfg.CustomDomain, customDomain) && cfg.CustomDomainStatus == string(entity.CustomDomainVerified) {
			cp := cfg
			return &cp, nil
		}
	}
	return nil, domain.ErrDomainNotVerified
}

func (r *memRepo) UpdateCustomDomainState(_ context.Context, tenantID uuid.UUID, customDomain *string, status string, verifyToken *string, verifiedAt *time.Time) (*entity.TenantConfig, error) {
	cfg, ok := r.configs[tenantID]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	cfg.CustomDomain = customDomain
	cfg.CustomDomainStatus = status
	cfg.CustomDomainVerifyToken = verifyToken
	cfg.CustomDomainVerifiedAt = verifiedAt
	r.configs[tenantID] = cfg
	cp := cfg
	return &cp, nil
}

func (r *memRepo) UpdateTenantConfig(ctx context.Context, cfg entity.TenantConfig) (*entity.TenantConfig, error) {
	r.configs[cfg.TenantID] = cfg
	cp := cfg
	return &cp, nil
}

func (r *memRepo) ListMembers(ctx context.Context) ([]entity.FinanceMember, error) {
	tid, _ := tenantctx.TenantID(ctx)
	var out []entity.FinanceMember
	for _, m := range r.members[tid] {
		out = append(out, m)
	}
	return out, nil
}

func (r *memRepo) GetMember(ctx context.Context, userID uuid.UUID) (*entity.FinanceMember, error) {
	tid, _ := tenantctx.TenantID(ctx)
	m, ok := r.members[tid][userID]
	if !ok {
		return nil, domain.ErrMemberNotFound
	}
	return &m, nil
}

func (r *memRepo) UpsertMember(ctx context.Context, member entity.FinanceMember) (*entity.FinanceMember, error) {
	if r.members[member.TenantID] == nil {
		r.members[member.TenantID] = make(map[uuid.UUID]entity.FinanceMember)
	}
	r.members[member.TenantID][member.UserID] = member
	cp := member
	return &cp, nil
}

func (r *memRepo) ListTenants(_ context.Context, filter entity.TenantListFilter) (*entity.TenantListResult, error) {
	var items []entity.TenantConfig
	for _, cfg := range r.configs {
		if filter.Status != "" && string(cfg.Status) != filter.Status {
			continue
		}
		if filter.Search != "" {
			q := strings.ToLower(filter.Search)
			if !strings.Contains(strings.ToLower(cfg.Slug), q) && !strings.Contains(strings.ToLower(cfg.MosqueName), q) {
				continue
			}
		}
		items = append(items, cfg)
	}
	return &entity.TenantListResult{
		Items:      items,
		Page:       1,
		Limit:      20,
		Total:      int64(len(items)),
		TotalPages: 1,
	}, nil
}

func (r *memRepo) GetTenantByID(_ context.Context, tenantID uuid.UUID) (*entity.TenantConfig, error) {
	cfg, ok := r.configs[tenantID]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	cp := cfg
	return &cp, nil
}

func (r *memRepo) GetAdoptionStats(_ context.Context) ([]entity.RegionAdoptionStat, error) {
	byRegion := make(map[string]*entity.RegionAdoptionStat)
	for _, cfg := range r.configs {
		region := strings.TrimSpace(cfg.Region)
		if region == "" {
			region = "Belum Ditentukan"
		}
		st, ok := byRegion[region]
		if !ok {
			st = &entity.RegionAdoptionStat{Region: region}
			byRegion[region] = st
		}
		st.TotalTenants++
		switch strings.ToUpper(cfg.MosqueType) {
		case "MUSHOLLA", "MUSHOLA":
			st.MushollaCount++
		default:
			st.MasjidCount++
		}
		switch cfg.Status {
		case entity.TenantStatusActive:
			st.ActiveCount++
		case entity.TenantStatusPending:
			st.PendingCount++
		case entity.TenantStatusSuspended:
			st.SuspendedCount++
		}
		if cfg.PublicTransparencyEnabled {
			st.PublicTransparencyCount++
		}
	}
	out := make([]entity.RegionAdoptionStat, 0, len(byRegion))
	for _, v := range byRegion {
		out = append(out, *v)
	}
	return out, nil
}

func (r *memRepo) CreateSubscriptionUpgradeRequest(_ context.Context, req entity.SubscriptionUpgradeRequest, payload []byte) (*entity.SubscriptionUpgradeRequest, error) {
	r.upgradeRequests = append(r.upgradeRequests, req)
	if len(payload) > 0 {
		r.events = append(r.events, payload)
	}
	cp := req
	return &cp, nil
}

func (r *memRepo) ListMySubscriptionUpgrades(ctx context.Context) ([]entity.SubscriptionUpgradeRequest, error) {
	tid, _ := tenantctx.TenantID(ctx)
	var out []entity.SubscriptionUpgradeRequest
	for _, req := range r.upgradeRequests {
		if req.TenantID == tid {
			out = append(out, req)
		}
	}
	return out, nil
}

func (r *memRepo) ListSubscriptionUpgrades(_ context.Context, status string, page, limit int) (*entity.SubscriptionUpgradeListResult, error) {
	var items []entity.SubscriptionUpgradeRequest
	for _, req := range r.upgradeRequests {
		if status != "" && req.Status != status {
			continue
		}
		cp := req
		if cfg, ok := r.configs[req.TenantID]; ok {
			cp.MosqueName = cfg.MosqueName
			cp.Slug = cfg.Slug
		}
		items = append(items, cp)
	}
	return &entity.SubscriptionUpgradeListResult{
		Items:      items,
		Page:       page,
		Limit:      limit,
		Total:      int64(len(items)),
		TotalPages: 1,
	}, nil
}

func (r *memRepo) ReviewSubscriptionUpgrade(_ context.Context, requestID uuid.UUID, action string, reviewerID uuid.UUID, notes string) (*entity.SubscriptionUpgradeRequest, error) {
	for i := range r.upgradeRequests {
		if r.upgradeRequests[i].ID == requestID {
			if r.upgradeRequests[i].Status != "PENDING" {
				return nil, domain.ErrUpgradeAlreadyReviewed
			}
			r.upgradeRequests[i].ReviewedBy = &reviewerID
			r.upgradeRequests[i].ReviewNotes = notes
			if action == "APPROVE" {
				r.upgradeRequests[i].Status = "APPROVED"
				if cfg, ok := r.configs[r.upgradeRequests[i].TenantID]; ok {
					cfg.PlanCode = r.upgradeRequests[i].TargetPlan
					cfg.SubscriptionStatus = "ACTIVE"
					r.configs[r.upgradeRequests[i].TenantID] = cfg
				}
				r.events = append(r.events, []byte("masjidfin.tenant.subscription_updated"))
			} else {
				r.upgradeRequests[i].Status = "REJECTED"
			}
			cp := r.upgradeRequests[i]
			return &cp, nil
		}
	}
	return nil, domain.ErrUpgradeRequestNotFound
}

func (r *memRepo) UpsertTenantSubscription(_ context.Context, sub entity.Subscription) (*entity.Subscription, error) {
	cfg, ok := r.configs[sub.TenantID]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	cfg.PlanCode = sub.PlanCode
	cfg.SubscriptionStatus = sub.Status
	r.configs[sub.TenantID] = cfg
	r.events = append(r.events, []byte("masjidfin.tenant.subscription_updated"))
	return &sub, nil
}

func (r *memRepo) UpdateTenantStatus(_ context.Context, tenantID uuid.UUID, status entity.TenantStatus) (*entity.TenantConfig, error) {
	cfg, ok := r.configs[tenantID]
	if !ok {
		return nil, domain.ErrTenantNotFound
	}
	cfg.Status = status
	r.configs[tenantID] = cfg
	cp := cfg
	return &cp, nil
}

func (r *memRepo) UpsertMosqueMetadata(_ context.Context, meta entity.MosqueMetadata) (*entity.TenantConfig, error) {
	cfg, exists := r.configs[meta.TenantID]
	if !exists {
		cfg = entity.TenantConfig{
			TenantID: meta.TenantID,
			Slug:     meta.Slug,
			Status:   entity.TenantStatusPending,
		}
	}
	cfg.MosqueName = meta.MosqueName
	cfg.MosqueCode = meta.MosqueCode
	cfg.MosqueType = meta.MosqueType
	cfg.Address = meta.Address
	cfg.Region = meta.Region
	cfg.Latitude = meta.Latitude
	cfg.Longitude = meta.Longitude
	r.configs[meta.TenantID] = cfg
	cp := cfg
	return &cp, nil
}

type stubDirClient struct {
	records []takmir.MosqueRecord
}

func (s *stubDirClient) ListDirectory(context.Context, int, int) (*takmir.DirectoryPage, error) {
	return &takmir.DirectoryPage{Items: s.records, Page: 1, Limit: 50, Total: len(s.records), TotalPages: 1}, nil
}
func (s *stubDirClient) ListAllDirectory(context.Context) ([]takmir.MosqueRecord, error) {
	return s.records, nil
}
func (s *stubDirClient) GetMosqueByCode(context.Context, string) (*takmir.MosqueRecord, error) {
	return &s.records[0], nil
}

type stubInvalidator struct {
	invalidated []string
}

func (s *stubInvalidator) InvalidateSlug(_ context.Context, slug string) error {
	s.invalidated = append(s.invalidated, slug)
	return nil
}

func (s *stubInvalidator) InvalidateDomain(_ context.Context, customDomain string) error {
	s.invalidated = append(s.invalidated, "domain:"+customDomain)
	return nil
}

func TestSuperAdminTenantManagementAndSync(t *testing.T) {
	repo := newMemRepo()
	m1 := uuid.Must(uuid.NewV7())
	m2 := uuid.Must(uuid.NewV7())
	lat, lng := -6.178306, 106.631889

	dir := &stubDirClient{
		records: []takmir.MosqueRecord{
			{ID: m1, Name: "Masjid Al-Ikhlas", Code: "LTMNU-001", Type: "MASJID", Address: "Jl. Merdeka", Region: "Tangerang", Latitude: &lat, Longitude: &lng},
			{ID: m2, Name: "Musholla Al-Huda", Code: "LTMNU-002", Type: "MUSHOLLA", Address: "Jl. Kisamaun", Region: "Karawaci"},
		},
	}
	inv := &stubInvalidator{}
	uc := usecase.NewTenantUseCase(repo).WithDirectoryClient(dir).WithCacheInvalidator(inv)

	nonAdminCtx := tenantctx.WithRole(tenantctx.WithUserID(context.Background(), uuid.Must(uuid.NewV7())), tenantctx.RolePengurusMasjid)
	superAdminCtx := tenantctx.WithRole(tenantctx.WithUserID(context.Background(), uuid.Must(uuid.NewV7())), tenantctx.RoleSuperAdmin)

	if _, err := uc.ListTenants(nonAdminCtx, entity.TenantListFilter{}); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole for non-superadmin, got %v", err)
	}
	if _, err := uc.SyncMosquesFromTakmirDigital(nonAdminCtx); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole on sync, got %v", err)
	}

	syncRes, err := uc.SyncMosquesFromTakmirDigital(superAdminCtx)
	if err != nil || syncRes.TotalFetched != 2 || syncRes.SyncedCount != 2 || syncRes.FailedCount != 0 {
		t.Fatalf("SyncMosquesFromTakmirDigital = (%+v, %v)", syncRes, err)
	}

	list, err := uc.ListTenants(superAdminCtx, entity.TenantListFilter{Search: "Ikhlas", Status: "PENDING"})
	if err != nil || len(list.Items) != 1 || list.Items[0].TenantID != m1 {
		t.Fatalf("ListTenants = (%+v, %v)", list, err)
	}

	det, err := uc.GetTenantByID(superAdminCtx, m1)
	if err != nil || det.MosqueName != "Masjid Al-Ikhlas" {
		t.Fatalf("GetTenantByID = (%+v, %v)", det, err)
	}

	updated, err := uc.UpdateTenantStatus(superAdminCtx, m1, entity.TenantStatusSuspended)
	if err != nil || updated.Status != entity.TenantStatusSuspended {
		t.Fatalf("UpdateTenantStatus = (%+v, %v)", updated, err)
	}
	if len(inv.invalidated) != 1 || inv.invalidated[0] != updated.Slug {
		t.Fatalf("expected slug %q invalidated, got %v", updated.Slug, inv.invalidated)
	}

	if _, err := uc.UpdateTenantStatus(superAdminCtx, m1, "INVALID"); !errors.Is(err, domain.ErrInvalidTenantStatus) {
		t.Fatalf("expected ErrInvalidTenantStatus, got %v", err)
	}
}

func TestTenantUseCaseLifecycleAndRBAC(t *testing.T) {
	repo := newMemRepo()
	uc := usecase.NewTenantUseCase(repo)

	tenantID := uuid.Must(uuid.NewV7())
	ownerID := uuid.Must(uuid.NewV7())
	treasurerID := uuid.Must(uuid.NewV7())

	ownerCtx := tenantctx.WithRole(tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), ownerID), tenantctx.RolePengurusMasjid)
	treasurerCtx := tenantctx.WithRole(tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), treasurerID), tenantctx.RolePengurusMasjid)

	// Invalid slug rejected.
	if _, err := uc.ActivateTenant(ownerCtx, usecase.ActivateTenantInput{Slug: "ab"}); !errors.Is(err, domain.ErrInvalidSlug) {
		t.Fatalf("expected ErrInvalidSlug, got %v", err)
	}

	// Negative threshold rejected.
	neg := int64(-100)
	if _, err := uc.ActivateTenant(ownerCtx, usecase.ActivateTenantInput{Slug: "masjid-al-ikhlas", ApprovalThreshold: &neg}); !errors.Is(err, domain.ErrInvalidThreshold) {
		t.Fatalf("expected ErrInvalidThreshold, got %v", err)
	}

	// Valid activation creates config, OWNER role, and outbox payload.
	cfg, err := uc.ActivateTenant(ownerCtx, usecase.ActivateTenantInput{Slug: "Masjid-Al-Ikhlas"})
	if err != nil {
		t.Fatalf("ActivateTenant: %v", err)
	}
	if cfg.Slug != "masjid-al-ikhlas" || cfg.ApprovalThreshold != usecase.DefaultApprovalThreshold {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}
	if len(repo.events) != 1 {
		t.Fatalf("expected 1 outbox event payload, got %d", len(repo.events))
	}

	// Owner assigns Treasurer.
	if _, err := uc.UpsertMember(ownerCtx, usecase.UpsertMemberInput{
		UserID:      treasurerID,
		FinanceRole: entity.FinanceRoleTreasurer,
	}); err != nil {
		t.Fatalf("UpsertMember treasurer: %v", err)
	}

	// Treasurer MUST NOT be allowed to update tenant config (OWNER only).
	newThreshold := int64(5_000_000)
	if _, err := uc.UpdateTenantConfig(treasurerCtx, usecase.UpdateTenantConfigInput{ApprovalThreshold: &newThreshold}); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole for treasurer updating config, got %v", err)
	}

	// Owner CAN update approval_threshold.
	updated, err := uc.UpdateTenantConfig(ownerCtx, usecase.UpdateTenantConfigInput{ApprovalThreshold: &newThreshold})
	if err != nil {
		t.Fatalf("UpdateTenantConfig by owner: %v", err)
	}
	if updated.ApprovalThreshold != 5_000_000 {
		t.Fatalf("approval_threshold = %d, want 5000000", updated.ApprovalThreshold)
	}

	// VerifyMembership returns true for treasurer and false for random user.
	res, err := uc.VerifyMembership(context.Background(), tenantID, treasurerID)
	if err != nil || !res.IsMember || !res.IsActive || res.FinanceRole != entity.FinanceRoleTreasurer {
		t.Fatalf("VerifyMembership treasurer = (%+v, %v)", res, err)
	}
	unknown, err := uc.VerifyMembership(context.Background(), tenantID, uuid.Must(uuid.NewV7()))
	if err != nil || unknown.IsMember {
		t.Fatalf("VerifyMembership unknown = (%+v, %v), want IsMember=false", unknown, err)
	}
}

func TestGetSessionContextAndPublicIdentity(t *testing.T) {
	repo := newMemRepo()
	uc := usecase.NewTenantUseCase(repo)

	t.Run("SUPER_ADMIN platform session", func(t *testing.T) {
		adminID := uuid.Must(uuid.NewV7())
		ctx := tenantctx.WithUserID(context.Background(), adminID)
		ctx = tenantctx.WithRole(ctx, tenantctx.RoleSuperAdmin)
		ctx = tenantctx.WithActorProfile(ctx, tenantctx.ActorProfile{
			ID:       adminID,
			Name:     "Super Admin LTMNU",
			Email:    "superadmin@ltmnutangerang.or.id",
			Username: "superadmin",
			Role:     tenantctx.RoleSuperAdmin,
		})

		sess, err := uc.GetSessionContext(ctx)
		if err != nil {
			t.Fatalf("GetSessionContext SUPER_ADMIN: %v", err)
		}
		if !sess.IsPlatformRole || sess.EffectiveRole != tenantctx.RoleSuperAdmin || sess.OnboardingRequired || sess.Tenant != nil {
			t.Fatalf("unexpected SUPER_ADMIN session: %+v", sess)
		}
		if sess.User.ID != adminID || sess.User.Username != "superadmin" || sess.User.PlatformRole != tenantctx.RoleSuperAdmin {
			t.Fatalf("unexpected SUPER_ADMIN user profile: %+v", sess.User)
		}
	})

	t.Run("ADMIN_LTMNU platform session", func(t *testing.T) {
		adminID := uuid.Must(uuid.NewV7())
		ctx := tenantctx.WithUserID(context.Background(), adminID)
		ctx = tenantctx.WithRole(ctx, tenantctx.RoleAdminLTMNU)
		ctx = tenantctx.WithActorProfile(ctx, tenantctx.ActorProfile{
			ID:       adminID,
			Name:     "Admin Wilayah",
			Email:    "admin@ltmnutangerang.or.id",
			Username: "admin_ltmnu",
			Role:     tenantctx.RoleAdminLTMNU,
		})

		sess, err := uc.GetSessionContext(ctx)
		if err != nil {
			t.Fatalf("GetSessionContext ADMIN_LTMNU: %v", err)
		}
		if !sess.IsPlatformRole || sess.EffectiveRole != tenantctx.RoleAdminLTMNU || sess.OnboardingRequired || sess.Tenant != nil {
			t.Fatalf("unexpected ADMIN_LTMNU session: %+v", sess)
		}
	})

	t.Run("PENGURUS_MASJID onboarding required when tenant not activated", func(t *testing.T) {
		userID := uuid.Must(uuid.NewV7())
		unactivatedMosqueID := uuid.Must(uuid.NewV7())
		ctx := tenantctx.WithUserID(context.Background(), userID)
		ctx = tenantctx.WithTenantID(ctx, unactivatedMosqueID)
		ctx = tenantctx.WithRole(ctx, tenantctx.RolePengurusMasjid)
		ctx = tenantctx.WithActorProfile(ctx, tenantctx.ActorProfile{
			ID:       userID,
			Name:     "Pengurus Baru",
			Email:    "baru@masjid.id",
			Username: "pengurus_baru",
			Role:     tenantctx.RolePengurusMasjid,
			MosqueID: &unactivatedMosqueID,
		})

		sess, err := uc.GetSessionContext(ctx)
		if err != nil {
			t.Fatalf("GetSessionContext onboarding: %v", err)
		}
		if sess.IsPlatformRole || !sess.OnboardingRequired || sess.EffectiveRole != string(entity.FinanceRoleOwner) || sess.Tenant != nil {
			t.Fatalf("unexpected onboarding session: %+v", sess)
		}
		if sess.TenantID == nil || *sess.TenantID != unactivatedMosqueID {
			t.Fatalf("expected TenantID=%s, got %v", unactivatedMosqueID, sess.TenantID)
		}
	})

	t.Run("PENGURUS_MASJID active TREASURER and OWNER fallback", func(t *testing.T) {
		mosqueID := uuid.Must(uuid.NewV7())
		ownerID := uuid.Must(uuid.NewV7())
		treasurerID := uuid.Must(uuid.NewV7())
		code := "LTMNU-TNG-001"
		repo.configs[mosqueID] = entity.TenantConfig{
			TenantID:                  mosqueID,
			Slug:                      "masjid-al-fattah",
			MosqueName:                "Masjid Jami Al Fattah",
			MosqueCode:                &code,
			MosqueType:                "MASJID",
			Region:                    "Cibodas, Kota Tangerang",
			Status:                    entity.TenantStatusActive,
			ActivatedBy:               ownerID,
			ApprovalThreshold:         2_000_000,
			PublicTransparencyEnabled: true,
			PlanCode:                  "PRO_MASJID",
			SubscriptionStatus:        "ACTIVE",
		}
		repo.members[mosqueID] = map[uuid.UUID]entity.FinanceMember{
			treasurerID: {
				ID:          uuid.Must(uuid.NewV7()),
				TenantID:    mosqueID,
				UserID:      treasurerID,
				FinanceRole: entity.FinanceRoleTreasurer,
				IsActive:    true,
			},
		}

		// Treasurer with explicit member row
		tCtx := tenantctx.WithRole(tenantctx.WithTenantID(tenantctx.WithUserID(context.Background(), treasurerID), mosqueID), tenantctx.RolePengurusMasjid)
		tCtx = tenantctx.WithActorProfile(tCtx, tenantctx.ActorProfile{
			ID: treasurerID, Name: "Bendahara", Email: "bendahara@alfattah.id", Username: "bendahara", Role: tenantctx.RolePengurusMasjid, MosqueID: &mosqueID,
		})
		tSess, err := uc.GetSessionContext(tCtx)
		if err != nil {
			t.Fatalf("GetSessionContext treasurer: %v", err)
		}
		if tSess.IsPlatformRole || tSess.OnboardingRequired || tSess.EffectiveRole != string(entity.FinanceRoleTreasurer) {
			t.Fatalf("unexpected treasurer session: %+v", tSess)
		}
		if tSess.Tenant == nil || tSess.Tenant.Slug != "masjid-al-fattah" || tSess.Tenant.MosqueName != "Masjid Jami Al Fattah" || tSess.Tenant.Region != "Cibodas, Kota Tangerang" || tSess.Tenant.PlanCode != "PRO_MASJID" {
			t.Fatalf("unexpected tenant summary: %+v", tSess.Tenant)
		}

		// Owner without member row falls back to OWNER via ActivatedBy
		oCtx := tenantctx.WithRole(tenantctx.WithTenantID(tenantctx.WithUserID(context.Background(), ownerID), mosqueID), tenantctx.RolePengurusMasjid)
		oSess, err := uc.GetSessionContext(oCtx)
		if err != nil {
			t.Fatalf("GetSessionContext owner fallback: %v", err)
		}
		if oSess.EffectiveRole != string(entity.FinanceRoleOwner) {
			t.Fatalf("expected OWNER fallback, got %q", oSess.EffectiveRole)
		}

		// Public identity lookup by slug
		ident, err := uc.GetPublicIdentity(context.Background(), "masjid-al-fattah")
		if err != nil {
			t.Fatalf("GetPublicIdentity: %v", err)
		}
		if ident.TenantID != mosqueID || ident.MosqueName != "Masjid Jami Al Fattah" || ident.MosqueCode == nil || *ident.MosqueCode != "LTMNU-TNG-001" || ident.Region != "Cibodas, Kota Tangerang" || ident.Status != entity.TenantStatusActive {
			t.Fatalf("unexpected public identity: %+v", ident)
		}

		if _, err := uc.GetPublicIdentity(context.Background(), "tidak-ada"); !errors.Is(err, domain.ErrTenantNotFound) {
			t.Fatalf("expected ErrTenantNotFound, got %v", err)
		}
	})
}

func TestGetAdoptionStatsAndSubscriptionUpgrade(t *testing.T) {
	repo := newMemRepo()
	t1 := uuid.Must(uuid.NewV7())
	t2 := uuid.Must(uuid.NewV7())
	t3 := uuid.Must(uuid.NewV7())
	ownerID := uuid.Must(uuid.NewV7())
	treasurerID := uuid.Must(uuid.NewV7())

	repo.configs[t1] = entity.TenantConfig{
		TenantID: t1, Slug: "masjid-1", MosqueName: "Masjid Al-Fattah", MosqueType: "MASJID",
		Region: "Cibodas", Status: entity.TenantStatusActive, PublicTransparencyEnabled: true, PlanCode: "FREE",
	}
	repo.configs[t2] = entity.TenantConfig{
		TenantID: t2, Slug: "musholla-2", MosqueName: "Musholla Al-Huda", MosqueType: "MUSHOLLA",
		Region: "Cibodas", Status: entity.TenantStatusPending, PublicTransparencyEnabled: false, PlanCode: "FREE",
	}
	repo.configs[t3] = entity.TenantConfig{
		TenantID: t3, Slug: "masjid-3", MosqueName: "Masjid Al-Ikhlas", MosqueType: "MASJID",
		Region: "Karawaci", Status: entity.TenantStatusSuspended, PublicTransparencyEnabled: true, PlanCode: "PRO",
	}
	repo.members[t1] = map[uuid.UUID]entity.FinanceMember{
		ownerID:     {TenantID: t1, UserID: ownerID, FinanceRole: entity.FinanceRoleOwner, IsActive: true},
		treasurerID: {TenantID: t1, UserID: treasurerID, FinanceRole: entity.FinanceRoleTreasurer, IsActive: true},
	}

	uc := usecase.NewTenantUseCase(repo)

	// 1. GetAdoptionStats: PENGURUS_MASJID forbidden, ADMIN_LTMNU & SUPER_ADMIN allowed
	pengurusCtx := tenantctx.WithRole(tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), t1), ownerID), tenantctx.RolePengurusMasjid)
	if _, err := uc.GetAdoptionStats(pengurusCtx); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole for PENGURUS_MASJID, got %v", err)
	}

	ltmnuCtx := tenantctx.WithRole(context.Background(), tenantctx.RoleAdminLTMNU)
	stats, err := uc.GetAdoptionStats(ltmnuCtx)
	if err != nil {
		t.Fatalf("GetAdoptionStats ADMIN_LTMNU: %v", err)
	}
	if stats.TotalTenants != 3 || stats.MasjidCount != 2 || stats.MushollaCount != 1 ||
		stats.ActiveCount != 1 || stats.PendingCount != 1 || stats.SuspendedCount != 1 ||
		stats.PublicTransparencyCount != 2 || stats.PublicTransparencyPercent != 66.67 || len(stats.ByRegion) != 2 {
		t.Fatalf("unexpected adoption stats: %+v", stats)
	}

	// 2. RequestSubscriptionUpgrade: TREASURER forbidden, invalid plan rejected, OWNER succeeds
	treasurerCtx := tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), t1), treasurerID)
	if _, err := uc.RequestSubscriptionUpgrade(treasurerCtx, usecase.SubscriptionUpgradeInput{TargetPlan: "PRO"}); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("expected ErrForbiddenRole for TREASURER upgrade, got %v", err)
	}
	ownerCtx := tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), t1), ownerID)
	if _, err := uc.RequestSubscriptionUpgrade(ownerCtx, usecase.SubscriptionUpgradeInput{TargetPlan: "FREE"}); !errors.Is(err, domain.ErrInvalidTargetPlan) {
		t.Fatalf("expected ErrInvalidTargetPlan for FREE, got %v", err)
	}
	upg, err := uc.RequestSubscriptionUpgrade(ownerCtx, usecase.SubscriptionUpgradeInput{
		TargetPlan:   "PRO",
		ContactName:  "H. Abdul Karim",
		ContactPhone: "08123456789",
		Notes:        "Mohon aktivasi paket PRO untuk masjid kami",
	})
	if err != nil || upg.CurrentPlan != "FREE" || upg.TargetPlan != "PRO" || upg.Status != "PENDING" || len(repo.events) == 0 {
		t.Fatalf("RequestSubscriptionUpgrade = (%+v, %v), events=%d", upg, err, len(repo.events))
	}
}

func TestSaaSPlanQuotasCustomDomainAndUpgradeApprovalFlow(t *testing.T) {
	repo := newMemRepo()
	tenantID := uuid.Must(uuid.NewV7())
	ownerID := uuid.Must(uuid.NewV7())
	adminID := uuid.Must(uuid.NewV7())

	repo.configs[tenantID] = entity.TenantConfig{
		TenantID:           tenantID,
		Slug:               "masjid-plan-test",
		MosqueName:         "Masjid Plan Test",
		Status:             entity.TenantStatusActive,
		PlanCode:           "FREE",
		SubscriptionStatus: "ACTIVE",
		Timezone:           "Asia/Jakarta",
	}
	repo.members[tenantID] = map[uuid.UUID]entity.FinanceMember{
		ownerID: {TenantID: tenantID, UserID: ownerID, FinanceRole: entity.FinanceRoleOwner, IsActive: true},
	}

	uc := usecase.NewTenantUseCase(repo)
	ownerCtx := tenantctx.WithRole(tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), ownerID), tenantctx.RolePengurusMasjid)
	superAdminCtx := tenantctx.WithRole(tenantctx.WithUserID(context.Background(), adminID), tenantctx.RoleSuperAdmin)
	ltmnuCtx := tenantctx.WithRole(tenantctx.WithUserID(context.Background(), adminID), tenantctx.RoleAdminLTMNU)

	// 1. FREE plan: allows up to 3 active members, rejects 4th with ErrMemberQuotaExceeded
	activeTrue := true
	for i := 0; i < 2; i++ {
		uid := uuid.Must(uuid.NewV7())
		if _, err := uc.UpsertMember(ownerCtx, usecase.UpsertMemberInput{
			UserID: uid, FinanceRole: entity.FinanceRoleStaff, IsActive: &activeTrue,
		}); err != nil {
			t.Fatalf("FREE member #%d failed: %v", i+2, err)
		}
	}
	fourthUser := uuid.Must(uuid.NewV7())
	if _, err := uc.UpsertMember(ownerCtx, usecase.UpsertMemberInput{
		UserID: fourthUser, FinanceRole: entity.FinanceRoleStaff, IsActive: &activeTrue,
	}); !errors.Is(err, domain.ErrMemberQuotaExceeded) {
		t.Fatalf("FREE 4th member err = %v, want ErrMemberQuotaExceeded", err)
	}

	// 2. FREE plan: rejects custom_domain with ErrPlanUpgradeRequired
	domainName := "kas.masjidplantest.id"
	if _, err := uc.UpdateTenantConfig(ownerCtx, usecase.UpdateTenantConfigInput{
		CustomDomain: &domainName,
	}); !errors.Is(err, domain.ErrPlanUpgradeRequired) {
		t.Fatalf("FREE custom_domain err = %v, want ErrPlanUpgradeRequired", err)
	}

	// 3. OWNER submits upgrade request -> ADMIN_LTMNU & OWNER cannot review -> SUPER_ADMIN APPROVEs
	req1, err := uc.RequestSubscriptionUpgrade(ownerCtx, usecase.SubscriptionUpgradeInput{
		TargetPlan:   "PRO",
		ContactName:  "Ketua DKM",
		ContactPhone: "08123456789",
		Notes:        "Upgrade ke PRO",
	})
	if err != nil {
		t.Fatalf("RequestSubscriptionUpgrade: %v", err)
	}
	if _, err := uc.ListSubscriptionUpgrades(ltmnuCtx, "", 1, 20); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("ADMIN_LTMNU ListSubscriptionUpgrades = %v, want ErrForbiddenRole", err)
	}
	if _, err := uc.ReviewSubscriptionUpgrade(ownerCtx, usecase.ReviewSubscriptionUpgradeInput{RequestID: req1.ID, Action: "APPROVE"}); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("OWNER ReviewSubscriptionUpgrade = %v, want ErrForbiddenRole", err)
	}
	if _, err := uc.ReviewSubscriptionUpgrade(ltmnuCtx, usecase.ReviewSubscriptionUpgradeInput{RequestID: req1.ID, Action: "APPROVE"}); !errors.Is(err, domain.ErrForbiddenRole) {
		t.Fatalf("ADMIN_LTMNU ReviewSubscriptionUpgrade = %v, want ErrForbiddenRole", err)
	}

	reviewed, err := uc.ReviewSubscriptionUpgrade(superAdminCtx, usecase.ReviewSubscriptionUpgradeInput{
		RequestID: req1.ID,
		Action:    "APPROVE",
		Notes:     "Pembayaran terverifikasi",
	})
	if err != nil || reviewed.Status != "APPROVED" {
		t.Fatalf("ReviewSubscriptionUpgrade APPROVE = (%+v, %v)", reviewed, err)
	}

	// Verify effective plan updated on GetSessionContext & GetEnrichedTenantMe
	sess, err := uc.GetSessionContext(ownerCtx)
	if err != nil || sess.Tenant == nil || sess.Tenant.PlanCode != "PRO" {
		t.Fatalf("GetSessionContext after APPROVE = (%+v, %v)", sess, err)
	}
	me, err := uc.GetEnrichedTenantMe(ownerCtx)
	if err != nil || me.PlanCode != "PRO" {
		t.Fatalf("GetEnrichedTenantMe after APPROVE = (%+v, %v)", me, err)
	}

	// 4. PRO plan: allows custom_domain and allows 4th..15th member, blocks 16th
	if _, err := uc.UpdateTenantConfig(ownerCtx, usecase.UpdateTenantConfigInput{
		CustomDomain: &domainName,
	}); err != nil {
		t.Fatalf("PRO custom_domain should succeed, got %v", err)
	}
	for i := 4; i <= 15; i++ {
		uid := uuid.Must(uuid.NewV7())
		if _, err := uc.UpsertMember(ownerCtx, usecase.UpsertMemberInput{
			UserID: uid, FinanceRole: entity.FinanceRoleStaff, IsActive: &activeTrue,
		}); err != nil {
			t.Fatalf("PRO member #%d failed: %v", i, err)
		}
	}
	sixteenthUser := uuid.Must(uuid.NewV7())
	if _, err := uc.UpsertMember(ownerCtx, usecase.UpsertMemberInput{
		UserID: sixteenthUser, FinanceRole: entity.FinanceRoleStaff, IsActive: &activeTrue,
	}); !errors.Is(err, domain.ErrMemberQuotaExceeded) {
		t.Fatalf("PRO 16th member err = %v, want ErrMemberQuotaExceeded", err)
	}

	// 5. OWNER submits another upgrade to ENTERPRISE -> SUPER_ADMIN REJECTs -> plan stays PRO
	req2, err := uc.RequestSubscriptionUpgrade(ownerCtx, usecase.SubscriptionUpgradeInput{
		TargetPlan: "ENTERPRISE",
	})
	if err != nil {
		t.Fatalf("RequestSubscriptionUpgrade #2: %v", err)
	}
	rej, err := uc.ReviewSubscriptionUpgrade(superAdminCtx, usecase.ReviewSubscriptionUpgradeInput{
		RequestID: req2.ID,
		Action:    "REJECT",
		Notes:     "Bukti transfer belum sesuai",
	})
	if err != nil || rej.Status != "REJECTED" {
		t.Fatalf("ReviewSubscriptionUpgrade REJECT = (%+v, %v)", rej, err)
	}

	// 6. SUPER_ADMIN directly upgrades tenant to ENTERPRISE -> 16th member now allowed
	if _, err := uc.UpdateTenantSubscription(superAdminCtx, usecase.UpdateTenantSubscriptionInput{
		TenantID: tenantID,
		PlanCode: entity.PlanEnterprise,
		Status:   entity.SubStatusActive,
	}); err != nil {
		t.Fatalf("UpdateTenantSubscription ENTERPRISE: %v", err)
	}
	if _, err := uc.UpsertMember(ownerCtx, usecase.UpsertMemberInput{
		UserID: sixteenthUser, FinanceRole: entity.FinanceRoleStaff, IsActive: &activeTrue,
	}); err != nil {
		t.Fatalf("ENTERPRISE 16th member should succeed, got %v", err)
	}
}
