package grpc

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding"

	"github.com/masjidfin/backend/pkg/telemetry"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/port"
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

type cachedThreshold struct {
	value     int64
	expiresAt time.Time
}

// TenantClient calls tenant-iam-service over gRPC with a 5-minute TTL cache for approval_threshold.
type TenantClient struct {
	conn     *grpc.ClientConn
	cacheTTL time.Duration
	mu       sync.RWMutex
	cache    map[uuid.UUID]cachedThreshold
}

// NewTenantClient dials tenant-iam-service gRPC endpoint.
func NewTenantClient(target string, cacheTTL time.Duration) (*TenantClient, error) {
	if cacheTTL <= 0 {
		cacheTTL = 5 * time.Minute
	}
	conn, err := grpc.NewClient(
		target,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.CallContentSubtype(jsonCodecName)),
		grpc.WithUnaryInterceptor(telemetry.GRPCUnaryClientInterceptor("ledger-service")),
	)
	if err != nil {
		return nil, fmt.Errorf("dial tenant-iam-service gRPC %q: %w", target, err)
	}
	return &TenantClient{
		conn:     conn,
		cacheTTL: cacheTTL,
		cache:    make(map[uuid.UUID]cachedThreshold),
	}, nil
}

// Close closes the underlying gRPC connection.
func (c *TenantClient) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func (c *TenantClient) GetApprovalThreshold(ctx context.Context, tenantID uuid.UUID) (int64, error) {
	c.mu.RLock()
	if item, ok := c.cache[tenantID]; ok && time.Now().Before(item.expiresAt) {
		c.mu.RUnlock()
		return item.value, nil
	}
	c.mu.RUnlock()

	req := struct {
		TenantID string `json:"tenant_id"`
	}{TenantID: tenantID.String()}

	var resp struct {
		ApprovalThreshold int64 `json:"approval_threshold"`
	}
	if err := c.conn.Invoke(ctx, "/"+tenantServiceName+"/GetTenantConfig", &req, &resp); err != nil {
		return 0, fmt.Errorf("gRPC GetTenantConfig: %w", err)
	}

	c.mu.Lock()
	c.cache[tenantID] = cachedThreshold{
		value:     resp.ApprovalThreshold,
		expiresAt: time.Now().Add(c.cacheTTL),
	}
	c.mu.Unlock()

	return resp.ApprovalThreshold, nil
}

func (c *TenantClient) VerifyMembership(ctx context.Context, tenantID, userID uuid.UUID) (port.FinanceMembership, error) {
	req := struct {
		TenantID string `json:"tenant_id"`
		UserID   string `json:"user_id"`
	}{
		TenantID: tenantID.String(),
		UserID:   userID.String(),
	}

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
