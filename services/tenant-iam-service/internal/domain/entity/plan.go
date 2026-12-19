package entity

import "strings"

// PlanCode represents the SaaS subscription tier of a mosque tenant.
type PlanCode string

const (
	PlanFree       PlanCode = "FREE"
	PlanPro        PlanCode = "PRO"
	PlanEnterprise PlanCode = "ENTERPRISE"
)

// NormalizePlanCode normalizes a raw plan code string; defaults empty to FREE.
func NormalizePlanCode(raw string) PlanCode {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case string(PlanPro), "PRO_MASJID":
		return PlanPro
	case string(PlanEnterprise):
		return PlanEnterprise
	case "", string(PlanFree):
		return PlanFree
	default:
		return PlanCode(strings.ToUpper(strings.TrimSpace(raw)))
	}
}

// IsValid reports whether the plan code is FREE, PRO, or ENTERPRISE.
func (p PlanCode) IsValid() bool {
	switch p {
	case PlanFree, PlanPro, PlanEnterprise:
		return true
	default:
		return false
	}
}

// Rank returns the tier ordinal: FREE=1, PRO=2, ENTERPRISE=3 (0 for unknown).
func (p PlanCode) Rank() int {
	switch p {
	case PlanFree:
		return 1
	case PlanPro:
		return 2
	case PlanEnterprise:
		return 3
	default:
		return 0
	}
}

// SubscriptionStatus represents the lifecycle state of a tenant's SaaS subscription.
type SubscriptionStatus string

const (
	SubStatusActive   SubscriptionStatus = "ACTIVE"
	SubStatusTrial    SubscriptionStatus = "TRIAL"
	SubStatusPastDue  SubscriptionStatus = "PAST_DUE"
	SubStatusCanceled SubscriptionStatus = "CANCELED"
)

// IsValid reports whether the subscription status is one of the allowed enum values.
func (s SubscriptionStatus) IsValid() bool {
	switch s {
	case SubStatusActive, SubStatusTrial, SubStatusPastDue, SubStatusCanceled:
		return true
	default:
		return false
	}
}

// IsEntitled reports whether the subscription status grants paid feature entitlements.
func (s SubscriptionStatus) IsEntitled() bool {
	return s == SubStatusActive || s == SubStatusTrial
}

// MaxActiveMembers returns the maximum number of active finance members allowed for the plan.
// 0 means unlimited (ENTERPRISE).
func MaxActiveMembers(plan PlanCode) int {
	switch NormalizePlanCode(string(plan)) {
	case PlanEnterprise:
		return 0
	case PlanPro:
		return 15
	default:
		return 3
	}
}

// CanUseFeature checks whether a tenant on `plan` with `subStatus` is entitled to use `feature`.
func CanUseFeature(plan PlanCode, subStatus string, feature string) bool {
	normPlan := NormalizePlanCode(string(plan))
	if !normPlan.IsValid() {
		return false
	}

	normStatus := SubscriptionStatus(strings.ToUpper(strings.TrimSpace(subStatus)))
	if normStatus == "" {
		normStatus = SubStatusActive
	}
	if !normStatus.IsEntitled() {
		return false
	}

	var required PlanCode
	switch strings.ToLower(strings.TrimSpace(feature)) {
	case "custom_domain", "bank_reconciliation", "recurring_pledges":
		required = PlanPro
	case "unlimited_users", "annual_donor_summary":
		required = PlanEnterprise
	default:
		return false
	}

	return normPlan.Rank() >= required.Rank()
}
