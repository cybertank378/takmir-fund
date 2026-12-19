package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/tenantctx"
)

const (
	// DefaultSessionCookieName is the HttpOnly JWT cookie set by TakmirDigital Auth API.
	DefaultSessionCookieName = "takmir_session"
	// HeaderTenantID is the optional tenant override header (validated against actor claims).
	HeaderTenantID = "X-Tenant-ID"
	// HeaderRequestID is the request correlation header.
	HeaderRequestID = "X-Request-ID"
)

// ErrUnauthenticated indicates the session cookie is missing, invalid, or expired.
var ErrUnauthenticated = errors.New("middleware: unauthenticated session")

// Actor represents the authenticated user returned by TakmirDigital GET /api/auth/me.
// Supports both "id" and "userId" JSON keys returned by TakmirDigital endpoints.
type Actor struct {
	ID       uuid.UUID  `json:"id"`
	UserID   uuid.UUID  `json:"userId,omitempty"`
	Name     string     `json:"name"`
	Email    string     `json:"email"`
	Username string     `json:"username"`
	Phone    string     `json:"phone"`
	Role     string     `json:"role"`
	MosqueID *uuid.UUID `json:"mosqueId"`
}

func (a *Actor) normalize() {
	if a.ID == uuid.Nil && a.UserID != uuid.Nil {
		a.ID = a.UserID
	}
}

// SessionCache caches verified Actor objects keyed by SHA-256(sessionCookie).
// Implementations may be backed by Redis or in-memory storage.
type SessionCache interface {
	Get(ctx context.Context, key string) (*Actor, bool)
	Set(ctx context.Context, key string, actor Actor, ttl time.Duration)
}

// MemorySessionCache is a concurrency-safe in-memory TTL cache for local dev & tests.
type MemorySessionCache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	actor     Actor
	expiresAt time.Time
}

// NewMemorySessionCache creates an in-memory SessionCache.
func NewMemorySessionCache() *MemorySessionCache {
	return &MemorySessionCache{entries: make(map[string]cacheEntry)}
}

// Get retrieves a non-expired Actor from the cache.
func (c *MemorySessionCache) Get(_ context.Context, key string) (*Actor, bool) {
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || time.Now().After(entry.expiresAt) {
		return nil, false
	}
	cp := entry.actor
	return &cp, true
}

// Set stores an Actor in the cache until ttl elapses.
func (c *MemorySessionCache) Set(_ context.Context, key string, actor Actor, ttl time.Duration) {
	c.mu.Lock()
	c.entries[key] = cacheEntry{
		actor:     actor,
		expiresAt: time.Now().Add(ttl),
	}
	c.mu.Unlock()
}

// TakmirAuthConfig configures the TakmirDigital Auth API middleware.
type TakmirAuthConfig struct {
	BaseURL           string
	CookieName        string
	HTTPClient        *http.Client
	Cache             SessionCache
	CacheTTL          time.Duration
	Logger            *slog.Logger
	DemoModeEnabled   bool
	DemoSessionSecret string
}

// TakmirAuth validates incoming requests against TakmirDigital GET /api/auth/me
// and injects tenant_id, user_id, role, and request_id into context.Context.
type TakmirAuth struct {
	baseURL         string
	cookieName      string
	httpClient      *http.Client
	cache           SessionCache
	cacheTTL        time.Duration
	log             *slog.Logger
	demoModeEnabled bool
	demoSecret      string
}

// NewTakmirAuth constructs a TakmirAuth verifier/middleware.
func NewTakmirAuth(cfg TakmirAuthConfig) (*TakmirAuth, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return nil, errors.New("middleware: TakmirDigital BaseURL is required")
	}
	if cfg.DemoModeEnabled && len(cfg.DemoSessionSecret) < MinDemoSecretLen {
		return nil, ErrInvalidDemoSecret
	}
	cookieName := cfg.CookieName
	if cookieName == "" {
		cookieName = DefaultSessionCookieName
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	cacheTTL := cfg.CacheTTL
	if cacheTTL <= 0 {
		cacheTTL = 30 * time.Second
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}

	return &TakmirAuth{
		baseURL:         baseURL,
		cookieName:      cookieName,
		httpClient:      httpClient,
		cache:           cfg.Cache,
		cacheTTL:        cacheTTL,
		log:             log,
		demoModeEnabled: cfg.DemoModeEnabled,
		demoSecret:      cfg.DemoSessionSecret,
	}, nil
}

// VerifySession validates the takmir_session cookie value against TakmirDigital GET /api/auth/me
// or verifies a signed demo_v1 token when DEMO_MODE_ENABLED=true.
func (a *TakmirAuth) VerifySession(ctx context.Context, sessionCookie string) (*Actor, error) {
	if sessionCookie == "" {
		return nil, ErrUnauthenticated
	}

	if strings.HasPrefix(sessionCookie, DemoTokenPrefix) {
		if !a.demoModeEnabled || len(a.demoSecret) < MinDemoSecretLen {
			return nil, ErrUnauthenticated
		}
		actor, _, err := VerifyDemoToken(a.demoSecret, sessionCookie)
		if err != nil {
			return nil, ErrUnauthenticated
		}
		return actor, nil
	}

	cacheKey := hashSessionKey(sessionCookie)
	if a.cache != nil {
		if actor, ok := a.cache.Get(ctx, cacheKey); ok {
			return actor, nil
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+"/api/auth/me", nil)
	if err != nil {
		return nil, fmt.Errorf("middleware: create auth request: %w", err)
	}
	req.AddCookie(&http.Cookie{Name: a.cookieName, Value: sessionCookie})
	req.Header.Set("Accept", "application/json")

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("middleware: call takmir auth /api/auth/me: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrUnauthenticated
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("middleware: unexpected auth status %d", resp.StatusCode)
	}

	var envelope struct {
		OK   bool            `json:"ok"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return nil, fmt.Errorf("middleware: decode auth response: %w", err)
	}
	if !envelope.OK || len(envelope.Data) == 0 {
		return nil, ErrUnauthenticated
	}

	actor, err := parseActorData(envelope.Data)
	if err != nil || actor.ID == uuid.Nil {
		return nil, ErrUnauthenticated
	}

	if a.cache != nil {
		a.cache.Set(ctx, cacheKey, *actor, a.cacheTTL)
	}
	return actor, nil
}

func parseActorData(raw json.RawMessage) (*Actor, error) {
	// Support both flat `{ "id"|"userId": ..., "role": ..., "mosqueId": ... }`
	// and nested `{ "user": { ... } }` or `{ "actor": { ... } }`.
	var direct Actor
	if err := json.Unmarshal(raw, &direct); err == nil {
		direct.normalize()
		if direct.ID != uuid.Nil {
			return &direct, nil
		}
	}

	var nested struct {
		User  *Actor `json:"user"`
		Actor *Actor `json:"actor"`
	}
	if err := json.Unmarshal(raw, &nested); err != nil {
		return nil, err
	}
	if nested.Actor != nil {
		nested.Actor.normalize()
		if nested.Actor.ID != uuid.Nil {
			return nested.Actor, nil
		}
	}
	if nested.User != nil {
		nested.User.normalize()
		if nested.User.ID != uuid.Nil {
			return nested.User, nil
		}
	}
	return nil, ErrUnauthenticated
}

// Middleware returns an http.Handler middleware that enforces TakmirDigital authentication
// and populates tenantctx (tenant_id, user_id, role, request_id).
func (a *TakmirAuth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := strings.TrimSpace(r.Header.Get(HeaderRequestID))
		if reqID == "" {
			if id, err := uuid.NewV7(); err == nil {
				reqID = "req_" + id.String()
			}
		}
		ctx := tenantctx.WithRequestID(r.Context(), reqID)
		w.Header().Set(HeaderRequestID, reqID)

		cookie, err := r.Cookie(a.cookieName)
		if err != nil || cookie.Value == "" {
			writeAuthError(w, http.StatusUnauthorized, "AUTH_UNAUTHORIZED", "Sesi login tidak ditemukan.", reqID)
			return
		}

		actor, err := a.VerifySession(ctx, cookie.Value)
		if err != nil {
			if errors.Is(err, ErrUnauthenticated) {
				writeAuthError(w, http.StatusUnauthorized, "AUTH_UNAUTHORIZED", "Sesi tidak valid atau sudah berakhir.", reqID)
				return
			}
			a.log.Error("takmir auth verification error",
				slog.String("request_id", reqID),
				slog.String("error", err.Error()),
			)
			writeAuthError(w, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Layanan autentikasi sedang tidak tersedia.", reqID)
			return
		}

		tenantID, code, msg := resolveTenantID(actor, strings.TrimSpace(r.Header.Get(HeaderTenantID)))
		if code != "" {
			writeAuthError(w, http.StatusForbidden, code, msg, reqID)
			return
		}

		ctx = tenantctx.WithUserID(ctx, actor.ID)
		ctx = tenantctx.WithRole(ctx, actor.Role)
		ctx = tenantctx.WithActorProfile(ctx, tenantctx.ActorProfile{
			ID:       actor.ID,
			Name:     actor.Name,
			Email:    actor.Email,
			Username: actor.Username,
			Phone:    actor.Phone,
			Role:     actor.Role,
			MosqueID: actor.MosqueID,
		})
		if tenantID != uuid.Nil {
			ctx = tenantctx.WithTenantID(ctx, tenantID)
		}

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func resolveTenantID(actor *Actor, headerTenant string) (uuid.UUID, string, string) {
	switch actor.Role {
	case tenantctx.RolePengurusMasjid:
		if actor.MosqueID == nil || *actor.MosqueID == uuid.Nil {
			return uuid.Nil, "TENANT_NOT_ASSIGNED", "Akun pengurus belum terhubung ke masjid."
		}
		if headerTenant != "" && headerTenant != actor.MosqueID.String() {
			return uuid.Nil, "TENANT_MISMATCH", "Akses ditolak: X-Tenant-ID tidak sesuai dengan masjid akun Anda."
		}
		return *actor.MosqueID, "", ""

	case tenantctx.RoleAdminLTMNU, tenantctx.RoleSuperAdmin:
		if headerTenant != "" {
			parsed, err := uuid.Parse(headerTenant)
			if err != nil || parsed == uuid.Nil {
				return uuid.Nil, "INVALID_TENANT_ID", "Format header X-Tenant-ID tidak valid."
			}
			return parsed, "", ""
		}
		if actor.MosqueID != nil && *actor.MosqueID != uuid.Nil {
			return *actor.MosqueID, "", ""
		}
		return uuid.Nil, "", ""

	default:
		return uuid.Nil, "FORBIDDEN_ROLE", "Peran akun tidak memiliki akses."
	}
}

func hashSessionKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return "takmir_session:" + hex.EncodeToString(sum[:])
}

func writeAuthError(w http.ResponseWriter, status int, code, message, reqID string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": false,
		"error": map[string]any{
			"code":    code,
			"message": message,
			"details": []any{},
		},
		"meta": map[string]any{
			"request_id": reqID,
		},
	})
}
