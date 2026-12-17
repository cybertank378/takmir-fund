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
