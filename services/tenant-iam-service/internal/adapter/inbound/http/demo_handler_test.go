package http_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/middleware"
	httpadapter "github.com/masjidfin/backend/services/tenant-iam-service/internal/adapter/inbound/http"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

const testDemoSecret = "0123456789abcdef0123456789abcdef-demo-secret"

func TestDemoEndpointsDisabledReturns404(t *testing.T) {
	repo := &httpStubRepo{configs: make(map[uuid.UUID]entity.TenantConfig)}
	uc := usecase.NewTenantUseCase(repo).WithDemoConfig(usecase.DemoConfig{Enabled: false})
	router := httpadapter.NewHandler(uc, nil).Router(nil)

	recPersonas := httptest.NewRecorder()
	router.ServeHTTP(recPersonas, httptest.NewRequest(http.MethodGet, "/api/v1/auth/demo-personas", nil))
	if recPersonas.Code != http.StatusNotFound {
		t.Fatalf("GET /api/v1/auth/demo-personas when disabled = %d, want 404", recPersonas.Code)
	}

	recLogin := httptest.NewRecorder()
	router.ServeHTTP(recLogin, httptest.NewRequest(http.MethodPost, "/api/v1/auth/demo-login", bytes.NewBufferString(`{"persona":"OWNER"}`)))
	if recLogin.Code != http.StatusNotFound {
		t.Fatalf("POST /api/v1/auth/demo-login when disabled = %d, want 404", recLogin.Code)
	}
}

func TestDemoEndpointsAll6PersonasAndIdempotency(t *testing.T) {
	repo := &httpStubRepo{configs: make(map[uuid.UUID]entity.TenantConfig)}
	uc := usecase.NewTenantUseCase(repo).WithDemoConfig(usecase.DemoConfig{
		Enabled:    true,
		Secret:     testDemoSecret,
		TTL:        2 * time.Hour,
		CookieName: middleware.DefaultSessionCookieName,
	})
	router := httpadapter.NewHandler(uc, nil).Router(nil)

	// 1. GET /api/v1/auth/demo-personas returns all 6 personas
	recPersonas := httptest.NewRecorder()
	router.ServeHTTP(recPersonas, httptest.NewRequest(http.MethodGet, "/api/v1/auth/demo-personas", nil))
	if recPersonas.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/auth/demo-personas = %d, body = %s", recPersonas.Code, recPersonas.Body.String())
	}
	var personasResp struct {
		Success bool `json:"success"`
		Data    struct {
			DemoModeEnabled bool                 `json:"demo_mode_enabled"`
			Personas        []entity.DemoPersona `json:"personas"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recPersonas.Body.Bytes(), &personasResp); err != nil {
		t.Fatalf("decode personas response: %v", err)
	}
	if !personasResp.Success || !personasResp.Data.DemoModeEnabled || len(personasResp.Data.Personas) != 6 {
		t.Fatalf("expected 6 demo personas, got %+v", personasResp)
	}

	// 2. Invalid persona returns 400
	recBad := httptest.NewRecorder()
	router.ServeHTTP(recBad, httptest.NewRequest(http.MethodPost, "/api/v1/auth/demo-login", bytes.NewBufferString(`{"persona":"UNKNOWN"}`)))
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("invalid persona status = %d, want 400", recBad.Code)
	}

	// 3. All 6 personas login cleanly, set verifiable demo_v1 HttpOnly cookie, and return proper SessionContext
	cases := []struct {
		persona        string
		wantPlatform   bool
		wantEffective  string
		wantTenantNil  bool
	}{
		{"SUPER_ADMIN", true, "SUPER_ADMIN", true},
		{"ADMIN_LTMNU", true, "ADMIN_LTMNU", true},
		{"OWNER", false, "OWNER", false},
		{"TREASURER", false, "TREASURER", false},
		{"AUDITOR", false, "AUDITOR", false},
		{"STAFF", false, "STAFF", false},
	}

	for _, tc := range cases {
		t.Run(tc.persona, func(t *testing.T) {
			body, _ := json.Marshal(map[string]string{"persona": tc.persona})
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/demo-login", bytes.NewReader(body)))
			if rec.Code != http.StatusOK {
				t.Fatalf("demo-login %s status = %d, body = %s", tc.persona, rec.Code, rec.Body.String())
			}

			// Verify HttpOnly cookie is set and verifiable via VerifyDemoToken
			cookies := rec.Result().Cookies()
			var sessionCookie *http.Cookie
			for _, c := range cookies {
				if c.Name == middleware.DefaultSessionCookieName {
					sessionCookie = c
					break
				}
			}
			if sessionCookie == nil || !sessionCookie.HttpOnly || !strings.HasPrefix(sessionCookie.Value, middleware.DemoTokenPrefix) {
				t.Fatalf("expected HttpOnly demo_v1 cookie for %s, got %+v", tc.persona, sessionCookie)
			}
			if _, _, err := middleware.VerifyDemoToken(testDemoSecret, sessionCookie.Value); err != nil {
				t.Fatalf("VerifyDemoToken failed for %s: %v", tc.persona, err)
			}

			var resp struct {
				Success bool                  `json:"success"`
				Data    entity.SessionContext `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode demo-login response: %v", err)
			}
			if !resp.Success || !resp.Data.IsDemo || resp.Data.OnboardingRequired {
				t.Fatalf("unexpected demo flags for %s: %+v", tc.persona, resp.Data)
			}
			if resp.Data.IsPlatformRole != tc.wantPlatform || resp.Data.EffectiveRole != tc.wantEffective {
				t.Fatalf("role mismatch for %s: got platform=%v role=%q", tc.persona, resp.Data.IsPlatformRole, resp.Data.EffectiveRole)
			}
			if (resp.Data.Tenant == nil) != tc.wantTenantNil {
				t.Fatalf("tenant nil mismatch for %s: got %+v", tc.persona, resp.Data.Tenant)
			}
			if !tc.wantTenantNil && resp.Data.Tenant.Slug != usecase.DemoActiveTenantSlug {
				t.Fatalf("expected slug %q, got %q", usecase.DemoActiveTenantSlug, resp.Data.Tenant.Slug)
			}
		})
	}
}
