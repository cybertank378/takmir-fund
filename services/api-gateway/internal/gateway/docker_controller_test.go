package gateway_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/api-gateway/internal/gateway"
)

func TestDockerControllerAndLifecycleEndpoints(t *testing.T) {
	var mu sync.Mutex
	var actions []string
	ledgerState := "running"
	ledgerStatus := "Up 2 hours (healthy)"

	mockDocker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		if r.Method == http.MethodGet && r.URL.Path == "/containers/json" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"Id":     "cid-gw",
					"Names":  []string{"/masjid-financial-api-gateway-1"},
					"State":  "running",
					"Status": "Up 3 hours (healthy)",
					"Labels": map[string]string{"com.docker.compose.service": "api-gateway"},
				},
				{
					"Id":     "cid-tenant-api",
					"Names":  []string{"/masjid-financial-tenant-iam-api-1"},
					"State":  "running",
					"Status": "Up 3 hours (healthy)",
					"Labels": map[string]string{"com.docker.compose.service": "tenant-iam-api"},
				},
				{
					"Id":     "cid-ledger-api",
					"Names":  []string{"/masjid-financial-ledger-api-1"},
					"State":  ledgerState,
					"Status": ledgerStatus,
					"Labels": map[string]string{"com.docker.compose.service": "ledger-api"},
				},
				{
					"Id":     "cid-ledger-worker",
					"Names":  []string{"/masjid-financial-ledger-worker-1"},
					"State":  ledgerState,
					"Status": ledgerStatus,
					"Labels": map[string]string{"com.docker.compose.service": "ledger-worker"},
				},
				{
					"Id":     "cid-donation-api",
					"Names":  []string{"/masjid-financial-donation-api-1"},
					"State":  "exited",
					"Status": "Exited (0) 5 minutes ago",
					"Labels": map[string]string{"com.docker.compose.service": "donation-api"},
				},
				{
					"Id":     "cid-reporting-api",
					"Names":  []string{"/masjid-financial-reporting-api-1"},
					"State":  "running",
					"Status": "Up 3 hours (healthy)",
					"Labels": map[string]string{"com.docker.compose.service": "reporting-api"},
				},
				{
					"Id":     "cid-audit-api",
					"Names":  []string{"/masjid-financial-audit-notif-api-1"},
					"State":  "running",
					"Status": "Up 3 hours (healthy)",
					"Labels": map[string]string{"com.docker.compose.service": "audit-notif-api"},
				},
			})
			return
		}

		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/containers/") {
			actions = append(actions, r.URL.Path)
			switch {
			case strings.HasSuffix(r.URL.Path, "/stop"):
				if strings.Contains(r.URL.Path, "cid-ledger-api") {
					ledgerState = "exited"
					ledgerStatus = "Exited (0) 1 second ago"
				}
			case strings.HasSuffix(r.URL.Path, "/start"), strings.HasSuffix(r.URL.Path, "/restart"):
				if strings.Contains(r.URL.Path, "cid-ledger-api") {
					ledgerState = "running"
					ledgerStatus = "Up Less than a second"
				}
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockDocker.Close()

	var donationProbed bool
	readyOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer readyOK.Close()

	donationSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		donationProbed = true
		w.WriteHeader(http.StatusOK)
	}))
	defer donationSrv.Close()

	ctrl := gateway.NewDockerControllerWithClient(mockDocker.URL, mockDocker.Client(), true)

	// 1. Direct controller unit checks: InspectServices + protected service guards
	inspected, connected := ctrl.InspectServices(context.Background())
	if !connected || len(inspected) != 6 {
		t.Fatalf("InspectServices connected=%v count=%d, want true & 6", connected, len(inspected))
	}
	if _, err := ctrl.ControlService(context.Background(), "api-gateway", "stop"); err != gateway.ErrProtectedService {
		t.Fatalf("expected ErrProtectedService for api-gateway, got %v", err)
	}
	if _, err := ctrl.ControlService(context.Background(), "postgres", "restart"); err != gateway.ErrProtectedService {
		t.Fatalf("expected ErrProtectedService for postgres, got %v", err)
	}

	var currentRole string
	authMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(tenantctx.WithRole(r.Context(), currentRole)))
		})
	}

	router, err := gateway.NewRouter(gateway.Options{
		BaseDomain: "ltmnukotatangerang.com",
		Upstreams: gateway.Upstreams{
			TakmirAuthAPI: readyOK.URL,
			TenantIAM:     readyOK.URL,
			Ledger:        readyOK.URL,
			Donation:      donationSrv.URL,
			Reporting:     readyOK.URL,
			AuditNotif:    readyOK.URL,
		},
		RateLimiter:         gateway.NewRateLimiter("", ""),
		AuthMiddleware:      authMW,
		ContainerController: ctrl,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// 2. GET /api/v1/system/health: exited donation-service returns STOPPED + latency 0 without hitting /readyz
	currentRole = tenantctx.RoleSuperAdmin
	recHealth := httptest.NewRecorder()
	router.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/api/v1/system/health", nil))
	if recHealth.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/system/health = %d, body = %s", recHealth.Code, recHealth.Body.String())
	}
	var healthResp struct {
		Success bool `json:"success"`
		Data    struct {
			HealthyCount    int                           `json:"healthy_count"`
			TotalCount      int                           `json:"total_count"`
			DockerConnected bool                          `json:"docker_connected"`
			Services        []gateway.ServiceHealthStatus `json:"services"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recHealth.Body.Bytes(), &healthResp); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if !healthResp.Data.DockerConnected || healthResp.Data.HealthyCount != 5 || healthResp.Data.TotalCount != 6 {
		t.Fatalf("unexpected health summary: %+v", healthResp.Data)
	}
	if donationProbed {
		t.Fatal("expected exited donation-service NOT to be probed via /readyz")
	}
	for _, svc := range healthResp.Data.Services {
		if svc.ID == "donation-service" {
			if svc.Status != "STOPPED" || svc.LifecycleState != "STOPPED" || svc.LatencyMS != 0 || svc.ContainerState != "exited" {
				t.Fatalf("unexpected stopped donation-service status: %+v", svc)
			}
		}
		if svc.ID == "api-gateway" && svc.Controllable {
			t.Fatalf("api-gateway must have controllable=false")
		}
	}

	// 3. RBAC: ADMIN_LTMNU is rejected with 403 FORBIDDEN_ROLE
	currentRole = tenantctx.RoleAdminLTMNU
	recLTMNU := httptest.NewRecorder()
	router.ServeHTTP(recLTMNU, httptest.NewRequest(http.MethodPost, "/api/v1/system/services/ledger-service/restart", nil))
	if recLTMNU.Code != http.StatusForbidden {
		t.Fatalf("ADMIN_LTMNU lifecycle control status = %d, want 403", recLTMNU.Code)
	}

	// 4. Protected services (api-gateway, postgres) rejected with 403 PROTECTED_SERVICE even for SUPER_ADMIN
	currentRole = tenantctx.RoleSuperAdmin
	for _, protectedID := range []string{"api-gateway", "postgres"} {
		recProt := httptest.NewRecorder()
		router.ServeHTTP(recProt, httptest.NewRequest(http.MethodPost, "/api/v1/system/services/"+protectedID+"/stop", nil))
		if recProt.Code != http.StatusForbidden || !strings.Contains(recProt.Body.String(), "PROTECTED_SERVICE") {
			t.Fatalf("protected service %s: code=%d body=%s", protectedID, recProt.Code, recProt.Body.String())
		}
	}

	// 5. SUPER_ADMIN stop, start, restart on ledger-service controls both ledger-api AND ledger-worker
	for _, act := range []string{"stop", "start", "restart"} {
		recAct := httptest.NewRecorder()
		router.ServeHTTP(recAct, httptest.NewRequest(http.MethodPost, "/api/v1/system/services/ledger-service/"+act, nil))
		if recAct.Code != http.StatusOK {
			t.Fatalf("ledger-service %s status = %d, body = %s", act, recAct.Code, recAct.Body.String())
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(actions) != 6 {
		t.Fatalf("expected 6 Docker API calls (3 actions x [ledger-api + ledger-worker]), got %d: %v", len(actions), actions)
	}
}
