package gateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/middleware"
	"github.com/masjidfin/backend/pkg/telemetry"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/api-gateway/internal/gateway"
)

type stubSlugResolver struct {
	slugs map[string]gateway.ResolvedTenant
}

func (s stubSlugResolver) ResolveSlug(_ context.Context, slug string) (gateway.ResolvedTenant, error) {
	t, ok := s.slugs[slug]
	if !ok {
		return gateway.ResolvedTenant{}, gateway.ErrTenantNotFound
	}
	return t, nil
}

func TestAPIGatewayRoutingSubdomainCORSRateLimitAndTracing(t *testing.T) {
	shutdown, err := telemetry.InitTracer(context.Background(), "api-gateway-test", "1.0.0")
	if err != nil {
		t.Fatalf("InitTracer: %v", err)
	}
	defer func() { _ = shutdown(context.Background()) }()

	tenantID := uuid.Must(uuid.NewV7())

	makeBackend := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Backend", name)
			w.Header().Set("X-Received-Tenant-ID", r.Header.Get("X-Tenant-ID"))
			w.Header().Set("X-Received-Traceparent", r.Header.Get("traceparent"))
			if name == "takmir-auth" {
				http.SetCookie(w, &http.Cookie{Name: "takmir_session", Value: "jwt-cookie", HttpOnly: true})
			}
			w.WriteHeader(http.StatusOK)
		}))
	}

	takmirSrv := makeBackend("takmir-auth")
	tenantSrv := makeBackend("tenant-iam")
	ledgerSrv := makeBackend("ledger")
	donationSrv := makeBackend("donation")
	reportingSrv := makeBackend("reporting")
	auditSrv := makeBackend("audit")
	defer takmirSrv.Close()
	defer tenantSrv.Close()
	defer ledgerSrv.Close()
	defer donationSrv.Close()
	defer reportingSrv.Close()
	defer auditSrv.Close()

	router, err := gateway.NewRouter(gateway.Options{
		BaseDomain:         "masjidfin.id",
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		Upstreams: gateway.Upstreams{
			TakmirAuthAPI: takmirSrv.URL,
			TenantIAM:     tenantSrv.URL,
			Ledger:        ledgerSrv.URL,
			Donation:      donationSrv.URL,
			Reporting:     reportingSrv.URL,
			AuditNotif:    auditSrv.URL,
		},
		RateLimiter: gateway.NewRateLimiter("", ""),
		SlugResolver: stubSlugResolver{slugs: map[string]gateway.ResolvedTenant{
			"al-ikhlas": {TenantID: tenantID, Status: "ACTIVE"},
			"suspended": {TenantID: uuid.Must(uuid.NewV7()), Status: "SUSPENDED"},
		}},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	t.Run("TakmirDigital Auth proxy preserves Set-Cookie and propagates traceparent", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
		req.RemoteAddr = "10.0.0.1:1234"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || rec.Header().Get("X-Backend") != "takmir-auth" {
			t.Fatalf("code=%d backend=%q", rec.Code, rec.Header().Get("X-Backend"))
		}
		if rec.Header().Get("X-Trace-ID") == "" || rec.Header().Get("X-Received-Traceparent") == "" {
			t.Fatalf("expected OpenTelemetry trace headers, got trace_id=%q traceparent=%q",
				rec.Header().Get("X-Trace-ID"), rec.Header().Get("X-Received-Traceparent"))
		}
		if len(rec.Result().Cookies()) == 0 || rec.Result().Cookies()[0].Name != "takmir_session" {
			t.Fatalf("expected takmir_session cookie to be forwarded")
		}
	})

	t.Run("Subdomain resolves X-Tenant-ID on ledger route", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/ledger/funds", nil)
		req.Host = "al-ikhlas.masjidfin.id"
		req.RemoteAddr = "10.0.0.2:1234"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || rec.Header().Get("X-Backend") != "ledger" {
			t.Fatalf("code=%d backend=%q", rec.Code, rec.Header().Get("X-Backend"))
		}
		if got := rec.Header().Get("X-Received-Tenant-ID"); got != tenantID.String() {
			t.Fatalf("X-Tenant-ID = %q, want %q", got, tenantID.String())
		}
		if rec.Header().Get("X-Request-ID") == "" {
			t.Fatalf("expected X-Request-ID header to be generated")
		}
	})

	t.Run("Unknown subdomain returns 404 and SUSPENDED tenant returns 403", func(t *testing.T) {
		req404 := httptest.NewRequest(http.MethodGet, "/api/v1/ledger/funds", nil)
		req404.Host = "tidak-ada.masjidfin.id"
		rec404 := httptest.NewRecorder()
		router.ServeHTTP(rec404, req404)
		if rec404.Code != http.StatusNotFound {
			t.Fatalf("unknown subdomain status = %d, want 404", rec404.Code)
		}

		req403 := httptest.NewRequest(http.MethodGet, "/api/v1/ledger/funds", nil)
		req403.Host = "suspended.masjidfin.id"
		rec403 := httptest.NewRecorder()
		router.ServeHTTP(rec403, req403)
		if rec403.Code != http.StatusForbidden {
			t.Fatalf("suspended tenant status = %d, want 403", rec403.Code)
		}
	})

	t.Run("CORS wildcard subdomain *.masjidfin.id allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodOptions, "/api/v1/ledger/funds", nil)
		req.Header.Set("Origin", "https://al-ikhlas.masjidfin.id")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "https://al-ikhlas.masjidfin.id" {
			t.Fatalf("wildcard CORS failed: status=%d origin=%q", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
	})

	t.Run("CORS preflight returns 204 with credentials allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodOptions, "/api/v1/ledger/funds", nil)
		req.Header.Set("Origin", "http://localhost:3000")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("CORS preflight status = %d, want 204", rec.Code)
		}
		if rec.Header().Get("Access-Control-Allow-Credentials") != "true" {
			t.Fatalf("expected Access-Control-Allow-Credentials: true")
		}
	})

	t.Run("Auth rate limit enforces 10 req/min per IP", func(t *testing.T) {
		for i := 1; i <= 11; i++ {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
			req.RemoteAddr = "10.0.0.99:5555"
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if i <= 10 && rec.Code != http.StatusOK {
				t.Fatalf("req %d status = %d, want 200", i, rec.Code)
			}
			if i == 11 && rec.Code != http.StatusTooManyRequests {
				t.Fatalf("req 11 status = %d, want 429", rec.Code)
			}
		}
	})

	t.Run("Concurrent burst load on public TV summary", func(t *testing.T) {
		var wg sync.WaitGroup
		errCh := make(chan int, 40)
		for i := 0; i < 40; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				req := httptest.NewRequest(http.MethodGet, "/api/v1/public/al-ikhlas/tv-summary", nil)
				req.RemoteAddr = "10.0.0.50:9999"
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK || rec.Header().Get("X-Backend") != "reporting" {
					errCh <- rec.Code
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for code := range errCh {
			t.Fatalf("concurrent TV summary request failed with status %d", code)
		}
	})
}

func TestAPIGatewayLapis1CrossTenantGuardAndWebhookPassthrough(t *testing.T) {
	mosqueA := uuid.Must(uuid.NewV7())
	mosqueB := uuid.Must(uuid.NewV7())
	userA := uuid.Must(uuid.NewV7())

	// Mock TakmirDigital /api/auth/me
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(middleware.DefaultSessionCookieName)
		if err != nil || c.Value != "session-mosque-a" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"data": map[string]any{
				"id":       userA.String(),
				"name":     "Bendahara A",
				"role":     tenantctx.RolePengurusMasjid,
				"mosqueId": mosqueA.String(),
			},
		})
	}))
	defer authSrv.Close()

	var downstreamCalled bool
	var gotWebhookSig, gotWebhookBody string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downstreamCalled = true
		gotWebhookSig = r.Header.Get("x-callback-token")
		b, _ := io.ReadAll(r.Body)
		gotWebhookBody = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	authMW, err := middleware.NewTakmirAuth(middleware.TakmirAuthConfig{BaseURL: authSrv.URL})
	if err != nil {
		t.Fatalf("NewTakmirAuth: %v", err)
	}

	router, err := gateway.NewRouter(gateway.Options{
		BaseDomain: "masjidfin.id",
		Upstreams: gateway.Upstreams{
			TakmirAuthAPI: authSrv.URL,
			TenantIAM:     backend.URL,
			Ledger:        backend.URL,
			Donation:      backend.URL,
			Reporting:     backend.URL,
			AuditNotif:    backend.URL,
		},
		RateLimiter: gateway.NewRateLimiter("", ""),
		SlugResolver: stubSlugResolver{slugs: map[string]gateway.ResolvedTenant{
			"masjid-a": {TenantID: mosqueA, Status: "ACTIVE"},
			"masjid-b": {TenantID: mosqueB, Status: "ACTIVE"},
		}},
		AuthMiddleware: authMW.Middleware,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// 1. Expired/missing session -> 401
	req401 := httptest.NewRequest(http.MethodGet, "/api/v1/ledger/funds", nil)
	req401.Host = "masjid-a.masjidfin.id"
	rec401 := httptest.NewRecorder()
	router.ServeHTTP(rec401, req401)
	if rec401.Code != http.StatusUnauthorized || downstreamCalled {
		t.Fatalf("missing session: code=%d downstreamCalled=%v, want 401 & false", rec401.Code, downstreamCalled)
	}

	// 2. Cross-tenant mismatch (session mosqueA accessing masjid-b.masjidfin.id) -> 403 Forbidden at Gateway!
	req403 := httptest.NewRequest(http.MethodGet, "/api/v1/ledger/funds", nil)
	req403.Host = "masjid-b.masjidfin.id"
	req403.AddCookie(&http.Cookie{Name: middleware.DefaultSessionCookieName, Value: "session-mosque-a"})
	rec403 := httptest.NewRecorder()
	router.ServeHTTP(rec403, req403)
	if rec403.Code != http.StatusForbidden || downstreamCalled {
		t.Fatalf("cross-tenant spoof: code=%d downstreamCalled=%v, want 403 & false", rec403.Code, downstreamCalled)
	}

	// 3. Matching session & subdomain -> 200 OK
	req200 := httptest.NewRequest(http.MethodGet, "/api/v1/ledger/funds", nil)
	req200.Host = "masjid-a.masjidfin.id"
	req200.AddCookie(&http.Cookie{Name: middleware.DefaultSessionCookieName, Value: "session-mosque-a"})
	rec200 := httptest.NewRecorder()
	router.ServeHTTP(rec200, req200)
	if rec200.Code != http.StatusOK || !downstreamCalled {
		t.Fatalf("valid tenant access: code=%d downstreamCalled=%v, want 200 & true", rec200.Code, downstreamCalled)
	}

	// 4. Webhook bypasses session auth and preserves raw body + x-callback-token header
	rawWebhook := `{"id":"evt-1","status":"PAID"}`
	reqWH := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/payments/xendit", bytes.NewBufferString(rawWebhook))
	reqWH.Header.Set("x-callback-token", "xnd_secret_token")
	recWH := httptest.NewRecorder()
	router.ServeHTTP(recWH, reqWH)
	if recWH.Code != http.StatusOK || gotWebhookSig != "xnd_secret_token" || gotWebhookBody != rawWebhook {
		t.Fatalf("webhook passthrough failed: code=%d sig=%q body=%q", recWH.Code, gotWebhookSig, gotWebhookBody)
	}
}

func TestPublicIdentityRouteAndAuthProxyHeaders(t *testing.T) {
	var gotIdentityPath string
	tenantSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotIdentityPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"success":true,"data":{"slug":"masjid-a","mosque_name":"Masjid A"}}`))
	}))
	defer tenantSrv.Close()

	var gotForwardedFor string
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotForwardedFor = r.Header.Get("X-Forwarded-For")
		http.SetCookie(w, &http.Cookie{
			Name:     "takmir_session",
			Value:    "jwt-sample",
			Path:     "/",
			HttpOnly: true,
		})
		w.Header().Set("Retry-After", "45")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer authSrv.Close()

	router, err := gateway.NewRouter(gateway.Options{
		BaseDomain: "ltmnukotatangerang.com",
		Upstreams: gateway.Upstreams{
			TakmirAuthAPI: authSrv.URL,
			TenantIAM:     tenantSrv.URL,
			Ledger:        tenantSrv.URL,
			Donation:      tenantSrv.URL,
			Reporting:     tenantSrv.URL,
			AuditNotif:    tenantSrv.URL,
		},
		RateLimiter: gateway.NewRateLimiter("", ""),
		AuthMiddleware: func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
			})
		},
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// 1. Public identity route forwards to tenant-iam-service without requiring auth
	recIdent := httptest.NewRecorder()
	router.ServeHTTP(recIdent, httptest.NewRequest(http.MethodGet, "/api/v1/public/masjid-a/identity", nil))
	if recIdent.Code != http.StatusOK || gotIdentityPath != "/api/v1/public/masjid-a/identity" {
		t.Fatalf("public identity proxy failed: code=%d path=%q", recIdent.Code, gotIdentityPath)
	}

	// 1b. Public prayer-times route forwards to reporting-service without requiring auth
	recPrayer := httptest.NewRecorder()
	router.ServeHTTP(recPrayer, httptest.NewRequest(http.MethodGet, "/api/v1/public/prayer-times?date=2026-12-19", nil))
	if recPrayer.Code != http.StatusOK || gotIdentityPath != "/api/v1/public/prayer-times" {
		t.Fatalf("public prayer-times proxy failed: code=%d path=%q", recPrayer.Code, gotIdentityPath)
	}

	// 1c. Public directory route forwards to tenant-iam-service without requiring auth
	recDir := httptest.NewRecorder()
	router.ServeHTTP(recDir, httptest.NewRequest(http.MethodGet, "/api/v1/public/directory?type=MASJID", nil))
	if recDir.Code != http.StatusOK || gotIdentityPath != "/api/v1/public/directory" {
		t.Fatalf("public directory proxy failed: code=%d path=%q", recDir.Code, gotIdentityPath)
	}

	// 2. /api/auth/login preserves Set-Cookie, Retry-After, and X-Forwarded-For (CF-Connecting-IP fallback)
	reqLogin := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"identifier":"u","password":"p"}`))
	reqLogin.Header.Set("CF-Connecting-IP", "203.0.113.42")
	recLogin := httptest.NewRecorder()
	router.ServeHTTP(recLogin, reqLogin)
	if recLogin.Code != http.StatusOK {
		t.Fatalf("auth login proxy status = %d, want 200", recLogin.Code)
	}
	if recLogin.Header().Get("Set-Cookie") == "" || recLogin.Header().Get("Retry-After") != "45" {
		t.Fatalf("expected Set-Cookie and Retry-After preserved, got Set-Cookie=%q Retry-After=%q",
			recLogin.Header().Get("Set-Cookie"), recLogin.Header().Get("Retry-After"))
	}
	if gotForwardedFor == "" || gotForwardedFor[:12] != "203.0.113.42" {
		t.Fatalf("expected X-Forwarded-For starting with 203.0.113.42, got %q", gotForwardedFor)
	}

	// 3. /api/v1/auth/demo-personas and /api/v1/auth/demo-login route to tenant-iam-service (NOT takmirProxy)
	recDemoPersonas := httptest.NewRecorder()
	router.ServeHTTP(recDemoPersonas, httptest.NewRequest(http.MethodGet, "/api/v1/auth/demo-personas", nil))
	if recDemoPersonas.Code != http.StatusOK || gotIdentityPath != "/api/v1/auth/demo-personas" {
		t.Fatalf("demo-personas route failed: code=%d tenantPath=%q", recDemoPersonas.Code, gotIdentityPath)
	}

	recDemoLogin := httptest.NewRecorder()
	router.ServeHTTP(recDemoLogin, httptest.NewRequest(http.MethodPost, "/api/v1/auth/demo-login", bytes.NewBufferString(`{"persona":"OWNER"}`)))
	if recDemoLogin.Code != http.StatusOK || gotIdentityPath != "/api/v1/auth/demo-login" {
		t.Fatalf("demo-login route failed: code=%d tenantPath=%q", recDemoLogin.Code, gotIdentityPath)
	}
}

func TestSystemHealthEndpoint(t *testing.T) {
	makeReadyz := func(code int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/readyz" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}))
	}

	tenantSrv := makeReadyz(http.StatusOK)
	ledgerSrv := makeReadyz(http.StatusOK)
	donationSrv := makeReadyz(http.StatusOK)
	reportingSrv := makeReadyz(http.StatusOK)
	auditDownSrv := makeReadyz(http.StatusServiceUnavailable)
	defer tenantSrv.Close()
	defer ledgerSrv.Close()
	defer donationSrv.Close()
	defer reportingSrv.Close()
	defer auditDownSrv.Close()

	var currentRole string
	authMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := tenantctx.WithRole(r.Context(), currentRole)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}

	router, err := gateway.NewRouter(gateway.Options{
		BaseDomain: "ltmnukotatangerang.com",
		Upstreams: gateway.Upstreams{
			TakmirAuthAPI: tenantSrv.URL,
			TenantIAM:     tenantSrv.URL,
			Ledger:        ledgerSrv.URL,
			Donation:      donationSrv.URL,
			Reporting:     reportingSrv.URL,
			AuditNotif:    auditDownSrv.URL,
		},
		RateLimiter:    gateway.NewRateLimiter("", ""),
		AuthMiddleware: authMW,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// 1. Non-SUPER_ADMIN is forbidden (403)
	currentRole = tenantctx.RoleAdminLTMNU
	rec403 := httptest.NewRecorder()
	router.ServeHTTP(rec403, httptest.NewRequest(http.MethodGet, "/api/v1/system/health", nil))
	if rec403.Code != http.StatusForbidden {
		t.Fatalf("ADMIN_LTMNU /api/v1/system/health status = %d, want 403", rec403.Code)
	}

	// 2. SUPER_ADMIN receives live status + latency_ms for all 5 services (DEGRADED since audit-notif returns 503)
	currentRole = tenantctx.RoleSuperAdmin
	rec200 := httptest.NewRecorder()
	router.ServeHTTP(rec200, httptest.NewRequest(http.MethodGet, "/api/v1/system/health", nil))
	if rec200.Code != http.StatusOK {
		t.Fatalf("SUPER_ADMIN /api/v1/system/health status = %d, body = %s", rec200.Code, rec200.Body.String())
	}

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Status           string                        `json:"status"`
			HealthyCount     int                           `json:"healthy_count"`
			TotalCount       int                           `json:"total_count"`
			AverageLatencyMS int64                         `json:"average_latency_ms"`
			RLSStatus        string                        `json:"rls_status"`
			Services         []gateway.ServiceHealthStatus `json:"services"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec200.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode system health: %v", err)
	}
	if !resp.Success || resp.Data.Status != "DEGRADED" || resp.Data.TotalCount != 6 || resp.Data.HealthyCount != 5 || resp.Data.RLSStatus != "ACTIVE" || len(resp.Data.Services) != 6 {
		t.Fatalf("unexpected system health payload: %+v", resp)
	}
	healthyCount, degradedCount := 0, 0
	for _, svc := range resp.Data.Services {
		if svc.ID == "" || svc.Name == "" || svc.Port == 0 {
			t.Fatalf("incomplete service metadata: %+v", svc)
		}
		if svc.LatencyMS < 0 {
			t.Fatalf("invalid negative latency for %s: %d", svc.ID, svc.LatencyMS)
		}
		switch svc.Status {
		case "HEALTHY":
			healthyCount++
		case "DEGRADED":
			degradedCount++
		}
	}
	if healthyCount != 5 || degradedCount != 1 {
		t.Fatalf("expected 5 HEALTHY and 1 DEGRADED, got healthy=%d degraded=%d (%+v)", healthyCount, degradedCount, resp.Data.Services)
	}
}

type stubHostResolver struct {
	slugs   map[string]gateway.ResolvedTenant
	domains map[string]gateway.ResolvedTenant
}

func (s stubHostResolver) ResolveSlug(_ context.Context, slug string) (gateway.ResolvedTenant, error) {
	t, ok := s.slugs[slug]
	if !ok {
		return gateway.ResolvedTenant{}, gateway.ErrTenantNotFound
	}
	return t, nil
}

func (s stubHostResolver) ResolveDomain(_ context.Context, domain string) (gateway.ResolvedTenant, error) {
	t, ok := s.domains[domain]
	if !ok {
		return gateway.ResolvedTenant{}, gateway.ErrTenantNotFound
	}
	return t, nil
}

func TestCustomDomainMiddlewareResolution(t *testing.T) {
	activeID := uuid.Must(uuid.NewV7())
	suspendedID := uuid.Must(uuid.NewV7())

	var gotTenantID, gotTenantSlug string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTenantID = r.Header.Get("X-Tenant-ID")
		gotTenantSlug = r.Header.Get("X-Tenant-Slug")
		w.WriteHeader(http.StatusOK)
	})

	resolver := stubHostResolver{
		domains: map[string]gateway.ResolvedTenant{
			"keuangan.masjidalikhlas.or.id": {TenantID: activeID, Slug: "masjid-al-ikhlas", Status: "ACTIVE"},
			"kas.masjidsuspended.or.id":     {TenantID: suspendedID, Slug: "masjid-suspended", Status: "SUSPENDED"},
		},
	}

	mw := gateway.SubdomainTenantMiddleware("ltmnukotatangerang.com", resolver)(next)

	// 1. X-Tenant-Domain header injects X-Tenant-ID & X-Tenant-Slug
	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/public/masjid-al-ikhlas/tv-summary", nil)
	req1.Header.Set("X-Tenant-Domain", "keuangan.masjidalikhlas.or.id")
	rec1 := httptest.NewRecorder()
	mw.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK || gotTenantID != activeID.String() || gotTenantSlug != "masjid-al-ikhlas" {
		t.Fatalf("X-Tenant-Domain active: code=%d tenant_id=%q slug=%q", rec1.Code, gotTenantID, gotTenantSlug)
	}

	// 2. External Host header resolves custom domain too
	gotTenantID, gotTenantSlug = "", ""
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/public/masjid-al-ikhlas/tv-summary", nil)
	req2.Host = "keuangan.masjidalikhlas.or.id:443"
	rec2 := httptest.NewRecorder()
	mw.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || gotTenantID != activeID.String() || gotTenantSlug != "masjid-al-ikhlas" {
		t.Fatalf("External Host active: code=%d tenant_id=%q slug=%q", rec2.Code, gotTenantID, gotTenantSlug)
	}

	// 3. Suspended custom domain returns 403
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/ledger/funds", nil)
	req3.Header.Set("X-Tenant-Domain", "kas.masjidsuspended.or.id")
	rec3 := httptest.NewRecorder()
	mw.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusForbidden {
		t.Fatalf("Suspended custom domain code = %d, want 403", rec3.Code)
	}

	// 4. Unknown / unverified custom domain returns 404
	req4 := httptest.NewRequest(http.MethodGet, "/api/v1/ledger/funds", nil)
	req4.Header.Set("X-Tenant-Domain", "belum-verif.masjid.or.id")
	rec4 := httptest.NewRecorder()
	mw.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusNotFound {
		t.Fatalf("Unknown custom domain code = %d, want 404", rec4.Code)
	}
}
