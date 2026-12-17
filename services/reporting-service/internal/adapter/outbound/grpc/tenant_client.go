package grpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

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

func init() {
	if encoding.GetCodec(jsonCodecName) == nil {
		encoding.RegisterCodec(jsonCodec{})
	}
}

type jsonCodec struct{}

func (jsonCodec) Name() string               { return jsonCodecName }
func (jsonCodec) Marshal(v any) ([]byte, error) { return json.Marshal(v) }
func (jsonCodec) Unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

var ErrTenantNotFound = errors.New("tenant not found")

type PublicTenantInfo struct {
	TenantID                  uuid.UUID
	Slug                      string
	PublicTransparencyEnabled bool
	Status                    string
}

type TenantClient struct {
	conn *grpc.ClientConn
}

func NewTenantClient(target string) (*TenantClient, error) {
	conn, err := grpc.NewClient(
		target,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.CallContentSubtype(jsonCodecName)),
		grpc.WithUnaryInterceptor(telemetry.GRPCUnaryClientInterceptor("reporting-service")),
	)
	if err != nil {
		return nil, fmt.Errorf("dial tenant-iam-service gRPC: %w", err)
	}
	return &TenantClient{conn: conn}, nil
}

func (c *TenantClient) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func (c *TenantClient) GetTenantBySlug(ctx context.Context, slug string) (PublicTenantInfo, error) {
	req := struct {
		Slug string `json:"slug"`
	}{Slug: slug}
	var resp struct {
		TenantID                  string `json:"tenant_id"`
		Slug                      string `json:"slug"`
		PublicTransparencyEnabled bool   `json:"public_transparency_enabled"`
		Status                    string `json:"status"`
	}
	if err := c.conn.Invoke(ctx, "/"+tenantServiceName+"/GetTenantBySlug", &req, &resp); err != nil {
		if status.Code(err) == codes.NotFound {
			return PublicTenantInfo{}, ErrTenantNotFound
		}
		return PublicTenantInfo{}, err
	}
	tid, err := uuid.Parse(resp.TenantID)
	if err != nil {
		return PublicTenantInfo{}, ErrTenantNotFound
	}
	return PublicTenantInfo{
		TenantID:                  tid,
		Slug:                      resp.Slug,
		PublicTransparencyEnabled: resp.PublicTransparencyEnabled,
		Status:                    resp.Status,
	}, nil
}
