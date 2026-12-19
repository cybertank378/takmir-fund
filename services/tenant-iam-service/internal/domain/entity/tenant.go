package entity

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
)

// FinanceRole defines financial segregation-of-duties roles inside a mosque tenant.
type FinanceRole string

const (
	FinanceRoleOwner     FinanceRole = "OWNER"     // Ketua DKM: approve expenses > threshold, close period, manage members
	FinanceRoleTreasurer FinanceRole = "TREASURER" // Bendahara: record income/expense/transfer, reverse journals
	FinanceRoleAuditor   FinanceRole = "AUDITOR"   // Pengawas: read-only access to all financial reports & audit trail
	FinanceRoleStaff     FinanceRole = "STAFF"     // Operator: limited operational support
)

// IsValid reports whether the finance role is one of the allowed enum values.
func (r FinanceRole) IsValid() bool {
	switch r {
	case FinanceRoleOwner, FinanceRoleTreasurer, FinanceRoleAuditor, FinanceRoleStaff:
		return true
	default:
		return false
	}
}

// TenantStatus represents the operational status of a mosque tenant in TakmirFund.
type TenantStatus string

const (
	TenantStatusActive    TenantStatus = "ACTIVE"
	TenantStatusPending   TenantStatus = "PENDING"
	TenantStatusSuspended TenantStatus = "SUSPENDED"
)

// IsValid reports whether the tenant status is one of the allowed enum values.
func (s TenantStatus) IsValid() bool {
	switch s {
	case TenantStatusActive, TenantStatusPending, TenantStatusSuspended:
		return true
	default:
		return false
	}
}

var (
	slugPattern      = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	ltmnuTierPattern = regexp.MustCompile(`(?i)^LTMNU-(?:MA|MU)-(T[123])(?:\b|\s|-)`)
)

const DefaultTakmirDigitalPublicURL = "https://takmirdigital.ltmnukotatangerang.com"

// ParseLTMNUTier extracts T1, T2, or T3 from an official LTMNU registration code
// (`LTMNU-<MA|MU>-<T1|T2|T3> <WILAYAH><URUT>`). For legacy codes without an explicit tier segment,
// it returns "T2" when both TERVERIFIKASI and DISETUJUI, otherwise "T1".
func ParseLTMNUTier(ltmnuCode, verificationStatus, publicationStatus string) string {
	if matches := ltmnuTierPattern.FindStringSubmatch(strings.TrimSpace(ltmnuCode)); len(matches) == 2 {
		return strings.ToUpper(matches[1])
	}
	if strings.EqualFold(strings.TrimSpace(verificationStatus), "TERVERIFIKASI") &&
		strings.EqualFold(strings.TrimSpace(publicationStatus), "DISETUJUI") {
		return "T2"
	}
	return "T1"
}

// ResolveMosqueQRMetadata determines whether a mosque/musholla is eligible for an official LTMNU QR Code
// (only when verification_status == "TERVERIFIKASI" and ltmnu_code is non-empty) and builds its public profile URL.
func ResolveMosqueQRMetadata(publicBaseURL, ltmnuCode, verificationStatus string) (qrEligible bool, publicProfileURL string) {
	code := strings.TrimSpace(ltmnuCode)
	if !strings.EqualFold(strings.TrimSpace(verificationStatus), "TERVERIFIKASI") || code == "" {
		return false, ""
	}
	base := strings.TrimRight(strings.TrimSpace(publicBaseURL), "/")
	if base == "" {
		base = DefaultTakmirDigitalPublicURL
	}
	return true, fmt.Sprintf("%s/profil/%s", base, url.PathEscape(code))
}

// NormalizeAndValidateSlug normalizes a mosque subdomain slug and validates its format.
func NormalizeAndValidateSlug(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if len(s) < 3 || len(s) > 100 || !slugPattern.MatchString(s) {
		return "", domain.ErrInvalidSlug
	}
	return s, nil
}

// CustomDomainStatus represents the DNS verification lifecycle of a mosque custom domain.
type CustomDomainStatus string

const (
	CustomDomainUnconfigured CustomDomainStatus = "UNCONFIGURED"
	CustomDomainPendingDNS   CustomDomainStatus = "PENDING_DNS"
	CustomDomainVerified     CustomDomainStatus = "VERIFIED"
	CustomDomainFailed       CustomDomainStatus = "FAILED"
)

// TenantConfig stores financial & SaaS configuration + synced master mosque metadata
// for a mosque (TenantID == db_takmir.mosques.id).
type TenantConfig struct {
	TenantID                  uuid.UUID       `json:"tenant_id"`
	Slug                      string          `json:"slug"`
	CustomDomain              *string         `json:"custom_domain,omitempty"`
	CustomDomainStatus        string          `json:"custom_domain_status,omitempty"`
	CustomDomainVerifyToken   *string         `json:"custom_domain_verify_token,omitempty"`
	CustomDomainVerifiedAt    *time.Time      `json:"custom_domain_verified_at,omitempty"`
	Timezone                  string          `json:"timezone"`
	ApprovalThreshold         int64           `json:"approval_threshold"` // Rupiah integer (int64)
	PublicTransparencyEnabled bool            `json:"public_transparency_enabled"`
	PaymentGatewayConfig      json.RawMessage `json:"payment_gateway_config"`
	Status                    TenantStatus    `json:"status"`
	ActivatedBy               uuid.UUID       `json:"activated_by"`
	MosqueName                string          `json:"mosque_name,omitempty"`
	MosqueCode                *string         `json:"mosque_code,omitempty"`
	MosqueType                string          `json:"mosque_type,omitempty"`
	Address                   string          `json:"address,omitempty"`
	Region                    string          `json:"region,omitempty"`
	Latitude                  *float64        `json:"latitude,omitempty"`
	Longitude                 *float64        `json:"longitude,omitempty"`
	SyncedAt                  *time.Time      `json:"synced_at,omitempty"`
	PlanCode                  string          `json:"plan_code,omitempty"`
	SubscriptionStatus        string          `json:"subscription_status,omitempty"`
	CreatedAt                 time.Time       `json:"created_at"`
	UpdatedAt                 time.Time       `json:"updated_at"`
}

// MosqueMetadata represents master mosque/musholla fields synced from TakmirDigital.
type MosqueMetadata struct {
	TenantID   uuid.UUID
	Slug       string
	MosqueName string
	MosqueCode *string
	MosqueType string
	Address    string
	Region     string
	Latitude   *float64
	Longitude  *float64
	SyncedBy   uuid.UUID
}

// TenantListFilter holds search, status, and pagination parameters for SUPER_ADMIN listing.
type TenantListFilter struct {
	Search string
	Status string
	Page   int
	Limit  int
}

// TenantListResult represents a paginated list of mosque tenants.
type TenantListResult struct {
	Items      []TenantConfig `json:"items"`
	Page       int            `json:"page"`
	Limit      int            `json:"limit"`
	Total      int64          `json:"total"`
	TotalPages int            `json:"total_pages"`
}

// SyncResult summarizes the outcome of POST /api/v1/tenants/sync.
type SyncResult struct {
	TotalFetched int       `json:"total_fetched"`
	SyncedCount  int       `json:"synced_count"`
	FailedCount  int       `json:"failed_count"`
	SyncedAt     time.Time `json:"synced_at"`
}

// SessionUser holds the authenticated user's profile returned by GET /api/v1/tenants/session.
type SessionUser struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Email        string    `json:"email"`
	Username     string    `json:"username"`
	PlatformRole string    `json:"platform_role"`
}

// SessionTenant holds the mosque's financial config & subscription summary for an active session.
type SessionTenant struct {
	TenantID                  uuid.UUID    `json:"tenant_id"`
	Slug                      string       `json:"slug"`
	CustomDomain              *string      `json:"custom_domain,omitempty"`
	MosqueName                string       `json:"mosque_name"`
	MosqueCode                *string      `json:"mosque_code,omitempty"`
	MosqueType                string       `json:"mosque_type"`
	Region                    string       `json:"region"`
	Status                    TenantStatus `json:"status"`
	PlanCode                  string       `json:"plan_code"`
	SubscriptionStatus        string       `json:"subscription_status"`
	ApprovalThreshold         int64        `json:"approval_threshold"`
	PublicTransparencyEnabled bool         `json:"public_transparency_enabled"`
}

// SessionContext aggregates user profile, effective finance/platform role, onboarding state,
// and tenant details for GET /api/v1/tenants/session and POST /api/v1/auth/demo-login.
type SessionContext struct {
	User               SessionUser    `json:"user"`
	EffectiveRole      string         `json:"effective_role"`
	IsPlatformRole     bool           `json:"is_platform_role"`
	IsDemo             bool           `json:"is_demo,omitempty"`
	OnboardingRequired bool           `json:"onboarding_required"`
	TenantID           *uuid.UUID     `json:"tenant_id,omitempty"`
	Tenant             *SessionTenant `json:"tenant"`
}

// DemoPersona describes one of the 6 pre-configured SaaS demo accounts exposed by
// GET /api/v1/auth/demo-personas when DEMO_MODE_ENABLED=true.
type DemoPersona struct {
	Persona        string `json:"persona"`
	AccountName    string `json:"account_name"`
	RoleLabel      string `json:"role_label"`
	WorkspaceGroup string `json:"workspace_group"` // PLATFORM | TENANT
	Description    string `json:"description"`
	MosqueName     string `json:"mosque_name,omitempty"`
}

// PublicTenantIdentity holds lightweight public mosque info for login page context badges
// served by GET /api/v1/public/{slug}/identity (no authentication required).
type PublicTenantIdentity struct {
	TenantID   uuid.UUID    `json:"tenant_id"`
	Slug       string       `json:"slug"`
	MosqueName string       `json:"mosque_name"`
	MosqueCode *string      `json:"mosque_code,omitempty"`
	MosqueType string       `json:"mosque_type"`
	Region     string       `json:"region"`
	Status     TenantStatus `json:"status"`
}

// FinanceMember maps a TakmirDigital user (db_takmir.users.id) to a financial role in a mosque.
type FinanceMember struct {
	ID          uuid.UUID   `json:"id"`
	TenantID    uuid.UUID   `json:"tenant_id"`
	UserID      uuid.UUID   `json:"user_id"`
	FinanceRole FinanceRole `json:"finance_role"`
	IsActive    bool        `json:"is_active"`
	AssignedBy  uuid.UUID   `json:"assigned_by"`
	CreatedAt   time.Time   `json:"created_at"`
	UpdatedAt   time.Time   `json:"updated_at"`
}

// Subscription represents a mosque's SaaS subscription tier.
type Subscription struct {
	ID               uuid.UUID  `json:"id"`
	TenantID         uuid.UUID  `json:"tenant_id"`
	PlanCode         string     `json:"plan_code"`
	Status           string     `json:"status"`
	CurrentPeriodEnd *time.Time `json:"current_period_end,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// RegionAdoptionStat holds non-financial adoption metrics aggregated per kecamatan/wilayah.
type RegionAdoptionStat struct {
	Region                    string  `json:"region"`
	TotalTenants              int64   `json:"total_tenants"`
	MasjidCount               int64   `json:"masjid_count"`
	MushollaCount             int64   `json:"musholla_count"`
	ActiveCount               int64   `json:"active_count"`
	PendingCount              int64   `json:"pending_count"`
	SuspendedCount            int64   `json:"suspended_count"`
	PublicTransparencyCount   int64   `json:"public_transparency_count"`
	PublicTransparencyPercent float64 `json:"public_transparency_percent"`
}

// AdoptionStats is the platform-wide & per-region adoption summary for SUPER_ADMIN & ADMIN_LTMNU.
// Strictly excludes any private mosque financial balances.
type AdoptionStats struct {
	TotalTenants              int64                `json:"total_tenants"`
	MasjidCount               int64                `json:"masjid_count"`
	MushollaCount             int64                `json:"musholla_count"`
	ActiveCount               int64                `json:"active_count"`
	PendingCount              int64                `json:"pending_count"`
	SuspendedCount            int64                `json:"suspended_count"`
	PublicTransparencyCount   int64                `json:"public_transparency_count"`
	PublicTransparencyPercent float64              `json:"public_transparency_percent"`
	ByRegion                  []RegionAdoptionStat `json:"by_region"`
}

// SubscriptionUpgradeRequest records an OWNER's request to upgrade from FREE to PRO/ENTERPRISE.
type SubscriptionUpgradeRequest struct {
	ID           uuid.UUID  `json:"id"`
	TenantID     uuid.UUID  `json:"tenant_id"`
	MosqueName   string     `json:"mosque_name,omitempty"`
	Slug         string     `json:"slug,omitempty"`
	CurrentPlan  string     `json:"current_plan"`
	TargetPlan   string     `json:"target_plan"`
	ContactName  string     `json:"contact_name,omitempty"`
	ContactPhone string     `json:"contact_phone,omitempty"`
	Notes        string     `json:"notes,omitempty"`
	Status       string     `json:"status"`
	RequestedBy  uuid.UUID  `json:"requested_by"`
	ReviewedBy   *uuid.UUID `json:"reviewed_by,omitempty"`
	ReviewedAt   *time.Time `json:"reviewed_at,omitempty"`
	ReviewNotes  string     `json:"review_notes,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// SubscriptionUpgradeListResult is a paginated list of upgrade requests for SUPER_ADMIN billing management.
type SubscriptionUpgradeListResult struct {
	Items      []SubscriptionUpgradeRequest `json:"items"`
	Page       int                          `json:"page"`
	Limit      int                          `json:"limit"`
	Total      int64                        `json:"total"`
	TotalPages int                          `json:"total_pages"`
}

// MasterMosqueProfile holds authoritative mosque/musholla identity data from TakmirDigital (`db_takmir.mosques`).
type MasterMosqueProfile struct {
	MosqueID             uuid.UUID `json:"mosque_id"`
	LTMNUCode            string    `json:"ltmnu_code"`
	MosqueName           string    `json:"mosque_name"`
	PopularName          string    `json:"popular_name"`
	MosqueType           string    `json:"mosque_type"` // MASJID | MUSHOLLA
	SimasRegistered      bool      `json:"simas_registered"`
	SimasNumber          *string   `json:"simas_number,omitempty"`
	FoundedYear          *int      `json:"founded_year,omitempty"`
	DistrictCode         string    `json:"district_code"`
	DistrictName         string    `json:"district_name"`
	SubDistrictCode      string    `json:"sub_district_code"`
	SubDistrictName      string    `json:"sub_district_name"`
	FullAddress          string    `json:"full_address"`
	PostalCode           string    `json:"postal_code"`
	Phone                string    `json:"phone,omitempty"`
	Email                string    `json:"email,omitempty"`
	GoogleMapsURL        string    `json:"google_maps_url,omitempty"`
	Latitude             *float64  `json:"latitude,omitempty"`
	Longitude            *float64  `json:"longitude,omitempty"`
	Typology             string    `json:"typology,omitempty"`
	Capacity             *int      `json:"capacity,omitempty"`
	KeNUanIdentity       string    `json:"ke_nuan_identity,omitempty"`
	LandStatus           string    `json:"land_status,omitempty"`
	BuildingStatus       string    `json:"building_status,omitempty"`
	CompletionPercentage int        `json:"completion_percentage"`
	VerificationStatus   string     `json:"verification_status"`
	PublicationStatus    string     `json:"publication_status"`
	VerifiedAt           *time.Time `json:"verified_at,omitempty"`
	PublishedAt          *time.Time `json:"published_at,omitempty"`
	LTMNUTier            string     `json:"ltmnu_tier,omitempty"`
	QREligible           bool       `json:"qr_eligible"`
	PublicProfileURL     string     `json:"public_profile_url,omitempty"`
}

// EnrichedTenantProfile merges TakmirAmanah financial config + subscription with authoritative TakmirDigital master data.
type EnrichedTenantProfile struct {
	TenantID uuid.UUID `json:"tenant_id"`

	// Official TakmirDigital master profile fields
	LTMNUCode            string   `json:"ltmnu_code"`
	MosqueName           string   `json:"mosque_name"`
	PopularName          string   `json:"popular_name,omitempty"`
	MosqueType           string   `json:"mosque_type"` // MASJID | MUSHOLLA
	SimasRegistered      bool     `json:"simas_registered"`
	SimasNumber          *string  `json:"simas_number,omitempty"`
	FoundedYear          *int     `json:"founded_year,omitempty"`
	DistrictCode         string   `json:"district_code,omitempty"`
	DistrictName         string   `json:"district_name,omitempty"`
	SubDistrictCode      string   `json:"sub_district_code,omitempty"`
	SubDistrictName      string   `json:"sub_district_name,omitempty"`
	FullAddress          string   `json:"full_address,omitempty"`
	PostalCode           string   `json:"postal_code,omitempty"`
	Phone                string   `json:"phone,omitempty"`
	Email                string   `json:"email,omitempty"`
	GoogleMapsURL        string   `json:"google_maps_url,omitempty"`
	Latitude             *float64 `json:"latitude,omitempty"`
	Longitude            *float64 `json:"longitude,omitempty"`
	Typology             string   `json:"typology,omitempty"`
	Capacity             *int     `json:"capacity,omitempty"`
	KeNUanIdentity       string   `json:"ke_nuan_identity,omitempty"`
	LandStatus           string   `json:"land_status,omitempty"`
	BuildingStatus       string   `json:"building_status,omitempty"`
	CompletionPercentage int        `json:"completion_percentage"`
	VerificationStatus   string     `json:"verification_status,omitempty"`
	PublicationStatus    string     `json:"publication_status,omitempty"`
	VerifiedAt           *time.Time `json:"verified_at,omitempty"`
	PublishedAt          *time.Time `json:"published_at,omitempty"`
	LTMNUTier            string     `json:"ltmnu_tier,omitempty"`
	QREligible           bool       `json:"qr_eligible"`
	PublicProfileURL     string     `json:"public_profile_url,omitempty"`

	// Legacy aliases kept for compatibility
	MosqueCode *string `json:"mosque_code,omitempty"`
	Address    string  `json:"address,omitempty"`
	Region     string  `json:"region,omitempty"`

	// TakmirAmanah financial & SaaS configuration fields
	Slug                      string          `json:"slug"`
	CustomDomain              *string         `json:"custom_domain,omitempty"`
	CustomDomainStatus        string          `json:"custom_domain_status"`
	CustomDomainVerifyToken   *string         `json:"custom_domain_verify_token,omitempty"`
	CustomDomainVerifiedAt    *time.Time      `json:"custom_domain_verified_at,omitempty"`
	CNAMETargetDomain         string          `json:"cname_target_domain,omitempty"`
	Timezone                  string          `json:"timezone"`
	ApprovalThreshold         int64           `json:"approval_threshold"` // Rupiah integer (int64)
	PublicTransparencyEnabled bool            `json:"public_transparency_enabled"`
	PaymentGatewayConfig      json.RawMessage `json:"payment_gateway_config,omitempty"`
	Status                    TenantStatus    `json:"status"`
	PlanCode                  string          `json:"plan_code"`
	SubscriptionStatus        string          `json:"subscription_status"`
	SyncedAt                  *time.Time      `json:"synced_at,omitempty"`
	CreatedAt                 time.Time       `json:"created_at"`
	UpdatedAt                 time.Time       `json:"updated_at"`
}

// EnrichedTenantListResult is a paginated list of EnrichedTenantProfile items.
type EnrichedTenantListResult struct {
	Items      []EnrichedTenantProfile `json:"items"`
	Page       int                     `json:"page"`
	Limit      int                     `json:"limit"`
	Total      int64                   `json:"total"`
	TotalPages int                     `json:"total_pages"`
}

// PublicDirectoryFilter holds query filters for GET /api/v1/public/directory.
type PublicDirectoryFilter struct {
	Search       string
	DistrictCode string
	Type         string // MASJID | MUSHOLLA
	Page         int
	Limit        int
}

// PublicDirectoryItem represents one public, verified & approved mosque/musholla entry
// (strictly excludes personal contact PII like phone/email).
type PublicDirectoryItem struct {
	TenantID                  uuid.UUID    `json:"tenant_id"`
	LTMNUCode                 string       `json:"ltmnu_code"`
	MosqueName                string       `json:"mosque_name"`
	PopularName               string       `json:"popular_name,omitempty"`
	MosqueType                string       `json:"mosque_type"`
	SimasRegistered           bool         `json:"simas_registered"`
	SimasNumber               *string      `json:"simas_number,omitempty"`
	FoundedYear               *int         `json:"founded_year,omitempty"`
	DistrictCode              string       `json:"district_code,omitempty"`
	DistrictName              string       `json:"district_name,omitempty"`
	SubDistrictCode           string       `json:"sub_district_code,omitempty"`
	SubDistrictName           string       `json:"sub_district_name,omitempty"`
	FullAddress               string       `json:"full_address,omitempty"`
	PostalCode                string       `json:"postal_code,omitempty"`
	GoogleMapsURL             string       `json:"google_maps_url,omitempty"`
	Latitude                  *float64     `json:"latitude,omitempty"`
	Longitude                 *float64     `json:"longitude,omitempty"`
	Typology                  string       `json:"typology,omitempty"`
	Capacity                  *int         `json:"capacity,omitempty"`
	KeNUanIdentity            string       `json:"ke_nuan_identity,omitempty"`
	VerificationStatus        string       `json:"verification_status"`
	PublicationStatus         string       `json:"publication_status"`
	VerifiedAt                *time.Time   `json:"verified_at,omitempty"`
	PublishedAt               *time.Time   `json:"published_at,omitempty"`
	LTMNUTier                 string       `json:"ltmnu_tier,omitempty"`
	QREligible                bool         `json:"qr_eligible"`
	PublicProfileURL          string       `json:"public_profile_url,omitempty"`
	Slug                      string       `json:"slug,omitempty"`
	PublicTransparencyEnabled bool         `json:"public_transparency_enabled"`
	TenantStatus              TenantStatus `json:"tenant_status,omitempty"`
}

// PublicDirectoryResult is the paginated response of GET /api/v1/public/directory.
type PublicDirectoryResult struct {
	Items      []PublicDirectoryItem `json:"items"`
	Page       int                   `json:"page"`
	Limit      int                   `json:"limit"`
	Total      int64                 `json:"total"`
	TotalPages int                   `json:"total_pages"`
}
