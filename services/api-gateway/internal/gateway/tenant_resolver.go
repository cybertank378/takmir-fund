package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/status"

	"github.com/masjidfin/backend/pkg/telemetry"
)

const (
	tenantServiceName = "tenant.v1.TenantService"
	jsonCodecName     = "json"
)

// ErrTenantNotFound is returned when a mosque slug cannot be resolved.
var ErrTenantNotFound = errors.New("tenant not found")

func init() {
	if encoding.GetCodec(jsonCodecName) == nil {
		encoding.RegisterCodec(jsonCodec{})
	}
}

type jsonCodec struct{}

func (jsonCodec) Name() string               { return jsonCodecName }
func (jsonCodec) Marshal(v any) ([]byte, error) { return json.Marshal(v) }
func (jsonCodec) Unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

// ResolvedTenant holds tenant ID, slug, and operational status returned by TenantHostResolver.
type ResolvedTenant struct {
	TenantID uuid.UUID
	Slug     string
	Status   string // ACTIVE, SUSPENDED
}

// SlugResolver resolves a mosque subdomain slug to its tenant UUID and status.
type SlugResolver interface {
	ResolveSlug(ctx context.Context, slug string) (ResolvedTenant, error)
}

// TenantHostResolver extends SlugResolver with verified custom domain resolution.
type TenantHostResolver interface {
	SlugResolver
	ResolveDomain(ctx context.Context, domain string) (ResolvedTenant, error)
}

type cachedSlug struct {
	tenant    ResolvedTenant
	expiresAt time.Time
}

// GRPCSlugResolver resolves mosque slugs & verified custom domains via tenant-iam-service gRPC with a 5m TTL cache.
type GRPCSlugResolver struct {
	conn        *grpc.ClientConn
	cacheTTL    time.Duration
	mu          sync.RWMutex
	cache       map[string]cachedSlug
	domainCache map[string]cachedSlug
}

func NewGRPCSlugResolver(target string, cacheTTL time.Duration) (*GRPCSlugResolver, error) {
	if cacheTTL <= 0 {
		cacheTTL = 5 * time.Minute
	}
	conn, err := grpc.NewClient(
		target,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.CallContentSubtype(jsonCodecName)),
		grpc.WithUnaryInterceptor(telemetry.GRPCUnaryClientInterceptor("api-gateway")),
	)
	if err != nil {
		return nil, fmt.Errorf("dial tenant-iam-service gRPC: %w", err)
	}
	return &GRPCSlugResolver{
		conn:        conn,
		cacheTTL:    cacheTTL,
		cache:       make(map[string]cachedSlug),
		domainCache: make(map[string]cachedSlug),
	}, nil
}

func (r *GRPCSlugResolver) Close() error {
	if r == nil || r.conn == nil {
		return nil
	}
	return r.conn.Close()
}

func (r *GRPCSlugResolver) ResolveSlug(ctx context.Context, slug string) (ResolvedTenant, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	r.mu.RLock()
	if item, ok := r.cache[slug]; ok && time.Now().Before(item.expiresAt) {
		r.mu.RUnlock()
		return item.tenant, nil
	}
	r.mu.RUnlock()

	req := struct {
		Slug string `json:"slug"`
	}{Slug: slug}
	var resp struct {
		TenantID string `json:"tenant_id"`
		Slug     string `json:"slug"`
		Status   string `json:"status"`
	}
	if err := r.conn.Invoke(ctx, "/"+tenantServiceName+"/GetTenantBySlug", &req, &resp); err != nil {
		if status.Code(err) == codes.NotFound {
			return ResolvedTenant{}, ErrTenantNotFound
		}
		return ResolvedTenant{}, err
	}
	tid, err := uuid.Parse(resp.TenantID)
	if err != nil {
		return ResolvedTenant{}, ErrTenantNotFound
	}
	resolved := ResolvedTenant{TenantID: tid, Slug: resp.Slug, Status: resp.Status}

	r.mu.Lock()
	r.cache[slug] = cachedSlug{tenant: resolved, expiresAt: time.Now().Add(r.cacheTTL)}
	r.mu.Unlock()
	return resolved, nil
}

// ResolveDomain resolves a VERIFIED custom domain via tenant-iam-service gRPC GetTenantByDomain with a 5m TTL cache.
func (r *GRPCSlugResolver) ResolveDomain(ctx context.Context, domain string) (ResolvedTenant, error) {
	domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if domain == "" {
		return ResolvedTenant{}, ErrTenantNotFound
	}
	r.mu.RLock()
	if item, ok := r.domainCache[domain]; ok && time.Now().Before(item.expiresAt) {
		r.mu.RUnlock()
		return item.tenant, nil
	}
	r.mu.RUnlock()

	req := struct {
		Domain string `json:"domain"`
	}{Domain: domain}
	var resp struct {
		TenantID string `json:"tenant_id"`
		Slug     string `json:"slug"`
		Status   string `json:"status"`
	}
	if err := r.conn.Invoke(ctx, "/"+tenantServiceName+"/GetTenantByDomain", &req, &resp); err != nil {
		if status.Code(err) == codes.NotFound {
			return ResolvedTenant{}, ErrTenantNotFound
		}
		return ResolvedTenant{}, err
	}
	tid, err := uuid.Parse(resp.TenantID)
	if err != nil {
		return ResolvedTenant{}, ErrTenantNotFound
	}
	resolved := ResolvedTenant{TenantID: tid, Slug: resp.Slug, Status: resp.Status}

	r.mu.Lock()
	if r.domainCache == nil {
		r.domainCache = make(map[string]cachedSlug)
	}
	r.domainCache[domain] = cachedSlug{tenant: resolved, expiresAt: time.Now().Add(r.cacheTTL)}
	r.mu.Unlock()
	return resolved, nil
}

func normalizeHostOnly(rawHost string) string {
	host := strings.ToLower(strings.TrimSpace(rawHost))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else if idx := strings.Index(host, ":"); idx > 0 {
		host = host[:idx]
	}
	return strings.TrimSuffix(host, ".")
}

func isPlatformOrInternalHost(host, baseDomain string) bool {
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		host == "example.com" || strings.HasSuffix(host, ".example.com") ||
		!strings.Contains(host, ".") {
		return true
	}
	if net.ParseIP(host) != nil {
		return true
	}
	base := strings.ToLower(strings.Trim(strings.TrimSpace(baseDomain), "."))
	if base != "" && (host == base || strings.HasSuffix(host, "."+base)) {
		return true
	}
	return false
}

// SubdomainTenantMiddleware extracts `<slug>` from `X-Tenant-Slug` or `Host: <slug>.<baseDomain>`,
// or falls back to custom domain resolution via `X-Tenant-Domain` / external `Host`.
// Returns 404 if unknown/unverified, 403 if SUSPENDED, or injects X-Tenant-ID (and X-Tenant-Slug).
func SubdomainTenantMiddleware(baseDomain string, resolver SlugResolver) func(http.Handler) http.Handler {
	base := strings.ToLower(strings.Trim(strings.TrimSpace(baseDomain), "."))
	suffix := "." + base
	domainResolver, hasDomainResolver := resolver.(TenantHostResolver)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if resolver == nil || r.Header.Get("X-Tenant-ID") != "" {
				next.ServeHTTP(w, r)
				return
			}

			host := normalizeHostOnly(r.Host)
			slug := strings.TrimSpace(r.Header.Get("X-Tenant-Slug"))
			if slug == "" && base != "" && strings.HasSuffix(host, suffix) {
				candidate := strings.TrimSuffix(host, suffix)
				if candidate != "" && candidate != "api" && candidate != "www" && !strings.Contains(candidate, ".") {
					slug = candidate
				}
			}

			if slug != "" {
				resolved, err := resolver.ResolveSlug(r.Context(), slug)
				if err != nil {
					if errors.Is(err, ErrTenantNotFound) {
						writeGatewayError(w, r, http.StatusNotFound, "TENANT_NOT_FOUND", "Masjid tidak ditemukan.")
						return
					}
					writeGatewayError(w, r, http.StatusServiceUnavailable, "TENANT_LOOKUP_FAILED", "Gagal memverifikasi tenant.")
					return
				}
				if strings.EqualFold(resolved.Status, "SUSPENDED") {
					writeGatewayError(w, r, http.StatusForbidden, "TENANT_SUSPENDED", "Akun masjid sedang dinonaktifkan.")
					return
				}
				if resolved.TenantID != uuid.Nil {
					r.Header.Set("X-Tenant-ID", resolved.TenantID.String())
				}
				if resolved.Slug != "" && r.Header.Get("X-Tenant-Slug") == "" {
					r.Header.Set("X-Tenant-Slug", resolved.Slug)
				}
				next.ServeHTTP(w, r)
				return
			}

			// Fallback: custom domain resolution via explicit X-Tenant-Domain header or external Host.
			if hasDomainResolver {
				customDomain := normalizeHostOnly(r.Header.Get("X-Tenant-Domain"))
				if customDomain == "" && !isPlatformOrInternalHost(host, base) {
					customDomain = host
				}
				if customDomain != "" {
					resolved, err := domainResolver.ResolveDomain(r.Context(), customDomain)
					if err != nil {
						if errors.Is(err, ErrTenantNotFound) {
							writeGatewayError(w, r, http.StatusNotFound, "DOMAIN_NOT_FOUND", "Custom domain masjid tidak ditemukan atau belum terverifikasi.")
							return
						}
						writeGatewayError(w, r, http.StatusServiceUnavailable, "TENANT_LOOKUP_FAILED", "Gagal memverifikasi custom domain tenant.")
						return
					}
					if strings.EqualFold(resolved.Status, "SUSPENDED") {
						writeGatewayError(w, r, http.StatusForbidden, "TENANT_SUSPENDED", "Akun masjid sedang dinonaktifkan.")
						return
					}
					if resolved.TenantID != uuid.Nil {
						r.Header.Set("X-Tenant-ID", resolved.TenantID.String())
					}
					if resolved.Slug != "" {
						r.Header.Set("X-Tenant-Slug", resolved.Slug)
					}
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

func writeGatewayError(w http.ResponseWriter, r *http.Request, statusCode int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": false,
		"error":   map[string]any{"code": code, "message": msg},
		"meta":    map[string]any{"request_id": r.Header.Get("X-Request-ID")},
	})
}
