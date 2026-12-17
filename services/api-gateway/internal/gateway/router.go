package gateway

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/telemetry"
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
	BaseDomain         string
	CORSAllowedOrigins []string
	Upstreams          Upstreams
	RateLimiter        *RateLimiter
	SlugResolver       SlugResolver
	AuthMiddleware     func(http.Handler) http.Handler // Optional Lapis-1 TakmirDigital session + Cross-Tenant guard
	ReadinessChecks    []telemetry.ReadinessCheck
	Logger             *slog.Logger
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
	origTakmirDirector := takmirProxy.Director
	takmirProxy.Director = func(req *http.Request) {
		origTakmirDirector(req)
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

	// Public transparency & donation endpoints (60 req/min per IP per docs/SECURITY.md).
	r.Group(func(r chi.Router) {
		r.Use(opts.RateLimiter.Middleware("public", 60, time.Minute))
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
		r.Handle("/api/v1/tenants/*", tenantProxy)
		r.Handle("/api/v1/ledger/*", ledgerProxy)
		r.Handle("/api/v1/donations/*", donationProxy)
		r.Handle("/api/v1/reports/*", reportingProxy)
		r.Handle("/api/v1/audit/*", auditProxy)
	})

	return r, nil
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
