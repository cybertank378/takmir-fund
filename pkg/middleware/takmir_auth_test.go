package middleware_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/middleware"
	"github.com/masjidfin/backend/pkg/tenantctx"
)

func TestTakmirAuthMiddleware(t *testing.T) {
	userID := uuid.Must(uuid.NewV7())
	mosqueA := uuid.Must(uuid.NewV7())
	mosqueB := uuid.Must(uuid.NewV7())

	var authCalls atomic.Int32
	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authCalls.Add(1)
		if r.URL.Path != "/api/auth/me" {
			http.NotFound(w, r)
			return
		}
		cookie, err := r.Cookie(middleware.DefaultSessionCookieName)
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		switch cookie.Value {
		case "valid-pengurus":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"id":       userID.String(),
					"name":     "Bendahara Masjid",
					"email":    "bendahara@masjid.id",
					"role":     tenantctx.RolePengurusMasjid,
					"mosqueId": mosqueA.String(),
				},
			})
		case "valid-superadmin":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"actor": map[string]any{
						"id":       userID.String(),
						"name":     "Super Admin LTMNU",
						"email":    "admin@ltmnu.id",
						"role":     tenantctx.RoleSuperAdmin,
						"mosqueId": nil,
					},
				},
			})
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer authServer.Close()

	authMW, err := middleware.NewTakmirAuth(middleware.TakmirAuthConfig{
		BaseURL:  authServer.URL,
		Cache:    middleware.NewMemorySessionCache(),
		CacheTTL: 1 * time.Minute,
	})
	if err != nil {
		t.Fatalf("NewTakmirAuth: %v", err)
	}

	var gotTenant, gotUser uuid.UUID
	var gotRole, gotReqID string
	handler := authMW.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTenant, _ = tenantctx.TenantID(r.Context())
		gotUser, _ = tenantctx.UserID(r.Context())
		gotRole, _ = tenantctx.Role(r.Context())
		gotReqID, _ = tenantctx.RequestID(r.Context())
		w.WriteHeader(http.StatusOK)
	}))

	t.Run("missing cookie returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tenants/me", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})

	t.Run("valid pengurus injects tenantctx and caches session", func(t *testing.T) {
		before := authCalls.Load()
		for i := 0; i < 2; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/tenants/me", nil)
			req.AddCookie(&http.Cookie{Name: middleware.DefaultSessionCookieName, Value: "valid-pengurus"})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("attempt %d status = %d, want 200", i, rec.Code)
			}
			if gotTenant != mosqueA || gotUser != userID || gotRole != tenantctx.RolePengurusMasjid || gotReqID == "" {
				t.Fatalf("unexpected context: tenant=%v user=%v role=%q reqID=%q", gotTenant, gotUser, gotRole, gotReqID)
			}
		}
		if delta := authCalls.Load() - before; delta != 1 {
			t.Fatalf("expected 1 upstream /api/auth/me call due to cache, got %d", delta)
		}
	})

	t.Run("pengurus spoofing X-Tenant-ID returns 403", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tenants/me", nil)
		req.AddCookie(&http.Cookie{Name: middleware.DefaultSessionCookieName, Value: "valid-pengurus"})
		req.Header.Set(middleware.HeaderTenantID, mosqueB.String())
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
	})

	t.Run("super admin with X-Tenant-ID header resolves target tenant", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tenants/me", nil)
		req.AddCookie(&http.Cookie{Name: middleware.DefaultSessionCookieName, Value: "valid-superadmin"})
		req.Header.Set(middleware.HeaderTenantID, mosqueB.String())
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if gotTenant != mosqueB || gotRole != tenantctx.RoleSuperAdmin {
			t.Fatalf("unexpected superadmin context: tenant=%v role=%q", gotTenant, gotRole)
		}
	})
}
