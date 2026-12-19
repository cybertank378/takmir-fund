package grpc

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/status"

	"github.com/masjidfin/backend/pkg/telemetry"
	"github.com/masjidfin/backend/services/donation-service/internal/application/port"
	"github.com/masjidfin/backend/services/donation-service/internal/domain"
)

const (
	tenantServiceName = "tenant.v1.TenantService"
	jsonCodecName     = "json"
)

func init() {
	if encoding.GetCodec(jsonCodecName) == nil {
		encoding.RegisterCodec(jsonCodec{})
	}
}

type jsonCodec struct{}

func (jsonCodec) Name() string               { return jsonCodecName }
func (jsonCodec) Marshal(v any) ([]byte, error) { return json.Marshal(v) }
func (jsonCodec) Unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

type cachedTenant struct {
	tenant    port.ResolvedTenant
	expiresAt time.Time
}

type cachedPlan struct {
	plan      port.TenantPlan
	expiresAt time.Time
}

type TenantClient struct {
	conn      *grpc.ClientConn
	cacheTTL  time.Duration
	mu        sync.RWMutex
	cache     map[string]cachedTenant
	planCache map[uuid.UUID]cachedPlan
}

func NewTenantClient(target string, cacheTTL time.Duration) (*TenantClient, error) {
	if cacheTTL <= 0 {
		cacheTTL = 5 * time.Minute
	}
	conn, err := grpc.NewClient(
		target,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.CallContentSubtype(jsonCodecName)),
		grpc.WithUnaryInterceptor(telemetry.GRPCUnaryClientInterceptor("donation-service")),
	)
	if err != nil {
		return nil, fmt.Errorf("dial tenant-iam-service gRPC %q: %w", target, err)
	}
	return &TenantClient{
		conn:      conn,
		cacheTTL:  cacheTTL,
		cache:     make(map[string]cachedTenant),
		planCache: make(map[uuid.UUID]cachedPlan),
	}, nil
}

func (c *TenantClient) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func (c *TenantClient) GetTenantBySlug(ctx context.Context, slug string) (port.ResolvedTenant, error) {
	c.mu.RLock()
	if item, ok := c.cache[slug]; ok && time.Now().Before(item.expiresAt) {
		c.mu.RUnlock()
		return item.tenant, nil
	}
	c.mu.RUnlock()

	req := struct {
		Slug string `json:"slug"`
	}{Slug: slug}
	var resp struct {
		TenantID string `json:"tenant_id"`
		Slug     string `json:"slug"`
		Status   string `json:"status"`
	}
	if err := c.conn.Invoke(ctx, "/"+tenantServiceName+"/GetTenantBySlug", &req, &resp); err != nil {
		if status.Code(err) == codes.NotFound {
			return port.ResolvedTenant{}, domain.ErrTenantNotFound
		}
		return port.ResolvedTenant{}, fmt.Errorf("gRPC GetTenantBySlug: %w", err)
	}

	tid, err := uuid.Parse(resp.TenantID)
	if err != nil {
		return port.ResolvedTenant{}, domain.ErrTenantNotFound
	}
	resolved := port.ResolvedTenant{TenantID: tid, Slug: resp.Slug, Status: resp.Status}

	c.mu.Lock()
	c.cache[slug] = cachedTenant{tenant: resolved, expiresAt: time.Now().Add(c.cacheTTL)}
	c.mu.Unlock()
	return resolved, nil
}

func (c *TenantClient) GetTenantPlan(ctx context.Context, tenantID uuid.UUID) (port.TenantPlan, error) {
	c.mu.RLock()
	if item, ok := c.planCache[tenantID]; ok && time.Now().Before(item.expiresAt) {
		c.mu.RUnlock()
		return item.plan, nil
	}
	c.mu.RUnlock()

	req := struct {
		TenantID string `json:"tenant_id"`
	}{TenantID: tenantID.String()}
	var resp struct {
		PlanCode           string `json:"plan_code"`
		SubscriptionStatus string `json:"subscription_status"`
	}
	if err := c.conn.Invoke(ctx, "/"+tenantServiceName+"/GetTenantConfig", &req, &resp); err != nil {
		if status.Code(err) == codes.NotFound {
			return port.TenantPlan{}, domain.ErrTenantNotFound
		}
		return port.TenantPlan{}, fmt.Errorf("gRPC GetTenantConfig: %w", err)
	}

	planCode := resp.PlanCode
	if planCode == "" {
		planCode = "FREE"
	}
	subStatus := resp.SubscriptionStatus
	if subStatus == "" {
		subStatus = "ACTIVE"
	}
	plan := port.TenantPlan{
		PlanCode:           planCode,
		SubscriptionStatus: subStatus,
	}

	c.mu.Lock()
	c.planCache[tenantID] = cachedPlan{plan: plan, expiresAt: time.Now().Add(c.cacheTTL)}
	c.mu.Unlock()
	return plan, nil
}

func (c *TenantClient) VerifyMembership(ctx context.Context, tenantID, userID uuid.UUID) (port.FinanceMembership, error) {
	req := struct {
		TenantID string `json:"tenant_id"`
		UserID   string `json:"user_id"`
	}{TenantID: tenantID.String(), UserID: userID.String()}
	var resp struct {
		IsMember    bool   `json:"is_member"`
		IsActive    bool   `json:"is_active"`
		FinanceRole string `json:"finance_role"`
	}
	if err := c.conn.Invoke(ctx, "/"+tenantServiceName+"/VerifyMembership", &req, &resp); err != nil {
		return port.FinanceMembership{}, fmt.Errorf("gRPC VerifyMembership: %w", err)
	}
	return port.FinanceMembership{
		IsMember:    resp.IsMember,
		IsActive:    resp.IsActive,
		FinanceRole: resp.FinanceRole,
	}, nil
}
