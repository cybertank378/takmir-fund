package tenantctx

import (
	"context"

	"github.com/google/uuid"
)

// Role constants aligned with TakmirDigital RBAC (docs/dokumentasi_api_takmir_digital.md).
const (
	RolePengurusMasjid = "PENGURUS_MASJID"
	RoleAdminLTMNU     = "ADMIN_LTMNU"
	RoleSuperAdmin     = "SUPER_ADMIN"
)

type ctxKey uint8

const (
	keyTenantID ctxKey = iota + 1
	keyUserID
	keyRole
	keyRequestID
	keyActorProfile
)

// ActorProfile holds the authenticated actor's identity metadata propagated from TakmirDigital.
type ActorProfile struct {
	ID       uuid.UUID
	Name     string
	Email    string
	Username string
	Phone    string
	Role     string
	MosqueID *uuid.UUID
}

// WithTenantID returns a copy of ctx carrying the tenant (mosque) UUID.
func WithTenantID(ctx context.Context, tenantID uuid.UUID) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, keyTenantID, tenantID)
}

// TenantID extracts the tenant UUID from ctx.
// It returns (uuid.Nil, false) if ctx is nil, the value is absent, or the UUID is uuid.Nil.
func TenantID(ctx context.Context) (uuid.UUID, bool) {
	if ctx == nil {
		return uuid.Nil, false
	}
	id, ok := ctx.Value(keyTenantID).(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

// WithUserID returns a copy of ctx carrying the authenticated user UUID.
func WithUserID(ctx context.Context, userID uuid.UUID) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, keyUserID, userID)
}

// UserID extracts the user UUID from ctx.
// It returns (uuid.Nil, false) if ctx is nil, the value is absent, or the UUID is uuid.Nil.
func UserID(ctx context.Context) (uuid.UUID, bool) {
	if ctx == nil {
		return uuid.Nil, false
	}
	id, ok := ctx.Value(keyUserID).(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

// WithRole returns a copy of ctx carrying the actor's RBAC role.
func WithRole(ctx context.Context, role string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, keyRole, role)
}

// Role extracts the actor's RBAC role from ctx.
// It returns ("", false) if ctx is nil, the value is absent, or the role is empty.
func Role(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	role, ok := ctx.Value(keyRole).(string)
	if !ok || role == "" {
		return "", false
	}
	return role, true
}

// WithRequestID returns a copy of ctx carrying the request correlation ID.
func WithRequestID(ctx context.Context, requestID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, keyRequestID, requestID)
}

// RequestID extracts the request correlation ID from ctx.
// It returns ("", false) if ctx is nil, the value is absent, or the ID is empty.
func RequestID(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	reqID, ok := ctx.Value(keyRequestID).(string)
	if !ok || reqID == "" {
		return "", false
	}
	return reqID, true
}

// WithActorProfile returns a copy of ctx carrying the full authenticated actor profile.
func WithActorProfile(ctx context.Context, profile ActorProfile) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, keyActorProfile, profile)
}

// ActorProfileFromContext extracts the authenticated ActorProfile from ctx.
// It returns (ActorProfile{}, false) if ctx is nil, absent, or has uuid.Nil ID.
func ActorProfileFromContext(ctx context.Context) (ActorProfile, bool) {
	if ctx == nil {
		return ActorProfile{}, false
	}
	p, ok := ctx.Value(keyActorProfile).(ActorProfile)
	if !ok || p.ID == uuid.Nil {
		return ActorProfile{}, false
	}
	return p, true
}
