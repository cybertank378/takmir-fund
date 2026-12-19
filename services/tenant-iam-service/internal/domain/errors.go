package domain

import "errors"

var (
	ErrTenantNotFound      = errors.New("tenant config not found")
	ErrTenantAlreadyActive = errors.New("tenant is already activated")
	ErrSlugAlreadyUsed     = errors.New("tenant slug is already in use")
	ErrMemberNotFound      = errors.New("tenant finance member not found")
	ErrForbiddenRole       = errors.New("insufficient finance role permission")
	ErrInvalidSlug         = errors.New("invalid tenant slug")
	ErrInvalidThreshold    = errors.New("approval_threshold must be >= 0")
	ErrInvalidFinanceRole  = errors.New("invalid finance role")
	ErrInvalidTenantStatus = errors.New("invalid tenant status")
	ErrMissingTenantID     = errors.New("missing tenant_id in context")
	ErrMissingUserID       = errors.New("missing user_id in context")
	ErrDemoModeDisabled    = errors.New("demo mode is disabled")
	ErrInvalidDemoPersona  = errors.New("invalid demo persona")
	ErrInvalidTargetPlan   = errors.New("target_plan must be PRO or ENTERPRISE")
)
