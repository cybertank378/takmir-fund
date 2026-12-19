package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/middleware"
	"github.com/masjidfin/backend/pkg/tenantctx"
)

const testDemoSecret = "0123456789abcdef0123456789abcdef-demo-secret"

func TestSignAndVerifyDemoToken(t *testing.T) {
	userID := uuid.Must(uuid.NewV7())
	mosqueID := uuid.Must(uuid.NewV7())
	actor := middleware.Actor{
		ID:       userID,
		Name:     "H. Abdul Karim (Demo)",
		Email:    "demo.owner@al-ikhlas.demo.id",
		Username: "demo_owner",
		Phone:    "081200000003",
		Role:     tenantctx.RolePengurusMasjid,
		MosqueID: &mosqueID,
	}

	// Short secret rejected
	if _, _, err := middleware.SignDemoToken("too-short", actor, "OWNER", time.Hour); !errors.Is(err, middleware.ErrInvalidDemoSecret) {
		t.Fatalf("expected ErrInvalidDemoSecret, got %v", err)
	}

	// Valid round-trip
	token, exp, err := middleware.SignDemoToken(testDemoSecret, actor, "OWNER", 2*time.Hour)
	if err != nil {
		t.Fatalf("SignDemoToken: %v", err)
	}
	if !strings.HasPrefix(token, middleware.DemoTokenPrefix) {
		t.Fatalf("token %q missing prefix %q", token, middleware.DemoTokenPrefix)
	}
	if exp <= time.Now().UTC().Unix() {
		t.Fatalf("expected future exp, got %d", exp)
	}

	gotActor, gotRole, err := middleware.VerifyDemoToken(testDemoSecret, token)
	if err != nil {
		t.Fatalf("VerifyDemoToken valid: %v", err)
	}
	if gotActor.ID != userID || gotActor.MosqueID == nil || *gotActor.MosqueID != mosqueID || gotRole != "OWNER" {
		t.Fatalf("decoded mismatch: actor=%+v role=%q", gotActor, gotRole)
	}

	// Forged signature rejected
	parts := strings.Split(token, ".")
	forged := parts[0] + "." + parts[1] + ".Zm9yZ2VkX3NpZ25hdHVyZQ"
	if _, _, err := middleware.VerifyDemoToken(testDemoSecret, forged); !errors.Is(err, middleware.ErrUnauthenticated) {
		t.Fatalf("forged signature: expected ErrUnauthenticated, got %v", err)
	}

	// Wrong secret rejected
	if _, _, err := middleware.VerifyDemoToken("ffffffffffffffffffffffffffffffff-wrong", token); !errors.Is(err, middleware.ErrUnauthenticated) {
		t.Fatalf("wrong secret: expected ErrUnauthenticated, got %v", err)
	}

	// Expired token rejected (1 second TTL, wait or craft expired via negative? SignDemoToken defaults <=0 to 2h,
	// so test with 1 nanosecond? Unix seconds! Let's check 1s wait or direct expired check)
	// Verify with 1s TTL is fast enough (1.1s), or let's test 1*time.Millisecond -> exp == now.Unix() -> rejected immediately!
	expiredTok, _, err := middleware.SignDemoToken(testDemoSecret, actor, "OWNER", 1*time.Millisecond)
	if err != nil {
		t.Fatalf("SignDemoToken short ttl: %v", err)
	}
	if _, _, err := middleware.VerifyDemoToken(testDemoSecret, expiredTok); !errors.Is(err, middleware.ErrUnauthenticated) {
		t.Fatalf("expired token: expected ErrUnauthenticated, got %v", err)
	}
}

func TestTakmirAuthDemoModeEnforcement(t *testing.T) {
	userID := uuid.Must(uuid.NewV7())
	mosqueID := uuid.Must(uuid.NewV7())
	token, _, err := middleware.SignDemoToken(testDemoSecret, middleware.Actor{
		ID:       userID,
		Name:     "Budi Bendahara (Demo)",
		Email:    "demo.treasurer@al-ikhlas.demo.id",
		Username: "demo_treasurer",
		Role:     tenantctx.RolePengurusMasjid,
		MosqueID: &mosqueID,
	}, "TREASURER", 2*time.Hour)
	if err != nil {
		t.Fatalf("SignDemoToken: %v", err)
	}

	upstreamHit := false
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer authSrv.Close()

	// 1. DEMO_MODE_ENABLED=true with short secret fails fast on construction
	if _, err := middleware.NewTakmirAuth(middleware.TakmirAuthConfig{
		BaseURL:           authSrv.URL,
		DemoModeEnabled:   true,
		DemoSessionSecret: "short",
	}); !errors.Is(err, middleware.ErrInvalidDemoSecret) {
		t.Fatalf("expected ErrInvalidDemoSecret on startup, got %v", err)
	}

	// 2. DEMO_MODE_ENABLED=false MUST reject demo_v1 token with 401 without calling TakmirDigital
	disabledMW, err := middleware.NewTakmirAuth(middleware.TakmirAuthConfig{
		BaseURL:         authSrv.URL,
		DemoModeEnabled: false,
	})
	if err != nil {
		t.Fatalf("NewTakmirAuth disabled: %v", err)
	}
	if _, err := disabledMW.VerifySession(context.Background(), token); !errors.Is(err, middleware.ErrUnauthenticated) {
		t.Fatalf("disabled demo mode: expected ErrUnauthenticated, got %v", err)
	}
	if upstreamHit {
		t.Fatal("demo_v1 token should never fall through to TakmirDigital upstream when demo mode is disabled")
	}

	// 3. DEMO_MODE_ENABLED=true accepts valid demo_v1 token & populates tenantctx
	enabledMW, err := middleware.NewTakmirAuth(middleware.TakmirAuthConfig{
		BaseURL:           authSrv.URL,
		DemoModeEnabled:   true,
		DemoSessionSecret: testDemoSecret,
	})
	if err != nil {
		t.Fatalf("NewTakmirAuth enabled: %v", err)
	}

	var gotTenantID, gotUserID uuid.UUID
	var gotRole, gotUsername string
	protected := enabledMW.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTenantID, _ = tenantctx.TenantID(r.Context())
		gotUserID, _ = tenantctx.UserID(r.Context())
		gotRole, _ = tenantctx.Role(r.Context())
		if p, ok := tenantctx.ActorProfileFromContext(r.Context()); ok {
			gotUsername = p.Username
		}
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/ledger/funds", nil)
	req.AddCookie(&http.Cookie{Name: middleware.DefaultSessionCookieName, Value: token})
	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("demo token request status = %d, want 200", rec.Code)
	}
	if gotTenantID != mosqueID || gotUserID != userID || gotRole != tenantctx.RolePengurusMasjid || gotUsername != "demo_treasurer" {
		t.Fatalf("tenantctx mismatch: tenant=%s user=%s role=%q username=%q", gotTenantID, gotUserID, gotRole, gotUsername)
	}
	if upstreamHit {
		t.Fatal("valid demo_v1 token should be verified locally without calling TakmirDigital")
	}
}
