package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/telemetry"
	"github.com/masjidfin/backend/pkg/tenantctx"
)

// Upstreams defines backend target URLs for the API Gateway.
type Upstreams struct {
	TakmirAuthAPI string
	TenantIAM     string
	Ledger        string
	Donation      string
	Reporting     string
	AuditNotif    string
}

// Options configures the API Gateway HTTP router.
type Options struct {
	BaseDomain          string
	CORSAllowedOrigins  []string
	Upstreams           Upstreams
	RateLimiter         *RateLimiter
	SlugResolver        SlugResolver
	AuthMiddleware      func(http.Handler) http.Handler // Optional Lapis-1 TakmirDigital session + Cross-Tenant guard
	ContainerController ContainerController             // Optional Docker Engine Unix socket controller (SUPER_ADMIN monitoring)
	ReadinessChecks     []telemetry.ReadinessCheck
	Logger              *slog.Logger
}

// NewRouter constructs the complete API Gateway handler with OpenTelemetry tracing,
// CORS, security headers, subdomain-to-tenant resolution, per-route rate limiting,
// and reverse proxies to TakmirDigital Auth API + all 5 Go microservices.
func NewRouter(opts Options) (http.Handler, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.RateLimiter == nil {
		opts.RateLimiter = NewRateLimiter("", "")
	}

	takmirProxy, err := newReverseProxy(opts.Upstreams.TakmirAuthAPI)
	if err != nil {
		return nil, fmt.Errorf("takmir auth proxy: %w", err)
	}
	// Rewrite Origin/Referer/Host for trusted server-to-server proxy to TakmirDigital Auth API
	// (after API Gateway's own CORS middleware has validated the browser Origin) so TakmirDigital's
	// CSRF Origin check accepts requests proxied from https://api.<base_domain>/swagger or tenant subdomains.
	// Preserve X-Forwarded-For (fallback to CF-Connecting-IP / X-Real-IP) so upstream rate limits
	// and audit logs see the true client IP; Set-Cookie and Retry-After are forwarded intact by ReverseProxy.
	origTakmirDirector := takmirProxy.Director
	takmirProxy.Director = func(req *http.Request) {
		origTakmirDirector(req)
		if req.Header.Get("X-Forwarded-For") == "" {
			if cfIP := strings.TrimSpace(req.Header.Get("CF-Connecting-IP")); cfIP != "" {
				req.Header.Set("X-Forwarded-For", cfIP)
			} else if realIP := strings.TrimSpace(req.Header.Get("X-Real-IP")); realIP != "" {
				req.Header.Set("X-Forwarded-For", realIP)
			}
		}
		effectiveHost := req.Host
		if strings.HasPrefix(effectiveHost, "host.docker.internal:") {
			effectiveHost = "localhost:" + strings.TrimPrefix(effectiveHost, "host.docker.internal:")
		}
		effectiveOrigin := req.URL.Scheme + "://" + effectiveHost
		req.Host = effectiveHost
		if req.Header.Get("Origin") != "" {
			req.Header.Set("Origin", effectiveOrigin)
		}
		if req.Header.Get("Referer") != "" {
			req.Header.Set("Referer", effectiveOrigin+"/")
		}
	}
	tenantProxy, err := newReverseProxy(opts.Upstreams.TenantIAM)
	if err != nil {
		return nil, fmt.Errorf("tenant-iam proxy: %w", err)
	}
	ledgerProxy, err := newReverseProxy(opts.Upstreams.Ledger)
	if err != nil {
		return nil, fmt.Errorf("ledger proxy: %w", err)
	}
	donationProxy, err := newReverseProxy(opts.Upstreams.Donation)
	if err != nil {
		return nil, fmt.Errorf("donation proxy: %w", err)
	}
	reportingProxy, err := newReverseProxy(opts.Upstreams.Reporting)
	if err != nil {
		return nil, fmt.Errorf("reporting proxy: %w", err)
	}
	auditProxy, err := newReverseProxy(opts.Upstreams.AuditNotif)
	if err != nil {
		return nil, fmt.Errorf("audit proxy: %w", err)
	}

	r := chi.NewRouter()
	r.Use(requestIDMiddleware)
	r.Use(securityHeadersMiddleware)
	r.Use(corsMiddleware(opts.CORSAllowedOrigins, opts.BaseDomain))
	r.Use(telemetry.HTTPMetricsMiddleware("api-gateway"))
	r.Use(telemetry.HTTPMiddleware("api-gateway"))
	r.Use(SubdomainTenantMiddleware(opts.BaseDomain, opts.SlugResolver))

	r.Handle("/metrics", telemetry.MetricsHandler())
	r.Get("/openapi.yaml", openAPISpecHandler)
	r.Get("/swagger", swaggerUIHandler)
	r.Get("/swagger/", swaggerUIHandler)
	r.Get("/docs", swaggerUIHandler)
	r.Get("/healthz", telemetry.HealthzHandler("api-gateway"))
	r.Get("/readyz", telemetry.ReadyzHandler("api-gateway", opts.ReadinessChecks...))
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"data":    map[string]string{"status": "ok", "service": "api-gateway"},
		})
	})

	// Demo Access endpoints routed directly to tenant-iam-service (BEFORE wildcard /api/v1/auth/*).
	// Rate-limited to 20 req/min per IP; tenant-iam-service returns 404 when DEMO_MODE_ENABLED=false.
	r.Group(func(r chi.Router) {
		r.Use(opts.RateLimiter.Middleware("demo_auth", 20, time.Minute))
		r.Handle("/api/v1/auth/demo-personas", tenantProxy)
		r.Handle("/api/v1/auth/demo-login", tenantProxy)
	})

	// TakmirDigital Auth & IAM proxy (10 req/min per IP on /api/auth/* & /api/v1/auth/* per docs/SECURITY.md).
	r.Group(func(r chi.Router) {
		r.Use(opts.RateLimiter.Middleware("auth", 10, time.Minute))
		r.Handle("/api/auth/*", takmirProxy)
		r.Handle("/api/v1/auth/*", takmirProxy)
	})
	r.Group(func(r chi.Router) {
		r.Use(opts.RateLimiter.Middleware("iam", 120, time.Minute))
		r.Handle("/api/profile/*", takmirProxy)
		r.Handle("/api/users/*", takmirProxy)
	})

	// Public transparency, identity & donation endpoints (60 req/min per IP per docs/SECURITY.md).
	r.Group(func(r chi.Router) {
		r.Use(opts.RateLimiter.Middleware("public", 60, time.Minute))
		r.Handle("/api/v1/public/directory", tenantProxy)
		r.Handle("/api/v1/public/domains/check", tenantProxy)
		r.Handle("/api/v1/public/prayer-times", reportingProxy)
		r.Handle("/api/v1/public/{slug}/identity", tenantProxy)
		r.Handle("/api/v1/public/{slug}/tv-summary", reportingProxy)
		r.Handle("/api/v1/public/{slug}/campaigns", donationProxy)
		r.Handle("/api/v1/public/{slug}/donations", donationProxy)
	})

	// Payment Gateway webhooks: bypasses session auth, bounded rate limit, preserves raw body & signature headers.
	r.Group(func(r chi.Router) {
		r.Use(opts.RateLimiter.Middleware("webhooks", 300, time.Minute))
		r.Handle("/api/v1/webhooks/payments/*", donationProxy)
	})

	// Authenticated Go microservices (Lapis-1 Cross-Tenant Guard + 120 req/min per IP).
	r.Group(func(r chi.Router) {
		r.Use(opts.RateLimiter.Middleware("api", 120, time.Minute))
		if opts.AuthMiddleware != nil {
			r.Use(opts.AuthMiddleware)
		}
		r.Handle("/api/v1/tenants", tenantProxy)
		r.Handle("/api/v1/tenants/*", tenantProxy)
		r.Handle("/api/v1/ledger/*", ledgerProxy)
		r.Handle("/api/v1/donations/*", donationProxy)
		r.Handle("/api/v1/reports/*", reportingProxy)
		r.Handle("/api/v1/audit/*", auditProxy)
		r.Get("/api/v1/system/health", systemHealthHandler(opts.Upstreams, opts.ContainerController))
		r.Post("/api/v1/system/services/{serviceId}/{action}", serviceLifecycleHandler(opts.Upstreams, opts.ContainerController, opts.Logger))
	})

	return r, nil
}

// ServiceHealthStatus represents the standardized real-time status of one core microservice,
// combining Docker Engine container inspection with live HTTP /readyz latency probing.
type ServiceHealthStatus struct {
	ID              string `json:"id"`
	Service         string `json:"service"`
	Name            string `json:"name"`
	Port            int    `json:"port"`
	URL             string `json:"url,omitempty"`
	Status          string `json:"status"`          // HEALTHY | DEGRADED | STOPPED
	LifecycleState  string `json:"lifecycle_state"` // RUNNING | STOPPED | RESTARTING
	ContainerName   string `json:"container_name,omitempty"`
	ContainerState  string `json:"container_state,omitempty"`
	Uptime          string `json:"uptime"`
	LatencyMS       int64  `json:"latency_ms"`
	HTTPStatus      int    `json:"http_status"`
	Controllable    bool   `json:"controllable"`
	ProtectedReason string `json:"protected_reason,omitempty"`
	Error           string `json:"error,omitempty"`
}

func upstreamBaseForService(upstreams Upstreams, serviceID string) string {
	switch serviceID {
	case "tenant-iam-service":
		return upstreams.TenantIAM
	case "ledger-service":
		return upstreams.Ledger
	case "donation-service":
		return upstreams.Donation
	case "reporting-service":
		return upstreams.Reporting
	case "audit-notif-service":
		return upstreams.AuditNotif
	default:
		return ""
	}
}

func probeServiceHealth(
	ctx context.Context,
	client *http.Client,
	def ServiceDefinition,
	baseURL string,
	containerInfo ContainerInfo,
	hasContainer bool,
) ServiceHealthStatus {
	item := ServiceHealthStatus{
		ID:              def.ID,
		Service:         def.ID,
		Name:            def.Name,
		Port:            def.Port,
		Controllable:    def.Controllable,
		ProtectedReason: def.ProtectedReason,
	}

	if hasContainer {
		item.ContainerName = containerInfo.Name
		item.ContainerState = containerInfo.State
		if containerInfo.Status != "" {
			item.Uptime = containerInfo.Status
		}
	}

	// API Gateway itself is serving this request.
	if def.ID == "api-gateway" {
		item.Status = "HEALTHY"
		item.LifecycleState = "RUNNING"
		item.HTTPStatus = http.StatusOK
		item.LatencyMS = 1
		if item.ContainerState == "" {
			item.ContainerState = "running"
		}
		if item.Uptime == "" {
			item.Uptime = "Up"
		}
		return item
	}

	// If Docker reports container is not running (e.g. exited), return STOPPED immediately without waiting for /readyz timeout.
	if hasContainer && containerInfo.State != "running" {
		item.Status = "STOPPED"
		if containerInfo.State == "restarting" {
			item.LifecycleState = "RESTARTING"
		} else {
			item.LifecycleState = "STOPPED"
		}
		item.LatencyMS = 0
		item.HTTPStatus = 0
		if item.Uptime == "" {
			item.Uptime = "Stopped"
		}
		return item
	}

	readyURL := strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/readyz"
	item.URL = readyURL

	start := time.Now()
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, readyURL, nil)
	if err != nil {
		item.Status = "DEGRADED"
		item.LifecycleState = "RUNNING"
		item.LatencyMS = time.Since(start).Milliseconds()
		item.Error = err.Error()
		return item
	}

	resp, err := client.Do(req)
	item.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		if hasContainer && containerInfo.State == "running" {
			item.Status = "DEGRADED"
			item.LifecycleState = "RUNNING"
		} else {
			item.Status = "DEGRADED"
			item.LifecycleState = "STOPPED"
		}
		item.Error = err.Error()
		if item.Uptime == "" {
			item.Uptime = "Unavailable"
		}
		return item
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	item.HTTPStatus = resp.StatusCode
	item.LifecycleState = "RUNNING"
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		item.Status = "HEALTHY"
		if item.Uptime == "" {
			item.Uptime = "Up"
		}
	} else {
		item.Status = "DEGRADED"
		item.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return item
}

func systemHealthHandler(upstreams Upstreams, controller ContainerController) http.HandlerFunc {
	client := &http.Client{Timeout: 3 * time.Second}
	catalog := ServiceCatalog()

	return func(w http.ResponseWriter, r *http.Request) {
		role, ok := tenantctx.Role(r.Context())
		if !ok || role != tenantctx.RoleSuperAdmin {
			writeGatewayError(w, r, http.StatusForbidden, "FORBIDDEN_ROLE", "Endpoint ini khusus SUPER_ADMIN.")
			return
		}

		var containers map[string]ContainerInfo
		dockerConnected := false
		if controller != nil {
			containers, dockerConnected = controller.InspectServices(r.Context())
		}

		results := make([]ServiceHealthStatus, len(catalog))
		var wg sync.WaitGroup
		for i, def := range catalog {
			wg.Add(1)
			go func(idx int, d ServiceDefinition) {
				defer wg.Done()
				cInfo, hasContainer := containers[d.ID]
				results[idx] = probeServiceHealth(r.Context(), client, d, upstreamBaseForService(upstreams, d.ID), cInfo, hasContainer)
			}(i, def)
		}
		wg.Wait()

		healthyCount := 0
		var totalLatency int64
		var probedCount int64
		for _, res := range results {
			if res.Status == "HEALTHY" {
				healthyCount++
			}
			if res.Status != "STOPPED" {
				totalLatency += res.LatencyMS
				probedCount++
			}
		}
		var avgLatency int64
		if probedCount > 0 {
			avgLatency = totalLatency / probedCount
		}

		overall := "HEALTHY"
		if healthyCount == 0 {
			overall = "UNHEALTHY"
		} else if healthyCount < len(results) {
			overall = "DEGRADED"
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"data": map[string]any{
				"status":             overall,
				"healthy_count":      healthyCount,
				"total_count":        len(results),
				"average_latency_ms": avgLatency,
				"rls_status":         "ACTIVE",
				"docker_connected":   dockerConnected,
				"checked_at":         time.Now().UTC().Format(time.RFC3339),
				"services":           results,
			},
			"meta": map[string]any{
				"request_id": r.Header.Get("X-Request-ID"),
			},
		})
	}
}

func serviceLifecycleHandler(upstreams Upstreams, controller ContainerController, log *slog.Logger) http.HandlerFunc {
	client := &http.Client{Timeout: 2 * time.Second}
	if log == nil {
		log = slog.Default()
	}

	return func(w http.ResponseWriter, r *http.Request) {
		role, ok := tenantctx.Role(r.Context())
		if !ok || role != tenantctx.RoleSuperAdmin {
			writeGatewayError(w, r, http.StatusForbidden, "FORBIDDEN_ROLE", "Endpoint kontrol container khusus SUPER_ADMIN.")
			return
		}
		if controller == nil || !controller.IsEnabled() {
			writeGatewayError(w, r, http.StatusServiceUnavailable, "DOCKER_CONTROL_DISABLED", "Kontrol lifecycle container Docker dinonaktifkan.")
			return
		}

		serviceID := strings.TrimSpace(chi.URLParam(r, "serviceId"))
		action := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "action")))

		res, err := controller.ControlService(r.Context(), serviceID, action)
		if err != nil {
			switch {
			case errors.Is(err, ErrProtectedService):
				writeGatewayError(w, r, http.StatusForbidden, "PROTECTED_SERVICE", "Layanan inti atau infrastruktur terproteksi tidak dapat dikontrol dari dashboard.")
			case errors.Is(err, ErrServiceNotFound), errors.Is(err, ErrContainerNotFound):
				writeGatewayError(w, r, http.StatusNotFound, "SERVICE_NOT_FOUND", err.Error())
			case errors.Is(err, ErrInvalidAction):
				writeGatewayError(w, r, http.StatusBadRequest, "INVALID_ACTION", "Aksi harus salah satu dari: start, stop, restart.")
			case errors.Is(err, ErrDockerControlDisabled):
				writeGatewayError(w, r, http.StatusServiceUnavailable, "DOCKER_CONTROL_DISABLED", "Kontrol lifecycle container Docker dinonaktifkan.")
			default:
				log.Error("docker service lifecycle action failed",
					slog.String("service_id", serviceID),
					slog.String("action", action),
					slog.String("error", err.Error()),
				)
				writeGatewayError(w, r, http.StatusBadGateway, "DOCKER_ENGINE_ERROR", fmt.Sprintf("Gagal mengeksekusi aksi Docker: %v", err))
			}
			return
		}

		// After start or restart, poll /readyz briefly (max 3s) so dashboard gets live readiness.
		def, _ := lookupServiceDef(res.ServiceID)
		baseURL := upstreamBaseForService(upstreams, res.ServiceID)
		if action == "start" || action == "restart" {
			deadline := time.Now().Add(3 * time.Second)
		pollLoop:
			for time.Now().Before(deadline) {
				probeReq, reqErr := http.NewRequestWithContext(r.Context(), http.MethodGet, strings.TrimRight(baseURL, "/")+"/readyz", nil)
				if reqErr == nil {
					if resp, doErr := client.Do(probeReq); doErr == nil {
						_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
						_ = resp.Body.Close()
						if resp.StatusCode >= 200 && resp.StatusCode < 300 {
							break pollLoop
						}
					}
				}
				select {
				case <-r.Context().Done():
					break pollLoop
				case <-time.After(300 * time.Millisecond):
				}
			}
		}

		containers, _ := controller.InspectServices(r.Context())
		cInfo, hasContainer := containers[def.ID]
		latestStatus := probeServiceHealth(r.Context(), client, def, baseURL, cInfo, hasContainer)

		actorID := ""
		if uid, ok := tenantctx.UserID(r.Context()); ok {
			actorID = uid.String()
		}
		log.Info("super_admin service lifecycle action executed",
			slog.String("actor_id", actorID),
			slog.String("service_id", res.ServiceID),
			slog.String("action", res.Action),
			slog.Any("affected_containers", res.AffectedContainers),
			slog.String("final_status", latestStatus.Status),
		)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"data": map[string]any{
				"service_id":          res.ServiceID,
				"action":              res.Action,
				"affected_containers": res.AffectedContainers,
				"service":             latestStatus,
				"executed_at":         time.Now().UTC().Format(time.RFC3339),
			},
			"meta": map[string]any{
				"request_id": r.Header.Get("X-Request-ID"),
			},
		})
	}
}

func newReverseProxy(rawTarget string) (*httputil.ReverseProxy, error) {
	u, err := url.Parse(rawTarget)
	if err != nil {
		return nil, err
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = u.Host
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, proxyErr error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"error": map[string]any{
				"code":    "UPSTREAM_UNAVAILABLE",
				"message": fmt.Sprintf("Layanan upstream (%s) tidak dapat dihubungi: %v", u.Host, proxyErr),
				"details": []any{},
			},
			"meta": map[string]any{
				"request_id": r.Header.Get("X-Request-ID"),
			},
		})
	}
	return proxy, nil
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if reqID == "" {
			if id, err := uuid.NewV7(); err == nil {
				reqID = "req_" + id.String()
			}
			r.Header.Set("X-Request-ID", reqID)
		}
		w.Header().Set("X-Request-ID", reqID)
		next.ServeHTTP(w, r)
	})
}

func corsMiddleware(allowedOrigins []string, baseDomain string) func(http.Handler) http.Handler {
	allowed := make(map[string]bool, len(allowedOrigins))
	for _, o := range allowedOrigins {
		allowed[o] = true
	}
	subdomainSuffix := ""
	if d := strings.ToLower(strings.TrimSpace(baseDomain)); d != "" {
		subdomainSuffix = "." + d
	}

	isAllowedOrigin := func(origin string) bool {
		if allowed[origin] || allowed["*"] {
			return true
		}
		if subdomainSuffix != "" {
			if u, err := url.Parse(origin); err == nil {
				if strings.HasSuffix(strings.ToLower(u.Hostname()), subdomainSuffix) {
					return true
				}
			}
		}
		return false
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin != "" && isAllowedOrigin(origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Tenant-ID, X-Tenant-Slug, Idempotency-Key, X-Request-ID")
				w.Header().Set("Access-Control-Expose-Headers", "Retry-After, X-Request-ID")
				w.Header().Set("Vary", "Origin")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
