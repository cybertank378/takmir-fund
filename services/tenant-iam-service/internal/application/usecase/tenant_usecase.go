package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/adapter/outbound/takmir"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/port"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

const (
	// DefaultApprovalThreshold is Rp 1.000.000 (stored as integer Rupiah).
	DefaultApprovalThreshold int64 = 1_000_000
	// DefaultTimezone is Asia/Jakarta (WIB).
	DefaultTimezone = "Asia/Jakarta"
	// EventTenantCreated is published via Transactional Outbox to trigger ledger COA auto-seeding.
	EventTenantCreated = "masjidfin.tenant.created"
	// EventSubscriptionUpgradeRequested is published via Outbox to notify SUPER_ADMIN of plan upgrades.
	EventSubscriptionUpgradeRequested = "masjidfin.tenant.subscription_upgrade_requested"
	// EventSubscriptionUpdated is published via Outbox whenever a tenant subscription plan/status changes.
	EventSubscriptionUpdated = "masjidfin.tenant.subscription_updated"
)

// ReviewSubscriptionUpgradeInput holds SUPER_ADMIN review parameters for an upgrade request.
type ReviewSubscriptionUpgradeInput struct {
	RequestID uuid.UUID
	Action    string // APPROVE | REJECT
	Notes     string
}

// UpdateTenantSubscriptionInput holds direct SUPER_ADMIN billing update parameters.
type UpdateTenantSubscriptionInput struct {
	TenantID         uuid.UUID
	PlanCode         entity.PlanCode
	Status           entity.SubscriptionStatus
	CurrentPeriodEnd *time.Time
}

// SubscriptionUpgradeInput holds parameters for OWNER plan upgrade requests.
type SubscriptionUpgradeInput struct {
	TargetPlan   string
	ContactName  string
	ContactPhone string
	Notes        string
}

// ActivateTenantInput holds parameters for onboarding an existing TakmirDigital mosque into TakmirFund.
type ActivateTenantInput struct {
	Slug                      string
	Timezone                  string
	ApprovalThreshold         *int64
	PublicTransparencyEnabled *bool
}

// UpdateTenantConfigInput holds mutable tenant configuration fields.
type UpdateTenantConfigInput struct {
	Timezone                  *string
	ApprovalThreshold         *int64
	PublicTransparencyEnabled *bool
	CustomDomain              *string
}

// UpsertMemberInput holds parameters for assigning a finance role to a user within the tenant.
type UpsertMemberInput struct {
	UserID      uuid.UUID
	FinanceRole entity.FinanceRole
	IsActive    *bool
}

// MembershipVerification represents the result of VerifyMembership (used by gRPC TenantService).
type MembershipVerification struct {
	IsMember    bool
	IsActive    bool
	FinanceRole entity.FinanceRole
}

// SlugCacheInvalidator invalidates cached tenant slug & custom domain entries (e.g. in Redis / api-gateway).
type SlugCacheInvalidator interface {
	InvalidateSlug(ctx context.Context, slug string) error
	InvalidateDomain(ctx context.Context, customDomain string) error
}

// TenantUseCase orchestrates tenant financial configuration and RBAC membership operations.
type TenantUseCase struct {
	repo              port.TenantRepository
	directoryClient   takmir.DirectoryClient
	masterReader      takmir.MasterMosqueReader
	cacheInvalidator  SlugCacheInvalidator
	dnsResolver       port.DNSResolverPort
	publicBaseURL     string
	baseDomain        string
	cnameTargetDomain string
	demoCfg           DemoConfig
}

// NewTenantUseCase constructs a TenantUseCase.
func NewTenantUseCase(repo port.TenantRepository) *TenantUseCase {
	return &TenantUseCase{
		repo:              repo,
		publicBaseURL:     entity.DefaultTakmirDigitalPublicURL,
		baseDomain:        "ltmnukotatangerang.com",
		cnameTargetDomain: "cname.ltmnukotatangerang.com",
	}
}

// WithDNSResolver attaches a DNSResolverPort implementation (defaults to net.Resolver 4s timeout).
func (uc *TenantUseCase) WithDNSResolver(r port.DNSResolverPort) *TenantUseCase {
	uc.dnsResolver = r
	return uc
}

// WithCustomDomainConfig configures the internal base domain and CNAME target domain for DNS verification.
func (uc *TenantUseCase) WithCustomDomainConfig(baseDomain, cnameTarget string) *TenantUseCase {
	if b := strings.ToLower(strings.Trim(strings.TrimSpace(baseDomain), ".")); b != "" {
		uc.baseDomain = b
	}
	if c := strings.ToLower(strings.Trim(strings.TrimSpace(cnameTarget), ".")); c != "" {
		uc.cnameTargetDomain = c
	}
	return uc
}

// WithPublicBaseURL sets the TakmirDigital public base URL used to build official QR profile links.
func (uc *TenantUseCase) WithPublicBaseURL(baseURL string) *TenantUseCase {
	if trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/"); trimmed != "" {
		uc.publicBaseURL = trimmed
	}
	return uc
}

func (uc *TenantUseCase) resolvedPublicBaseURL() string {
	if strings.TrimSpace(uc.publicBaseURL) != "" {
		return uc.publicBaseURL
	}
	return entity.DefaultTakmirDigitalPublicURL
}

// WithDirectoryClient attaches a TakmirDigital DirectoryClient for syncing master mosque data.
func (uc *TenantUseCase) WithDirectoryClient(c takmir.DirectoryClient) *TenantUseCase {
	uc.directoryClient = c
	return uc
}

// WithMasterReader attaches a TakmirDigital MasterMosqueReader for rich profile enrichment and public directory.
func (uc *TenantUseCase) WithMasterReader(r takmir.MasterMosqueReader) *TenantUseCase {
	uc.masterReader = r
	return uc
}

// WithCacheInvalidator attaches a Redis/gateway slug cache invalidator for status updates.
func (uc *TenantUseCase) WithCacheInvalidator(inv SlugCacheInvalidator) *TenantUseCase {
	uc.cacheInvalidator = inv
	return uc
}

// ActivateTenant onboards the mosque (from tenantctx) into TakmirFund, makes the activating user
// the initial OWNER, creates a FREE subscription, and writes `masjidfin.tenant.created` to outbox_events.
func (uc *TenantUseCase) ActivateTenant(ctx context.Context, in ActivateTenantInput) (*entity.TenantConfig, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return nil, domain.ErrMissingTenantID
	}
	userID, ok := tenantctx.UserID(ctx)
	if !ok {
		return nil, domain.ErrMissingUserID
	}

	slug, err := entity.NormalizeAndValidateSlug(in.Slug)
	if err != nil {
		return nil, err
	}

	tz := in.Timezone
	if tz == "" {
		tz = DefaultTimezone
	}

	threshold := DefaultApprovalThreshold
	if in.ApprovalThreshold != nil {
		if *in.ApprovalThreshold < 0 {
			return nil, domain.ErrInvalidThreshold
		}
		threshold = *in.ApprovalThreshold
	}

	publicTransparency := true
	if in.PublicTransparencyEnabled != nil {
		publicTransparency = *in.PublicTransparencyEnabled
	}

	memberID, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate member uuid: %w", err)
	}
	subID, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate subscription uuid: %w", err)
	}

	cfg := entity.TenantConfig{
		TenantID:                  tenantID,
		Slug:                      slug,
		Timezone:                  tz,
		ApprovalThreshold:         threshold,
		PublicTransparencyEnabled: publicTransparency,
		PaymentGatewayConfig:      json.RawMessage(`{}`),
		Status:                    entity.TenantStatusActive,
		ActivatedBy:               userID,
	}

	owner := entity.FinanceMember{
		ID:          memberID,
		TenantID:    tenantID,
		UserID:      userID,
		FinanceRole: entity.FinanceRoleOwner,
		IsActive:    true,
		AssignedBy:  userID,
	}

	sub := entity.Subscription{
		ID:       subID,
		TenantID: tenantID,
		PlanCode: "FREE",
		Status:   "ACTIVE",
	}

	payload, err := json.Marshal(map[string]any{
		"tenant_id":          tenantID.String(),
		"slug":               slug,
		"timezone":           tz,
		"approval_threshold": threshold,
		"activated_by":       userID.String(),
		"activated_at":       time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal tenant.created payload: %w", err)
	}

	return uc.repo.ActivateTenant(ctx, cfg, owner, sub, payload)
}

// GetTenantConfig returns the current tenant's configuration.
func (uc *TenantUseCase) GetTenantConfig(ctx context.Context) (*entity.TenantConfig, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	return uc.repo.GetTenantConfig(ctx)
}

// GetEnrichedTenantMe returns the complete EnrichedTenantProfile for the active tenant (GET /api/v1/tenants/me).
func (uc *TenantUseCase) GetEnrichedTenantMe(ctx context.Context) (*entity.EnrichedTenantProfile, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return nil, domain.ErrMissingTenantID
	}
	cfg, err := uc.repo.GetTenantByID(ctx, tenantID)
	if err != nil {
		cfg, err = uc.repo.GetTenantConfig(ctx)
		if err != nil {
			return nil, err
		}
	}
	return uc.enrichProfile(ctx, cfg, nil), nil
}

// UpdateTenantConfigEnriched updates financial config (OWNER or SUPER_ADMIN only) and returns the full EnrichedTenantProfile.
func (uc *TenantUseCase) UpdateTenantConfigEnriched(ctx context.Context, in UpdateTenantConfigInput) (*entity.EnrichedTenantProfile, error) {
	updated, err := uc.UpdateTenantConfig(ctx, in)
	if err != nil {
		return nil, err
	}
	if full, getErr := uc.repo.GetTenantByID(ctx, updated.TenantID); getErr == nil && full != nil {
		updated = full
	}
	return uc.enrichProfile(ctx, updated, nil), nil
}

// RefreshMasterProfile invalidates cached TakmirDigital master data for the current tenant and returns the refreshed profile.
// Requires OWNER or SUPER_ADMIN.
func (uc *TenantUseCase) RefreshMasterProfile(ctx context.Context) (*entity.EnrichedTenantProfile, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return nil, domain.ErrMissingTenantID
	}
	if err := uc.requireOwnerOrSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if uc.masterReader != nil {
		uc.masterReader.InvalidateCache(tenantID)
	}
	return uc.GetEnrichedTenantMe(ctx)
}

// ListEnrichedTenants returns a paginated list of EnrichedTenantProfile across the platform (SUPER_ADMIN only).
func (uc *TenantUseCase) ListEnrichedTenants(ctx context.Context, filter entity.TenantListFilter) (*entity.EnrichedTenantListResult, error) {
	raw, err := uc.ListTenants(ctx, filter)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(raw.Items))
	for _, it := range raw.Items {
		ids = append(ids, it.TenantID)
	}
	var masterMap map[uuid.UUID]entity.MasterMosqueProfile
	if uc.masterReader != nil && len(ids) > 0 {
		masterMap, _ = uc.masterReader.GetByIDs(ctx, ids)
	}
	items := make([]entity.EnrichedTenantProfile, 0, len(raw.Items))
	for i := range raw.Items {
		cfg := raw.Items[i]
		var mp *entity.MasterMosqueProfile
		if m, ok := masterMap[cfg.TenantID]; ok {
			cp := m
			mp = &cp
		}
		items = append(items, *uc.enrichProfile(ctx, &cfg, mp))
	}
	return &entity.EnrichedTenantListResult{
		Items:      items,
		Page:       raw.Page,
		Limit:      raw.Limit,
		Total:      raw.Total,
		TotalPages: raw.TotalPages,
	}, nil
}

// GetEnrichedTenantByID returns a single EnrichedTenantProfile by UUID (SUPER_ADMIN only).
func (uc *TenantUseCase) GetEnrichedTenantByID(ctx context.Context, tenantID uuid.UUID) (*entity.EnrichedTenantProfile, error) {
	cfg, err := uc.GetTenantByID(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return uc.enrichProfile(ctx, cfg, nil), nil
}

// ListPublicDirectory returns verified & approved mosques/mushollas for the public portal (no auth required, no PII).
func (uc *TenantUseCase) ListPublicDirectory(ctx context.Context, filter entity.PublicDirectoryFilter) (*entity.PublicDirectoryResult, error) {
	if filter.Page <= 0 {
		filter.Page = 1
	}
	if filter.Limit <= 0 {
		filter.Limit = 20
	}
	if filter.Limit > 100 {
		filter.Limit = 100
	}
	filter.Type = strings.ToUpper(strings.TrimSpace(filter.Type))
	if filter.Type != "" && filter.Type != "MASJID" && filter.Type != "MUSHOLLA" {
		filter.Type = ""
	}

	var masterList []entity.MasterMosqueProfile
	var total int64
	if uc.masterReader != nil {
		list, cnt, err := uc.masterReader.ListVerifiedDirectory(ctx, filter)
		if err == nil {
			masterList = list
			total = cnt
		}
	}

	// Build a lookup of TakmirAmanah tenants to attach slug & public_transparency_enabled.
	tenantByID := make(map[uuid.UUID]entity.TenantConfig)
	if tenantsRes, err := uc.repo.ListTenants(ctx, entity.TenantListFilter{Page: 1, Limit: 100}); err == nil && tenantsRes != nil {
		for _, tc := range tenantsRes.Items {
			tenantByID[tc.TenantID] = tc
		}
	}

	// If masterReader returned nothing (e.g. local/offline demo), derive from known tenants/demo profiles.
	if len(masterList) == 0 && len(tenantByID) > 0 {
		searchLower := strings.ToLower(strings.TrimSpace(filter.Search))
		districtCode := strings.TrimSpace(filter.DistrictCode)
		for _, tc := range tenantByID {
			var mp entity.MasterMosqueProfile
			if dp, ok := takmir.DemoMasterProfile(tc.TenantID); ok {
				mp = dp
			} else {
				code := ""
				if tc.MosqueCode != nil {
					code = *tc.MosqueCode
				}
				mp = entity.MasterMosqueProfile{
					MosqueID:           tc.TenantID,
					LTMNUCode:          code,
					MosqueName:         tc.MosqueName,
					MosqueType:         tc.MosqueType,
					FullAddress:        tc.Address,
					DistrictName:       tc.Region,
					Latitude:           tc.Latitude,
					Longitude:          tc.Longitude,
					VerificationStatus: "TERVERIFIKASI",
					PublicationStatus:  "DISETUJUI",
				}
			}
			if mp.VerificationStatus != "TERVERIFIKASI" || mp.PublicationStatus != "DISETUJUI" {
				continue
			}
			if filter.Type != "" && !strings.EqualFold(mp.MosqueType, filter.Type) {
				continue
			}
			if districtCode != "" && mp.DistrictCode != districtCode {
				continue
			}
			if searchLower != "" {
				haystack := strings.ToLower(mp.MosqueName + " " + mp.PopularName + " " + mp.LTMNUCode + " " + mp.FullAddress + " " + mp.DistrictName + " " + mp.SubDistrictName)
				if !strings.Contains(haystack, searchLower) {
					continue
				}
			}
			masterList = append(masterList, mp)
		}
		total = int64(len(masterList))
		start := (filter.Page - 1) * filter.Limit
		if start >= len(masterList) {
			masterList = nil
		} else {
			end := start + filter.Limit
			if end > len(masterList) {
				end = len(masterList)
			}
			masterList = masterList[start:end]
		}
	}

	items := make([]entity.PublicDirectoryItem, 0, len(masterList))
	for _, mp := range masterList {
		qrEligible, publicURL := entity.ResolveMosqueQRMetadata(uc.resolvedPublicBaseURL(), mp.LTMNUCode, mp.VerificationStatus)
		item := entity.PublicDirectoryItem{
			TenantID:           mp.MosqueID,
			LTMNUCode:          mp.LTMNUCode,
			MosqueName:         mp.MosqueName,
			PopularName:        mp.PopularName,
			MosqueType:         mp.MosqueType,
			SimasRegistered:    mp.SimasRegistered,
			SimasNumber:        mp.SimasNumber,
			FoundedYear:        mp.FoundedYear,
			DistrictCode:       mp.DistrictCode,
			DistrictName:       mp.DistrictName,
			SubDistrictCode:    mp.SubDistrictCode,
			SubDistrictName:    mp.SubDistrictName,
			FullAddress:        mp.FullAddress,
			PostalCode:         mp.PostalCode,
			GoogleMapsURL:      mp.GoogleMapsURL,
			Latitude:           mp.Latitude,
			Longitude:          mp.Longitude,
			Typology:           mp.Typology,
			Capacity:           mp.Capacity,
			KeNUanIdentity:     mp.KeNUanIdentity,
			VerificationStatus: mp.VerificationStatus,
			PublicationStatus:  mp.PublicationStatus,
			VerifiedAt:         mp.VerifiedAt,
			PublishedAt:        mp.PublishedAt,
			LTMNUTier:          entity.ParseLTMNUTier(mp.LTMNUCode, mp.VerificationStatus, mp.PublicationStatus),
			QREligible:         qrEligible,
			PublicProfileURL:   publicURL,
		}
		if tc, ok := tenantByID[mp.MosqueID]; ok {
			item.Slug = tc.Slug
			item.PublicTransparencyEnabled = tc.PublicTransparencyEnabled
			item.TenantStatus = tc.Status
		}
		items = append(items, item)
	}

	totalPages := 1
	if total > 0 {
		totalPages = int((total + int64(filter.Limit) - 1) / int64(filter.Limit))
	}
	return &entity.PublicDirectoryResult{
		Items:      items,
		Page:       filter.Page,
		Limit:      filter.Limit,
		Total:      total,
		TotalPages: totalPages,
	}, nil
}

func (uc *TenantUseCase) enrichProfile(
	ctx context.Context,
	cfg *entity.TenantConfig,
	prefetched *entity.MasterMosqueProfile,
) *entity.EnrichedTenantProfile {
	var mp *entity.MasterMosqueProfile
	if prefetched != nil {
		mp = prefetched
	} else if uc.masterReader != nil {
		fallbackCode := ""
		if cfg.MosqueCode != nil {
			fallbackCode = *cfg.MosqueCode
		}
		if fetched, err := uc.masterReader.GetByID(ctx, cfg.TenantID, fallbackCode); err == nil && fetched != nil {
			mp = fetched
		}
	}
	if mp == nil {
		if dp, ok := takmir.DemoMasterProfile(cfg.TenantID); ok {
			mp = &dp
		}
	}

	planCode := cfg.PlanCode
	if planCode == "" {
		planCode = "FREE"
	}
	subStatus := cfg.SubscriptionStatus
	if subStatus == "" {
		subStatus = "ACTIVE"
	}
	domainStatus := strings.TrimSpace(cfg.CustomDomainStatus)
	if domainStatus == "" {
		if cfg.CustomDomain != nil && strings.TrimSpace(*cfg.CustomDomain) != "" {
			domainStatus = string(entity.CustomDomainPendingDNS)
		} else {
			domainStatus = string(entity.CustomDomainUnconfigured)
		}
	}

	out := &entity.EnrichedTenantProfile{
		TenantID:                  cfg.TenantID,
		MosqueName:                cfg.MosqueName,
		MosqueType:                cfg.MosqueType,
		MosqueCode:                cfg.MosqueCode,
		FullAddress:               cfg.Address,
		Address:                   cfg.Address,
		Region:                    cfg.Region,
		Latitude:                  cfg.Latitude,
		Longitude:                 cfg.Longitude,
		Slug:                      cfg.Slug,
		CustomDomain:              cfg.CustomDomain,
		CustomDomainStatus:        domainStatus,
		CustomDomainVerifyToken:   cfg.CustomDomainVerifyToken,
		CustomDomainVerifiedAt:    cfg.CustomDomainVerifiedAt,
		CNAMETargetDomain:         uc.resolvedCNAMETarget(),
		Timezone:                  cfg.Timezone,
		ApprovalThreshold:         cfg.ApprovalThreshold,
		PublicTransparencyEnabled: cfg.PublicTransparencyEnabled,
		PaymentGatewayConfig:      cfg.PaymentGatewayConfig,
		Status:                    cfg.Status,
		PlanCode:                  planCode,
		SubscriptionStatus:        subStatus,
		SyncedAt:                  cfg.SyncedAt,
		CreatedAt:                 cfg.CreatedAt,
		UpdatedAt:                 cfg.UpdatedAt,
	}
	if cfg.MosqueCode != nil {
		out.LTMNUCode = *cfg.MosqueCode
	}
	if out.MosqueType == "" {
		out.MosqueType = "MASJID"
	}

	if mp != nil {
		if mp.LTMNUCode != "" {
			out.LTMNUCode = mp.LTMNUCode
			c := mp.LTMNUCode
			out.MosqueCode = &c
		}
		if mp.MosqueName != "" {
			out.MosqueName = mp.MosqueName
		}
		out.PopularName = mp.PopularName
		if mp.MosqueType != "" {
			out.MosqueType = mp.MosqueType
		}
		out.SimasRegistered = mp.SimasRegistered
		out.SimasNumber = mp.SimasNumber
		out.FoundedYear = mp.FoundedYear
		out.DistrictCode = mp.DistrictCode
		out.DistrictName = mp.DistrictName
		out.SubDistrictCode = mp.SubDistrictCode
		out.SubDistrictName = mp.SubDistrictName
		if mp.FullAddress != "" {
			out.FullAddress = mp.FullAddress
			out.Address = mp.FullAddress
		}
		out.PostalCode = mp.PostalCode
		out.Phone = mp.Phone
		out.Email = mp.Email
		out.GoogleMapsURL = mp.GoogleMapsURL
		if mp.Latitude != nil {
			out.Latitude = mp.Latitude
		}
		if mp.Longitude != nil {
			out.Longitude = mp.Longitude
		}
		out.Typology = mp.Typology
		out.Capacity = mp.Capacity
		out.KeNUanIdentity = mp.KeNUanIdentity
		out.LandStatus = mp.LandStatus
		out.BuildingStatus = mp.BuildingStatus
		out.CompletionPercentage = mp.CompletionPercentage
		out.VerificationStatus = mp.VerificationStatus
		out.PublicationStatus = mp.PublicationStatus
		out.VerifiedAt = mp.VerifiedAt
		out.PublishedAt = mp.PublishedAt
		if mp.DistrictName != "" {
			if mp.SubDistrictName != "" {
				out.Region = mp.SubDistrictName + ", " + mp.DistrictName
			} else {
				out.Region = mp.DistrictName
			}
		}
	}

	out.LTMNUTier = entity.ParseLTMNUTier(out.LTMNUCode, out.VerificationStatus, out.PublicationStatus)
	out.QREligible, out.PublicProfileURL = entity.ResolveMosqueQRMetadata(uc.resolvedPublicBaseURL(), out.LTMNUCode, out.VerificationStatus)

	return out
}

// GetTenantBySlug resolves a public mosque subdomain slug to its tenant configuration.
func (uc *TenantUseCase) GetTenantBySlug(ctx context.Context, rawSlug string) (*entity.TenantConfig, error) {
	slug, err := entity.NormalizeAndValidateSlug(rawSlug)
	if err != nil {
		return nil, err
	}
	return uc.repo.GetTenantBySlug(ctx, slug)
}

// GetPublicIdentity returns lightweight public mosque identity for the login page badge
// on a tenant subdomain (<slug>.ltmnukotatangerang.com) without requiring authentication.
func (uc *TenantUseCase) GetPublicIdentity(ctx context.Context, rawSlug string) (*entity.PublicTenantIdentity, error) {
	cfg, err := uc.GetTenantBySlug(ctx, rawSlug)
	if err != nil {
		return nil, err
	}
	return &entity.PublicTenantIdentity{
		TenantID:   cfg.TenantID,
		Slug:       cfg.Slug,
		MosqueName: cfg.MosqueName,
		MosqueCode: cfg.MosqueCode,
		MosqueType: cfg.MosqueType,
		Region:     cfg.Region,
		Status:     cfg.Status,
	}, nil
}

// GetSessionContext aggregates the authenticated user's profile, effective finance or platform role,
// onboarding flag, and mosque tenant summary for GET /api/v1/tenants/session.
func (uc *TenantUseCase) GetSessionContext(ctx context.Context) (*entity.SessionContext, error) {
	userID, ok := tenantctx.UserID(ctx)
	if !ok || userID == uuid.Nil {
		return nil, domain.ErrMissingUserID
	}
	role, _ := tenantctx.Role(ctx)
	profile, _ := tenantctx.ActorProfileFromContext(ctx)

	user := entity.SessionUser{
		ID:           userID,
		Name:         profile.Name,
		Email:        profile.Email,
		Username:     profile.Username,
		PlatformRole: role,
	}

	if role == tenantctx.RoleSuperAdmin || role == tenantctx.RoleAdminLTMNU {
		return &entity.SessionContext{
			User:               user,
			EffectiveRole:      role,
			IsPlatformRole:     true,
			OnboardingRequired: false,
			Tenant:             nil,
		}, nil
	}

	tenantID, hasTenant := tenantctx.TenantID(ctx)
	if (!hasTenant || tenantID == uuid.Nil) && profile.MosqueID != nil {
		tenantID = *profile.MosqueID
		hasTenant = tenantID != uuid.Nil
	}
	if !hasTenant || tenantID == uuid.Nil {
		return nil, domain.ErrMissingTenantID
	}

	cfg, err := uc.repo.GetTenantByID(ctx, tenantID)
	if err != nil {
		if errors.Is(err, domain.ErrTenantNotFound) {
			tid := tenantID
			return &entity.SessionContext{
				User:               user,
				EffectiveRole:      string(entity.FinanceRoleOwner),
				IsPlatformRole:     false,
				OnboardingRequired: true,
				TenantID:           &tid,
				Tenant:             nil,
			}, nil
		}
		return nil, err
	}

	effectiveRole := string(entity.FinanceRoleStaff)
	member, memErr := uc.repo.GetMember(tenantctx.WithTenantID(ctx, tenantID), userID)
	if memErr != nil {
		if !errors.Is(memErr, domain.ErrMemberNotFound) {
			return nil, memErr
		}
		if cfg.ActivatedBy == userID {
			effectiveRole = string(entity.FinanceRoleOwner)
		}
	} else if member.IsActive {
		effectiveRole = string(member.FinanceRole)
	} else if cfg.ActivatedBy == userID {
		effectiveRole = string(entity.FinanceRoleOwner)
	}

	planCode := cfg.PlanCode
	if planCode == "" {
		planCode = "FREE"
	}
	subStatus := cfg.SubscriptionStatus
	if subStatus == "" {
		subStatus = "ACTIVE"
	}

	tid := cfg.TenantID
	return &entity.SessionContext{
		User:               user,
		EffectiveRole:      effectiveRole,
		IsPlatformRole:     false,
		OnboardingRequired: false,
		TenantID:           &tid,
		Tenant: &entity.SessionTenant{
			TenantID:                  cfg.TenantID,
			Slug:                      cfg.Slug,
			CustomDomain:              cfg.CustomDomain,
			MosqueName:                cfg.MosqueName,
			MosqueCode:                cfg.MosqueCode,
			MosqueType:                cfg.MosqueType,
			Region:                    cfg.Region,
			Status:                    cfg.Status,
			PlanCode:                  planCode,
			SubscriptionStatus:        subStatus,
			ApprovalThreshold:         cfg.ApprovalThreshold,
			PublicTransparencyEnabled: cfg.PublicTransparencyEnabled,
		},
	}, nil
}

// UpdateTenantConfig updates mutable settings for the current tenant.
// Requires finance role OWNER or platform role SUPER_ADMIN.
func (uc *TenantUseCase) UpdateTenantConfig(ctx context.Context, in UpdateTenantConfigInput) (*entity.TenantConfig, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	if err := uc.requireOwnerOrSuperAdmin(ctx); err != nil {
		return nil, err
	}

	current, err := uc.repo.GetTenantConfig(ctx)
	if err != nil {
		return nil, err
	}

	if in.Timezone != nil && *in.Timezone != "" {
		current.Timezone = *in.Timezone
	}
	if in.ApprovalThreshold != nil {
		if *in.ApprovalThreshold < 0 {
			return nil, domain.ErrInvalidThreshold
		}
		current.ApprovalThreshold = *in.ApprovalThreshold
	}
	if in.PublicTransparencyEnabled != nil {
		current.PublicTransparencyEnabled = *in.PublicTransparencyEnabled
	}
	if in.CustomDomain != nil {
		trimmed := strings.TrimSpace(*in.CustomDomain)
		if trimmed != "" {
			planCode := current.PlanCode
			subStatus := current.SubscriptionStatus
			if full, getErr := uc.repo.GetTenantByID(ctx, current.TenantID); getErr == nil && full != nil {
				if full.PlanCode != "" {
					planCode = full.PlanCode
				}
				if full.SubscriptionStatus != "" {
					subStatus = full.SubscriptionStatus
				}
			}
			if !entity.CanUseFeature(entity.NormalizePlanCode(planCode), subStatus, "custom_domain") {
				return nil, fmt.Errorf("Fitur Custom Domain memerlukan paket PRO atau ENTERPRISE: %w", domain.ErrPlanUpgradeRequired)
			}
		}
		current.CustomDomain = in.CustomDomain
	}

	return uc.repo.UpdateTenantConfig(ctx, *current)
}

// ListMembers returns all finance role assignments for the current tenant.
func (uc *TenantUseCase) ListMembers(ctx context.Context) ([]entity.FinanceMember, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	return uc.repo.ListMembers(ctx)
}

// UpsertMember assigns or updates a user's finance role in the current tenant.
// Requires finance role OWNER or platform role SUPER_ADMIN.
func (uc *TenantUseCase) UpsertMember(ctx context.Context, in UpsertMemberInput) (*entity.FinanceMember, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return nil, domain.ErrMissingTenantID
	}
	actorID, ok := tenantctx.UserID(ctx)
	if !ok {
		return nil, domain.ErrMissingUserID
	}
	if err := uc.requireOwnerOrSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if in.UserID == uuid.Nil {
		return nil, domain.ErrMissingUserID
	}
	if !in.FinanceRole.IsValid() {
		return nil, domain.ErrInvalidFinanceRole
	}

	memberID, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate member uuid: %w", err)
	}
	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}

	// Enforce SaaS plan active member quota (FREE=3, PRO=15, ENTERPRISE=unlimited) before adding or reactivating a member.
	if isActive {
		plan := entity.PlanFree
		if cfg, cfgErr := uc.repo.GetTenantByID(ctx, tenantID); cfgErr == nil && cfg != nil && cfg.PlanCode != "" {
			plan = entity.NormalizePlanCode(cfg.PlanCode)
		} else if cfg, cfgErr := uc.repo.GetTenantConfig(ctx); cfgErr == nil && cfg != nil && cfg.PlanCode != "" {
			plan = entity.NormalizePlanCode(cfg.PlanCode)
		}
		if maxMembers := entity.MaxActiveMembers(plan); maxMembers > 0 {
			existingMembers, listErr := uc.repo.ListMembers(ctx)
			if listErr != nil {
				return nil, fmt.Errorf("check member quota: %w", listErr)
			}
			activeCount := 0
			alreadyActive := false
			for _, m := range existingMembers {
				if m.IsActive {
					activeCount++
					if m.UserID == in.UserID {
						alreadyActive = true
					}
				}
			}
			if !alreadyActive && activeCount >= maxMembers {
				return nil, fmt.Errorf("Kuota pengurus aktif paket %s maksimal %d orang. Silakan upgrade ke PRO atau ENTERPRISE: %w", plan, maxMembers, domain.ErrMemberQuotaExceeded)
			}
		}
	}

	return uc.repo.UpsertMember(ctx, entity.FinanceMember{
		ID:          memberID,
		TenantID:    tenantID,
		UserID:      in.UserID,
		FinanceRole: in.FinanceRole,
		IsActive:    isActive,
		AssignedBy:  actorID,
	})
}

// VerifyMembership checks whether userID is an active finance member of tenantID.
func (uc *TenantUseCase) VerifyMembership(ctx context.Context, tenantID, userID uuid.UUID) (*MembershipVerification, error) {
	if tenantID == uuid.Nil {
		return nil, domain.ErrMissingTenantID
	}
	if userID == uuid.Nil {
		return nil, domain.ErrMissingUserID
	}

	scopedCtx := tenantctx.WithTenantID(ctx, tenantID)
	member, err := uc.repo.GetMember(scopedCtx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrMemberNotFound) {
			return &MembershipVerification{IsMember: false, IsActive: false}, nil
		}
		return nil, err
	}

	return &MembershipVerification{
		IsMember:    true,
		IsActive:    member.IsActive,
		FinanceRole: member.FinanceRole,
	}, nil
}

func (uc *TenantUseCase) requireOwnerOrSuperAdmin(ctx context.Context) error {
	if role, ok := tenantctx.Role(ctx); ok && role == tenantctx.RoleSuperAdmin {
		return nil
	}
	userID, ok := tenantctx.UserID(ctx)
	if !ok {
		return domain.ErrMissingUserID
	}
	member, err := uc.repo.GetMember(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrMemberNotFound) {
			return domain.ErrForbiddenRole
		}
		return err
	}
	if !member.IsActive || member.FinanceRole != entity.FinanceRoleOwner {
		return domain.ErrForbiddenRole
	}
	return nil
}

func requireSuperAdmin(ctx context.Context) error {
	if role, ok := tenantctx.Role(ctx); ok && role == tenantctx.RoleSuperAdmin {
		return nil
	}
	return domain.ErrForbiddenRole
}

func requirePlatformAdmin(ctx context.Context) error {
	if role, ok := tenantctx.Role(ctx); ok && (role == tenantctx.RoleSuperAdmin || role == tenantctx.RoleAdminLTMNU) {
		return nil
	}
	return domain.ErrForbiddenRole
}

// GetAdoptionStats returns aggregated Masjid & Musholla adoption metrics per region/kecamatan
// for SUPER_ADMIN & ADMIN_LTMNU without exposing any private mosque cash balances.
func (uc *TenantUseCase) GetAdoptionStats(ctx context.Context) (*entity.AdoptionStats, error) {
	if err := requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	regions, err := uc.repo.GetAdoptionStats(ctx)
	if err != nil {
		return nil, err
	}
	stats := &entity.AdoptionStats{
		ByRegion: make([]entity.RegionAdoptionStat, 0, len(regions)),
	}
	for _, r := range regions {
		if r.TotalTenants > 0 {
			r.PublicTransparencyPercent = roundPercent(r.PublicTransparencyCount, r.TotalTenants)
		}
		stats.TotalTenants += r.TotalTenants
		stats.MasjidCount += r.MasjidCount
		stats.MushollaCount += r.MushollaCount
		stats.ActiveCount += r.ActiveCount
		stats.PendingCount += r.PendingCount
		stats.SuspendedCount += r.SuspendedCount
		stats.PublicTransparencyCount += r.PublicTransparencyCount
		stats.ByRegion = append(stats.ByRegion, r)
	}
	if stats.TotalTenants > 0 {
		stats.PublicTransparencyPercent = roundPercent(stats.PublicTransparencyCount, stats.TotalTenants)
	}
	return stats, nil
}

// RequestSubscriptionUpgrade records an OWNER's upgrade request from FREE to PRO/ENTERPRISE.
func (uc *TenantUseCase) RequestSubscriptionUpgrade(ctx context.Context, in SubscriptionUpgradeInput) (*entity.SubscriptionUpgradeRequest, error) {
	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return nil, domain.ErrMissingTenantID
	}
	userID, ok := tenantctx.UserID(ctx)
	if !ok {
		return nil, domain.ErrMissingUserID
	}
	if err := uc.requireOwnerOrSuperAdmin(ctx); err != nil {
		return nil, err
	}
	target := strings.ToUpper(strings.TrimSpace(in.TargetPlan))
	if target != "PRO" && target != "ENTERPRISE" {
		return nil, domain.ErrInvalidTargetPlan
	}

	currentPlan := "FREE"
	if cfg, err := uc.repo.GetTenantByID(ctx, tenantID); err == nil && cfg != nil && cfg.PlanCode != "" {
		currentPlan = cfg.PlanCode
	}

	reqID, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate upgrade request uuid: %w", err)
	}

	req := entity.SubscriptionUpgradeRequest{
		ID:           reqID,
		TenantID:     tenantID,
		CurrentPlan:  currentPlan,
		TargetPlan:   target,
		ContactName:  strings.TrimSpace(in.ContactName),
		ContactPhone: strings.TrimSpace(in.ContactPhone),
		Notes:        strings.TrimSpace(in.Notes),
		Status:       "PENDING",
		RequestedBy:  userID,
	}

	payload, err := json.Marshal(map[string]any{
		"request_id":    req.ID.String(),
		"tenant_id":     req.TenantID.String(),
		"current_plan":  req.CurrentPlan,
		"target_plan":   req.TargetPlan,
		"contact_name":  req.ContactName,
		"contact_phone": req.ContactPhone,
		"notes":         req.Notes,
		"requested_by":  req.RequestedBy.String(),
		"requested_at":  time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal subscription upgrade payload: %w", err)
	}

	return uc.repo.CreateSubscriptionUpgradeRequest(ctx, req, payload)
}

// ListMySubscriptionUpgrades returns the current tenant's subscription upgrade history (OWNER or SUPER_ADMIN).
func (uc *TenantUseCase) ListMySubscriptionUpgrades(ctx context.Context) ([]entity.SubscriptionUpgradeRequest, error) {
	if _, ok := tenantctx.TenantID(ctx); !ok {
		return nil, domain.ErrMissingTenantID
	}
	if err := uc.requireOwnerOrSuperAdmin(ctx); err != nil {
		return nil, err
	}
	return uc.repo.ListMySubscriptionUpgrades(ctx)
}

// ListSubscriptionUpgrades lists all tenants' subscription upgrade requests (SUPER_ADMIN only).
func (uc *TenantUseCase) ListSubscriptionUpgrades(ctx context.Context, status string, page, limit int) (*entity.SubscriptionUpgradeListResult, error) {
	if err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	st := strings.ToUpper(strings.TrimSpace(status))
	if st != "" && st != "PENDING" && st != "APPROVED" && st != "REJECTED" {
		return nil, domain.ErrInvalidReviewAction
	}
	return uc.repo.ListSubscriptionUpgrades(ctx, st, page, limit)
}

// ReviewSubscriptionUpgrade approves or rejects a tenant upgrade request atomically (SUPER_ADMIN only).
func (uc *TenantUseCase) ReviewSubscriptionUpgrade(ctx context.Context, in ReviewSubscriptionUpgradeInput) (*entity.SubscriptionUpgradeRequest, error) {
	if err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if in.RequestID == uuid.Nil {
		return nil, domain.ErrUpgradeRequestNotFound
	}
	action := strings.ToUpper(strings.TrimSpace(in.Action))
	if action != "APPROVE" && action != "REJECT" {
		return nil, domain.ErrInvalidReviewAction
	}
	reviewerID, _ := tenantctx.UserID(ctx)
	if reviewerID == uuid.Nil {
		reviewerID = uuid.Must(uuid.NewV7())
	}
	return uc.repo.ReviewSubscriptionUpgrade(ctx, in.RequestID, action, reviewerID, strings.TrimSpace(in.Notes))
}

// UpdateTenantSubscription directly updates a tenant's plan_code & status (SUPER_ADMIN only).
func (uc *TenantUseCase) UpdateTenantSubscription(ctx context.Context, in UpdateTenantSubscriptionInput) (*entity.Subscription, error) {
	if err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if in.TenantID == uuid.Nil {
		return nil, domain.ErrMissingTenantID
	}
	plan := entity.PlanCode(strings.ToUpper(strings.TrimSpace(string(in.PlanCode))))
	if !plan.IsValid() {
		return nil, domain.ErrInvalidPlanCode
	}
	subStatus := entity.SubscriptionStatus(strings.ToUpper(strings.TrimSpace(string(in.Status))))
	if subStatus == "" {
		subStatus = entity.SubStatusActive
	}
	if !subStatus.IsValid() {
		return nil, domain.ErrInvalidSubscriptionStatus
	}
	return uc.repo.UpsertTenantSubscription(ctx, entity.Subscription{
		TenantID:         in.TenantID,
		PlanCode:         string(plan),
		Status:           string(subStatus),
		CurrentPeriodEnd: in.CurrentPeriodEnd,
	})
}

func roundPercent(part, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return math.Round((float64(part)*100.0/float64(total))*100) / 100
}

// ListTenants returns a paginated list of mosque tenants across the platform (SUPER_ADMIN only).
func (uc *TenantUseCase) ListTenants(ctx context.Context, filter entity.TenantListFilter) (*entity.TenantListResult, error) {
	if err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if filter.Status != "" {
		st := entity.TenantStatus(strings.ToUpper(strings.TrimSpace(filter.Status)))
		if !st.IsValid() {
			return nil, domain.ErrInvalidTenantStatus
		}
		filter.Status = string(st)
	}
	return uc.repo.ListTenants(ctx, filter)
}

// GetTenantByID returns detailed configuration & metadata for a single mosque tenant (SUPER_ADMIN only).
func (uc *TenantUseCase) GetTenantByID(ctx context.Context, tenantID uuid.UUID) (*entity.TenantConfig, error) {
	if err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if tenantID == uuid.Nil {
		return nil, domain.ErrMissingTenantID
	}
	return uc.repo.GetTenantByID(ctx, tenantID)
}

// UpdateTenantStatus activates or suspends a mosque tenant (SUPER_ADMIN only)
// and invalidates the slug cache in Redis for api-gateway.
func (uc *TenantUseCase) UpdateTenantStatus(ctx context.Context, tenantID uuid.UUID, status entity.TenantStatus) (*entity.TenantConfig, error) {
	if err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if tenantID == uuid.Nil {
		return nil, domain.ErrMissingTenantID
	}
	normalized := entity.TenantStatus(strings.ToUpper(strings.TrimSpace(string(status))))
	if normalized != entity.TenantStatusActive && normalized != entity.TenantStatusSuspended {
		return nil, domain.ErrInvalidTenantStatus
	}

	updated, err := uc.repo.UpdateTenantStatus(ctx, tenantID, normalized)
	if err != nil {
		return nil, err
	}
	if uc.cacheInvalidator != nil && updated.Slug != "" {
		_ = uc.cacheInvalidator.InvalidateSlug(ctx, updated.Slug)
	}
	return updated, nil
}

var nonSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

// SyncMosquesFromTakmirDigital pulls master mosque/musholla records from TakmirDigital
// `/api/public/directory` and idempotently upserts metadata into tenant_iam_db (SUPER_ADMIN only).
func (uc *TenantUseCase) SyncMosquesFromTakmirDigital(ctx context.Context) (*entity.SyncResult, error) {
	if err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if uc.directoryClient == nil {
		return nil, errors.New("takmir directory client is not configured")
	}
	actorID, ok := tenantctx.UserID(ctx)
	if !ok {
		actorID = uuid.Must(uuid.NewV7())
	}

	records, err := uc.directoryClient.ListAllDirectory(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch takmir directory: %w", err)
	}

	res := &entity.SyncResult{
		TotalFetched: len(records),
		SyncedAt:     time.Now().UTC(),
	}

	for _, rec := range records {
		if rec.ID == uuid.Nil {
			res.FailedCount++
			continue
		}
		var codePtr *string
		if rec.Code != "" {
			c := rec.Code
			codePtr = &c
		}
		slug := buildStableSlug(rec.Code, rec.Name, rec.ID)
		_, upsertErr := uc.repo.UpsertMosqueMetadata(ctx, entity.MosqueMetadata{
			TenantID:   rec.ID,
			Slug:       slug,
			MosqueName: rec.Name,
			MosqueCode: codePtr,
			MosqueType: rec.Type,
			Address:    rec.Address,
			Region:     rec.Region,
			Latitude:   rec.Latitude,
			Longitude:  rec.Longitude,
			SyncedBy:   actorID,
		})
		if upsertErr != nil {
			res.FailedCount++
			continue
		}
		res.SyncedCount++
	}
	return res, nil
}

func buildStableSlug(code, name string, id uuid.UUID) string {
	base := strings.ToLower(strings.TrimSpace(code))
	if base == "" {
		base = strings.ToLower(strings.TrimSpace(name))
	}
	base = strings.Trim(nonSlugChars.ReplaceAllString(base, "-"), "-")
	if len(base) < 3 {
		idHex := strings.ReplaceAll(id.String(), "-", "")
		base = "mosque-" + idHex[len(idHex)-8:]
	}
	if len(base) > 90 {
		base = strings.TrimRight(base[:90], "-")
	}
	return base
}
