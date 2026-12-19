package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/middleware"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

// Deterministic UUIDs for the Demo Access environment.
var (
	DemoActiveTenantID  = uuid.MustParse("01950000-0000-7000-8000-000000000001")
	DemoPendingTenantID = uuid.MustParse("01950000-0000-7000-8000-000000000002")

	DemoUserSuperAdminID = uuid.MustParse("01950000-0000-7000-8100-000000000001")
	DemoUserAdminLTMNUID = uuid.MustParse("01950000-0000-7000-8100-000000000002")
	DemoUserOwnerID      = uuid.MustParse("01950000-0000-7000-8100-000000000003")
	DemoUserTreasurerID  = uuid.MustParse("01950000-0000-7000-8100-000000000004")
	DemoUserAuditorID    = uuid.MustParse("01950000-0000-7000-8100-000000000005")
	DemoUserStaffID      = uuid.MustParse("01950000-0000-7000-8100-000000000006")
)

const (
	DemoActiveTenantSlug       = "demo-al-ikhlas"
	DemoActiveTenantName       = "Masjid Agung Al-Ikhlas (Demo)"
	DemoActiveTenantCode       = "LTMNU-MA-T2 367101100100001"
	DemoActiveTenantRegion     = "Tangerang"
	DemoActiveTenantThreshold  = int64(1_000_000)
	DemoPendingTenantSlug      = "demo-musholla-annur"
	DemoPendingTenantName      = "Musholla An-Nur (Demo)"
	DemoPendingTenantCode      = "LTMNU-MU-T1 367101100200002"
	DemoPendingTenantRegion    = "Tangerang"
)

// DemoConfig controls the Demo Access feature strictly via environment variables.
type DemoConfig struct {
	Enabled    bool
	Secret     string
	TTL        time.Duration
	CookieName string
}

// DemoLoginResult carries the signed session cookie metadata and aggregated session payload.
type DemoLoginResult struct {
	Token      string
	ExpiresAt  int64
	MaxAge     int
	CookieName string
	Session    entity.SessionContext
}

type demoPersonaSpec struct {
	meta         entity.DemoPersona
	userID       uuid.UUID
	email        string
	username     string
	phone        string
	platformRole string
	financeRole  entity.FinanceRole
	isPlatform   bool
}

var demoPersonas = []demoPersonaSpec{
	{
		meta: entity.DemoPersona{
			Persona:        "SUPER_ADMIN",
			AccountName:    "Dr. H. Ahmad Fauzi (Demo)",
			RoleLabel:      "Super Admin Platform",
			WorkspaceGroup: "PLATFORM",
			Description:    "Akses penuh lintas-tenant: sinkronisasi direktori TakmirDigital, aktivasi/suspend masjid (termasuk Musholla An-Nur Pending), dan pemantauan SaaS.",
		},
		userID:       DemoUserSuperAdminID,
		email:        "demo.superadmin@ltmnutangerang.or.id",
		username:     "demo_superadmin",
		phone:        "081200000001",
		platformRole: tenantctx.RoleSuperAdmin,
		isPlatform:   true,
	},
	{
		meta: entity.DemoPersona{
			Persona:        "ADMIN_LTMNU",
			AccountName:    "Ust. M. Syarifuddin (Demo)",
			RoleLabel:      "Admin Wilayah LTMNU",
			WorkspaceGroup: "PLATFORM",
			Description:    "Pemantauan tata kelola & kesiapan verifikasi masjid/musholla binaan LTMNU di tingkat wilayah.",
		},
		userID:       DemoUserAdminLTMNUID,
		email:        "demo.admin.ltmnu@ltmnutangerang.or.id",
		username:     "demo_admin_ltmnu",
		phone:        "081200000002",
		platformRole: tenantctx.RoleAdminLTMNU,
		isPlatform:   true,
	},
	{
		meta: entity.DemoPersona{
			Persona:        "OWNER",
			AccountName:    "H. Abdul Karim (Demo)",
			RoleLabel:      "Ketua DKM (Owner)",
			WorkspaceGroup: "TENANT",
			Description:    "Persetujuan pengeluaran di atas threshold (uji tombol Setujui jurnal Renovasi Tempat Wudhu Rp 2.500.000), tutup buku bulanan, dan manajemen peran pengurus.",
			MosqueName:     DemoActiveTenantName,
		},
		userID:       DemoUserOwnerID,
		email:        "demo.owner@al-ikhlas.demo.id",
		username:     "demo_owner",
		phone:        "081200000003",
		platformRole: tenantctx.RolePengurusMasjid,
		financeRole:  entity.FinanceRoleOwner,
	},
	{
		meta: entity.DemoPersona{
			Persona:        "TREASURER",
			AccountName:    "Budi Santoso, S.E. (Demo)",
			RoleLabel:      "Bendahara Masjid (Treasurer)",
			WorkspaceGroup: "TENANT",
			Description:    "Pencatatan pemasukan, pengeluaran, mutasi kas/bank, jurnal pembalik (reversal), dan pengelolaan kampanye donasi QRIS.",
			MosqueName:     DemoActiveTenantName,
		},
		userID:       DemoUserTreasurerID,
		email:        "demo.treasurer@al-ikhlas.demo.id",
		username:     "demo_treasurer",
		phone:        "081200000004",
		platformRole: tenantctx.RolePengurusMasjid,
		financeRole:  entity.FinanceRoleTreasurer,
	},
	{
		meta: entity.DemoPersona{
			Persona:        "AUDITOR",
			AccountName:    "Ir. Rahmat Hidayat (Demo)",
			RoleLabel:      "Pengawas Keuangan (Auditor)",
			WorkspaceGroup: "TENANT",
			Description:    "Akses read-only laporan ISAK 35 (Neraca, Aktivitas, Laporan Jumat, Ramadan), buku besar, dan jejak audit immutable.",
			MosqueName:     DemoActiveTenantName,
		},
		userID:       DemoUserAuditorID,
		email:        "demo.auditor@al-ikhlas.demo.id",
		username:     "demo_auditor",
		phone:        "081200000005",
		platformRole: tenantctx.RolePengurusMasjid,
		financeRole:  entity.FinanceRoleAuditor,
	},
	{
		meta: entity.DemoPersona{
			Persona:        "STAFF",
			AccountName:    "Siti Aminah (Demo)",
			RoleLabel:      "Operator Administrasi (Staff)",
			WorkspaceGroup: "TENANT",
			Description:    "Dukungan operasional harian terbatas untuk melihat dashboard, kampanye donasi, dan tampilan TV transparansi masjid.",
			MosqueName:     DemoActiveTenantName,
		},
		userID:       DemoUserStaffID,
		email:        "demo.staff@al-ikhlas.demo.id",
		username:     "demo_staff",
		phone:        "081200000006",
		platformRole: tenantctx.RolePengurusMasjid,
		financeRole:  entity.FinanceRoleStaff,
	},
}

// WithDemoConfig attaches Demo Access settings to TenantUseCase.
func (uc *TenantUseCase) WithDemoConfig(cfg DemoConfig) *TenantUseCase {
	if cfg.TTL <= 0 {
		cfg.TTL = middleware.DefaultDemoSessionTTL
	}
	if cfg.CookieName == "" {
		cfg.CookieName = middleware.DefaultSessionCookieName
	}
	uc.demoCfg = cfg
	return uc
}

// ListDemoPersonas returns metadata for all 6 demo personas if DEMO_MODE_ENABLED=true.
func (uc *TenantUseCase) ListDemoPersonas() ([]entity.DemoPersona, error) {
	if !uc.demoCfg.Enabled {
		return nil, domain.ErrDemoModeDisabled
	}
	out := make([]entity.DemoPersona, 0, len(demoPersonas))
	for _, p := range demoPersonas {
		out = append(out, p.meta)
	}
	return out, nil
}

// DemoLogin idempotently seeds demo tenants & finance roles, signs a stateless demo_v1 token,
// and returns the cookie metadata + full SessionContext payload.
func (uc *TenantUseCase) DemoLogin(ctx context.Context, rawPersona string) (*DemoLoginResult, error) {
	if !uc.demoCfg.Enabled {
		return nil, domain.ErrDemoModeDisabled
	}

	personaKey := strings.ToUpper(strings.TrimSpace(rawPersona))
	var spec *demoPersonaSpec
	for i := range demoPersonas {
		if demoPersonas[i].meta.Persona == personaKey {
			spec = &demoPersonas[i]
			break
		}
	}
	if spec == nil {
		return nil, domain.ErrInvalidDemoPersona
	}

	activeTenant, err := uc.ensureDemoDataSeeded(ctx)
	if err != nil {
		return nil, fmt.Errorf("seed demo tenants: %w", err)
	}

	actor := middleware.Actor{
		ID:       spec.userID,
		Name:     spec.meta.AccountName,
		Email:    spec.email,
		Username: spec.username,
		Phone:    spec.phone,
		Role:     spec.platformRole,
	}
	if !spec.isPlatform {
		tid := DemoActiveTenantID
		actor.MosqueID = &tid
	}

	ttl := uc.demoCfg.TTL
	if ttl <= 0 {
		ttl = middleware.DefaultDemoSessionTTL
	}
	token, exp, err := middleware.SignDemoToken(uc.demoCfg.Secret, actor, string(spec.financeRole), ttl)
	if err != nil {
		return nil, fmt.Errorf("sign demo token: %w", err)
	}

	sess := entity.SessionContext{
		User: entity.SessionUser{
			ID:           spec.userID,
			Name:         spec.meta.AccountName,
			Email:        spec.email,
			Username:     spec.username,
			PlatformRole: spec.platformRole,
		},
		EffectiveRole:      spec.platformRole,
		IsPlatformRole:     spec.isPlatform,
		IsDemo:             true,
		OnboardingRequired: false,
		Tenant:             nil,
	}

	if !spec.isPlatform {
		tid := activeTenant.TenantID
		planCode := activeTenant.PlanCode
		if planCode == "" {
			planCode = "PRO"
		}
		subStatus := activeTenant.SubscriptionStatus
		if subStatus == "" {
			subStatus = "ACTIVE"
		}
		sess.EffectiveRole = string(spec.financeRole)
		sess.TenantID = &tid
		sess.Tenant = &entity.SessionTenant{
			TenantID:                  activeTenant.TenantID,
			Slug:                      activeTenant.Slug,
			CustomDomain:              activeTenant.CustomDomain,
			MosqueName:                activeTenant.MosqueName,
			MosqueCode:                activeTenant.MosqueCode,
			MosqueType:                activeTenant.MosqueType,
			Region:                    activeTenant.Region,
			Status:                    activeTenant.Status,
			PlanCode:                  planCode,
			SubscriptionStatus:        subStatus,
			ApprovalThreshold:         activeTenant.ApprovalThreshold,
			PublicTransparencyEnabled: activeTenant.PublicTransparencyEnabled,
		}
	}

	cookieName := uc.demoCfg.CookieName
	if cookieName == "" {
		cookieName = middleware.DefaultSessionCookieName
	}

	return &DemoLoginResult{
		Token:      token,
		ExpiresAt:  exp,
		MaxAge:     int(ttl.Seconds()),
		CookieName: cookieName,
		Session:    sess,
	}, nil
}

func (uc *TenantUseCase) ensureDemoDataSeeded(ctx context.Context) (*entity.TenantConfig, error) {
	activeCode := DemoActiveTenantCode
	activeCfg, err := uc.repo.GetTenantByID(ctx, DemoActiveTenantID)
	if err != nil {
		if !errors.Is(err, domain.ErrTenantNotFound) {
			return nil, err
		}

		memberID, err := uuid.NewV7()
		if err != nil {
			return nil, fmt.Errorf("generate demo owner member id: %w", err)
		}
		subID, err := uuid.NewV7()
		if err != nil {
			return nil, fmt.Errorf("generate demo subscription id: %w", err)
		}

		payload, err := json.Marshal(map[string]any{
			"tenant_id":          DemoActiveTenantID.String(),
			"slug":               DemoActiveTenantSlug,
			"timezone":           DefaultTimezone,
			"approval_threshold": DemoActiveTenantThreshold,
			"activated_by":       DemoUserOwnerID.String(),
			"activated_at":       time.Now().UTC().Format(time.RFC3339),
			"is_demo":            true,
		})
		if err != nil {
			return nil, fmt.Errorf("marshal demo tenant.created payload: %w", err)
		}

		seedCtx := tenantctx.WithTenantID(ctx, DemoActiveTenantID)
		activeCfg, err = uc.repo.ActivateTenant(
			seedCtx,
			entity.TenantConfig{
				TenantID:                  DemoActiveTenantID,
				Slug:                      DemoActiveTenantSlug,
				Timezone:                  DefaultTimezone,
				ApprovalThreshold:         DemoActiveTenantThreshold,
				PublicTransparencyEnabled: true,
				PaymentGatewayConfig:      json.RawMessage(`{}`),
				Status:                    entity.TenantStatusActive,
				ActivatedBy:               DemoUserOwnerID,
				MosqueName:                DemoActiveTenantName,
				MosqueCode:                &activeCode,
				MosqueType:                "MASJID",
				Region:                    DemoActiveTenantRegion,
				PlanCode:                  "PRO",
				SubscriptionStatus:        "ACTIVE",
			},
			entity.FinanceMember{
				ID:          memberID,
				TenantID:    DemoActiveTenantID,
				UserID:      DemoUserOwnerID,
				FinanceRole: entity.FinanceRoleOwner,
				IsActive:    true,
				AssignedBy:  DemoUserOwnerID,
			},
			entity.Subscription{
				ID:       subID,
				TenantID: DemoActiveTenantID,
				PlanCode: "PRO",
				Status:   "ACTIVE",
			},
			payload,
		)
		if err != nil && !errors.Is(err, domain.ErrTenantAlreadyActive) {
			return nil, err
		}
	}

	// Ensure master mosque metadata for active demo tenant is up to date (idempotent).
	_, _ = uc.repo.UpsertMosqueMetadata(ctx, entity.MosqueMetadata{
		TenantID:   DemoActiveTenantID,
		Slug:       DemoActiveTenantSlug,
		MosqueName: DemoActiveTenantName,
		MosqueCode: &activeCode,
		MosqueType: "MASJID",
		Address:    "Jl. Masjid Agung No. 1, Kota Tangerang (Demo)",
		Region:     DemoActiveTenantRegion,
		SyncedBy:   DemoUserSuperAdminID,
	})

	// Ensure all 4 tenant finance members exist on demo-al-ikhlas (idempotent upsert).
	memberCtx := tenantctx.WithTenantID(ctx, DemoActiveTenantID)
	demoRoles := []struct {
		userID uuid.UUID
		role   entity.FinanceRole
	}{
		{DemoUserOwnerID, entity.FinanceRoleOwner},
		{DemoUserTreasurerID, entity.FinanceRoleTreasurer},
		{DemoUserAuditorID, entity.FinanceRoleAuditor},
		{DemoUserStaffID, entity.FinanceRoleStaff},
	}
	for _, dr := range demoRoles {
		mID, err := uuid.NewV7()
		if err != nil {
			return nil, fmt.Errorf("generate demo member id: %w", err)
		}
		if _, err := uc.repo.UpsertMember(memberCtx, entity.FinanceMember{
			ID:          mID,
			TenantID:    DemoActiveTenantID,
			UserID:      dr.userID,
			FinanceRole: dr.role,
			IsActive:    true,
			AssignedBy:  DemoUserOwnerID,
		}); err != nil {
			return nil, fmt.Errorf("upsert demo member %s: %w", dr.role, err)
		}
	}

	// Ensure pending demo tenant exists for SUPER_ADMIN / ADMIN_LTMNU verification demo (idempotent).
	pendingCode := DemoPendingTenantCode
	_, _ = uc.repo.UpsertMosqueMetadata(ctx, entity.MosqueMetadata{
		TenantID:   DemoPendingTenantID,
		Slug:       DemoPendingTenantSlug,
		MosqueName: DemoPendingTenantName,
		MosqueCode: &pendingCode,
		MosqueType: "MUSHOLLA",
		Address:    "Jl. An-Nur No. 12, Kota Tangerang (Demo)",
		Region:     DemoPendingTenantRegion,
		SyncedBy:   DemoUserSuperAdminID,
	})

	// Re-fetch to return fresh metadata & subscription fields.
	if fresh, err := uc.repo.GetTenantByID(ctx, DemoActiveTenantID); err == nil {
		activeCfg = fresh
	}
	if activeCfg.MosqueName == "" {
		activeCfg.MosqueName = DemoActiveTenantName
	}
	if activeCfg.MosqueCode == nil {
		activeCfg.MosqueCode = &activeCode
	}
	if activeCfg.MosqueType == "" {
		activeCfg.MosqueType = "MASJID"
	}
	if activeCfg.Region == "" {
		activeCfg.Region = DemoActiveTenantRegion
	}
	if activeCfg.PlanCode == "" {
		activeCfg.PlanCode = "PRO"
	}
	if activeCfg.SubscriptionStatus == "" {
		activeCfg.SubscriptionStatus = "ACTIVE"
	}
	return activeCfg, nil
}
