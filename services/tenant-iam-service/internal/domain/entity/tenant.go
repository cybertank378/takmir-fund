package entity

import (
	"encoding/json"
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
	TenantStatusSuspended TenantStatus = "SUSPENDED"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// NormalizeAndValidateSlug normalizes a mosque subdomain slug and validates its format.
func NormalizeAndValidateSlug(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if len(s) < 3 || len(s) > 100 || !slugPattern.MatchString(s) {
		return "", domain.ErrInvalidSlug
	}
	return s, nil
}

// TenantConfig stores financial & SaaS configuration for a mosque (TenantID == db_takmir.mosques.id).
type TenantConfig struct {
	TenantID                  uuid.UUID       `json:"tenant_id"`
	Slug                      string          `json:"slug"`
	CustomDomain              *string         `json:"custom_domain,omitempty"`
	Timezone                  string          `json:"timezone"`
	ApprovalThreshold         int64           `json:"approval_threshold"` // Rupiah integer (int64)
	PublicTransparencyEnabled bool            `json:"public_transparency_enabled"`
	PaymentGatewayConfig      json.RawMessage `json:"payment_gateway_config"`
	Status                    TenantStatus    `json:"status"`
	ActivatedBy               uuid.UUID       `json:"activated_by"`
	CreatedAt                 time.Time       `json:"created_at"`
	UpdatedAt                 time.Time       `json:"updated_at"`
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
