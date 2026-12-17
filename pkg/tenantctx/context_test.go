package tenantctx_test

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
)

func TestTenantID(t *testing.T) {
	validID := uuid.Must(uuid.NewV7())

	tests := []struct {
		name   string
		ctx    context.Context
		wantID uuid.UUID
		wantOK bool
	}{
		{
			name:   "nil context returns false",
			ctx:    nil,
			wantID: uuid.Nil,
			wantOK: false,
		},
		{
			name:   "empty context returns false",
			ctx:    context.Background(),
			wantID: uuid.Nil,
			wantOK: false,
		},
		{
			name:   "uuid.Nil returns false",
			ctx:    tenantctx.WithTenantID(context.Background(), uuid.Nil),
			wantID: uuid.Nil,
			wantOK: false,
		},
		{
			name:   "valid UUID returns true",
			ctx:    tenantctx.WithTenantID(context.Background(), validID),
			wantID: validID,
			wantOK: true,
		},
		{
			name:   "WithTenantID on nil parent context still works",
			ctx:    tenantctx.WithTenantID(nil, validID), //nolint:staticcheck // testing nil safety
			wantID: validID,
			wantOK: true,
		},
		{
			name:   "overwriting valid UUID with uuid.Nil returns false",
			ctx:    tenantctx.WithTenantID(tenantctx.WithTenantID(context.Background(), validID), uuid.Nil),
			wantID: uuid.Nil,
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotID, gotOK := tenantctx.TenantID(tc.ctx)
			if gotOK != tc.wantOK {
				t.Fatalf("TenantID() ok = %v, want %v", gotOK, tc.wantOK)
			}
			if gotID != tc.wantID {
				t.Fatalf("TenantID() id = %v, want %v", gotID, tc.wantID)
			}
		})
	}
}

func TestUserID(t *testing.T) {
	validID := uuid.Must(uuid.NewV7())

	tests := []struct {
		name   string
		ctx    context.Context
		wantID uuid.UUID
		wantOK bool
	}{
		{
			name:   "nil context returns false",
			ctx:    nil,
			wantID: uuid.Nil,
			wantOK: false,
		},
		{
			name:   "empty context returns false",
			ctx:    context.Background(),
			wantID: uuid.Nil,
			wantOK: false,
		},
		{
			name:   "uuid.Nil returns false",
			ctx:    tenantctx.WithUserID(context.Background(), uuid.Nil),
			wantID: uuid.Nil,
			wantOK: false,
		},
		{
			name:   "valid UUID returns true",
			ctx:    tenantctx.WithUserID(context.Background(), validID),
			wantID: validID,
			wantOK: true,
		},
		{
			name:   "WithUserID on nil parent context still works",
			ctx:    tenantctx.WithUserID(nil, validID), //nolint:staticcheck // testing nil safety
			wantID: validID,
			wantOK: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotID, gotOK := tenantctx.UserID(tc.ctx)
			if gotOK != tc.wantOK {
				t.Fatalf("UserID() ok = %v, want %v", gotOK, tc.wantOK)
			}
			if gotID != tc.wantID {
				t.Fatalf("UserID() id = %v, want %v", gotID, tc.wantID)
			}
		})
	}
}

func TestRole(t *testing.T) {
	tests := []struct {
		name     string
		ctx      context.Context
		wantRole string
		wantOK   bool
	}{
		{
			name:     "nil context returns false",
			ctx:      nil,
			wantRole: "",
			wantOK:   false,
		},
		{
			name:     "empty context returns false",
			ctx:      context.Background(),
			wantRole: "",
			wantOK:   false,
		},
		{
			name:     "empty role string returns false",
			ctx:      tenantctx.WithRole(context.Background(), ""),
			wantRole: "",
			wantOK:   false,
		},
		{
			name:     "PENGURUS_MASJID role returns true",
			ctx:      tenantctx.WithRole(context.Background(), tenantctx.RolePengurusMasjid),
			wantRole: tenantctx.RolePengurusMasjid,
			wantOK:   true,
		},
		{
			name:     "ADMIN_LTMNU role returns true",
			ctx:      tenantctx.WithRole(context.Background(), tenantctx.RoleAdminLTMNU),
			wantRole: tenantctx.RoleAdminLTMNU,
			wantOK:   true,
		},
		{
			name:     "SUPER_ADMIN role returns true",
			ctx:      tenantctx.WithRole(context.Background(), tenantctx.RoleSuperAdmin),
			wantRole: tenantctx.RoleSuperAdmin,
			wantOK:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotRole, gotOK := tenantctx.Role(tc.ctx)
			if gotOK != tc.wantOK {
				t.Fatalf("Role() ok = %v, want %v", gotOK, tc.wantOK)
			}
			if gotRole != tc.wantRole {
				t.Fatalf("Role() = %q, want %q", gotRole, tc.wantRole)
			}
		})
	}
}

func TestRequestID(t *testing.T) {
	tests := []struct {
		name   string
		ctx    context.Context
		wantID string
		wantOK bool
	}{
		{
			name:   "nil context returns false",
			ctx:    nil,
			wantID: "",
			wantOK: false,
		},
		{
			name:   "empty context returns false",
			ctx:    context.Background(),
			wantID: "",
			wantOK: false,
		},
		{
			name:   "empty string returns false",
			ctx:    tenantctx.WithRequestID(context.Background(), ""),
			wantID: "",
			wantOK: false,
		},
		{
			name:   "valid request ID returns true",
			ctx:    tenantctx.WithRequestID(context.Background(), "req-abc-123"),
			wantID: "req-abc-123",
			wantOK: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotID, gotOK := tenantctx.RequestID(tc.ctx)
			if gotOK != tc.wantOK {
				t.Fatalf("RequestID() ok = %v, want %v", gotOK, tc.wantOK)
			}
			if gotID != tc.wantID {
				t.Fatalf("RequestID() = %q, want %q", gotID, tc.wantID)
			}
		})
	}
}

func TestContextKeyIsolationAndConcurrency(t *testing.T) {
	tenantID := uuid.Must(uuid.NewV7())
	userID := uuid.Must(uuid.NewV7())

	ctx := context.Background()
	ctx = tenantctx.WithTenantID(ctx, tenantID)
	ctx = tenantctx.WithUserID(ctx, userID)
	ctx = tenantctx.WithRole(ctx, tenantctx.RolePengurusMasjid)
	ctx = tenantctx.WithRequestID(ctx, "req-001")

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got, ok := tenantctx.TenantID(ctx); !ok || got != tenantID {
				t.Errorf("TenantID mismatch: got (%v, %v), want (%v, true)", got, ok, tenantID)
			}
			if got, ok := tenantctx.UserID(ctx); !ok || got != userID {
				t.Errorf("UserID mismatch: got (%v, %v), want (%v, true)", got, ok, userID)
			}
			if got, ok := tenantctx.Role(ctx); !ok || got != tenantctx.RolePengurusMasjid {
				t.Errorf("Role mismatch: got (%q, %v), want (%q, true)", got, ok, tenantctx.RolePengurusMasjid)
			}
			if got, ok := tenantctx.RequestID(ctx); !ok || got != "req-001" {
				t.Errorf("RequestID mismatch: got (%q, %v), want (%q, true)", got, ok, "req-001")
			}
		}()
	}
	wg.Wait()
}
