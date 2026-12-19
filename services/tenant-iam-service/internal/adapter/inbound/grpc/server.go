package grpc

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/status"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain"
)

const (
	// ServiceName matches api/proto/tenant/v1/tenant.proto (`tenant.v1.TenantService`).
	ServiceName = "tenant.v1.TenantService"
	// JSONCodecName is registered for lightweight gRPC serialization prior to buf codegen.
	JSONCodecName = "json"
)

func init() {
	encoding.RegisterCodec(jsonCodec{})
}

type jsonCodec struct{}

func (jsonCodec) Name() string               { return JSONCodecName }
func (jsonCodec) Marshal(v any) ([]byte, error) { return json.Marshal(v) }
func (jsonCodec) Unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

// GetTenantConfigRequest mirrors tenant.v1.GetTenantConfigRequest.
type GetTenantConfigRequest struct {
	TenantID string `json:"tenant_id"`
}

// GetTenantBySlugRequest mirrors tenant.v1.GetTenantBySlugRequest.
type GetTenantBySlugRequest struct {
	Slug string `json:"slug"`
}

// GetTenantByDomainRequest mirrors tenant.v1.GetTenantByDomainRequest.
type GetTenantByDomainRequest struct {
	Domain string `json:"domain"`
}

// TenantConfigResponse mirrors tenant.v1.TenantConfigResponse.
type TenantConfigResponse struct {
	TenantID                  string `json:"tenant_id"`
	Slug                      string `json:"slug"`
	Timezone                  string `json:"timezone"`
	ApprovalThreshold         int64  `json:"approval_threshold"`
	PublicTransparencyEnabled bool   `json:"public_transparency_enabled"`
	Status                    string `json:"status"`
	PaymentGatewayConfigJSON  string `json:"payment_gateway_config_json"`
	PlanCode                  string `json:"plan_code"`
	SubscriptionStatus        string `json:"subscription_status"`
}

// VerifyMembershipRequest mirrors tenant.v1.VerifyMembershipRequest.
type VerifyMembershipRequest struct {
	TenantID string `json:"tenant_id"`
	UserID   string `json:"user_id"`
}

// VerifyMembershipResponse mirrors tenant.v1.VerifyMembershipResponse.
type VerifyMembershipResponse struct {
	IsMember    bool   `json:"is_member"`
	IsActive    bool   `json:"is_active"`
	FinanceRole string `json:"finance_role"`
}

// TenantServiceServer defines the gRPC handler interface for tenant.v1.TenantService.
type TenantServiceServer interface {
	GetTenantConfig(context.Context, *GetTenantConfigRequest) (*TenantConfigResponse, error)
	GetTenantBySlug(context.Context, *GetTenantBySlugRequest) (*TenantConfigResponse, error)
	GetTenantByDomain(context.Context, *GetTenantByDomainRequest) (*TenantConfigResponse, error)
	VerifyMembership(context.Context, *VerifyMembershipRequest) (*VerifyMembershipResponse, error)
}

// Server implements TenantServiceServer backed by TenantUseCase.
type Server struct {
	uc *usecase.TenantUseCase
}

// NewServer creates a gRPC TenantService server.
func NewServer(uc *usecase.TenantUseCase) *Server {
	return &Server{uc: uc}
}

// RegisterTenantServiceServer registers TenantService on a *grpc.Server.
func RegisterTenantServiceServer(s *grpc.Server, srv TenantServiceServer) {
	s.RegisterService(&tenantServiceDesc, srv)
}

func (s *Server) GetTenantConfig(ctx context.Context, req *GetTenantConfigRequest) (*TenantConfigResponse, error) {
	tenantID, err := uuid.Parse(req.TenantID)
	if err != nil || tenantID == uuid.Nil {
		return nil, status.Error(codes.InvalidArgument, "invalid tenant_id")
	}

	cfg, err := s.uc.GetTenantConfig(tenantctx.WithTenantID(ctx, tenantID))
	if err != nil {
		if errors.Is(err, domain.ErrTenantNotFound) {
			return nil, status.Error(codes.NotFound, "tenant config not found")
		}
		return nil, status.Errorf(codes.Internal, "get tenant config: %v", err)
	}

	planCode := cfg.PlanCode
	if planCode == "" {
		planCode = "FREE"
	}
	subStatus := cfg.SubscriptionStatus
	if subStatus == "" {
		subStatus = "ACTIVE"
	}

	return &TenantConfigResponse{
		TenantID:                  cfg.TenantID.String(),
		Slug:                      cfg.Slug,
		Timezone:                  cfg.Timezone,
		ApprovalThreshold:         cfg.ApprovalThreshold,
		PublicTransparencyEnabled: cfg.PublicTransparencyEnabled,
		Status:                    string(cfg.Status),
		PaymentGatewayConfigJSON:  string(cfg.PaymentGatewayConfig),
		PlanCode:                  planCode,
		SubscriptionStatus:        subStatus,
	}, nil
}

func (s *Server) GetTenantBySlug(ctx context.Context, req *GetTenantBySlugRequest) (*TenantConfigResponse, error) {
	cfg, err := s.uc.GetTenantBySlug(ctx, req.Slug)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidSlug) {
			return nil, status.Error(codes.InvalidArgument, "invalid slug")
		}
		if errors.Is(err, domain.ErrTenantNotFound) {
			return nil, status.Error(codes.NotFound, "tenant not found")
		}
		return nil, status.Errorf(codes.Internal, "get tenant by slug: %v", err)
	}
	planCode := cfg.PlanCode
	if planCode == "" {
		planCode = "FREE"
	}
	subStatus := cfg.SubscriptionStatus
	if subStatus == "" {
		subStatus = "ACTIVE"
	}

	return &TenantConfigResponse{
		TenantID:                  cfg.TenantID.String(),
		Slug:                      cfg.Slug,
		Timezone:                  cfg.Timezone,
		ApprovalThreshold:         cfg.ApprovalThreshold,
		PublicTransparencyEnabled: cfg.PublicTransparencyEnabled,
		Status:                    string(cfg.Status),
		PaymentGatewayConfigJSON:  string(cfg.PaymentGatewayConfig),
		PlanCode:                  planCode,
		SubscriptionStatus:        subStatus,
	}, nil
}

func (s *Server) GetTenantByDomain(ctx context.Context, req *GetTenantByDomainRequest) (*TenantConfigResponse, error) {
	cfg, err := s.uc.GetTenantByDomain(ctx, req.Domain)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidCustomDomain) {
			return nil, status.Error(codes.InvalidArgument, "invalid domain")
		}
		if errors.Is(err, domain.ErrDomainNotVerified) || errors.Is(err, domain.ErrTenantNotFound) {
			return nil, status.Error(codes.NotFound, "verified custom domain not found")
		}
		return nil, status.Errorf(codes.Internal, "get tenant by domain: %v", err)
	}
	planCode := cfg.PlanCode
	if planCode == "" {
		planCode = "FREE"
	}
	subStatus := cfg.SubscriptionStatus
	if subStatus == "" {
		subStatus = "ACTIVE"
	}
	return &TenantConfigResponse{
		TenantID:                  cfg.TenantID.String(),
		Slug:                      cfg.Slug,
		Timezone:                  cfg.Timezone,
		ApprovalThreshold:         cfg.ApprovalThreshold,
		PublicTransparencyEnabled: cfg.PublicTransparencyEnabled,
		Status:                    string(cfg.Status),
		PaymentGatewayConfigJSON:  string(cfg.PaymentGatewayConfig),
		PlanCode:                  planCode,
		SubscriptionStatus:        subStatus,
	}, nil
}

func (s *Server) VerifyMembership(ctx context.Context, req *VerifyMembershipRequest) (*VerifyMembershipResponse, error) {
	tenantID, err := uuid.Parse(req.TenantID)
	if err != nil || tenantID == uuid.Nil {
		return nil, status.Error(codes.InvalidArgument, "invalid tenant_id")
	}
	userID, err := uuid.Parse(req.UserID)
	if err != nil || userID == uuid.Nil {
		return nil, status.Error(codes.InvalidArgument, "invalid user_id")
	}

	res, err := s.uc.VerifyMembership(ctx, tenantID, userID)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "verify membership: %v", err)
	}

	return &VerifyMembershipResponse{
		IsMember:    res.IsMember,
		IsActive:    res.IsActive,
		FinanceRole: string(res.FinanceRole),
	}, nil
}

func getTenantConfigHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(GetTenantConfigRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(TenantServiceServer).GetTenantConfig(ctx, in)
	}
	info := &grpc.UnaryServerInfo{
		Server:     srv,
		FullMethod: "/" + ServiceName + "/GetTenantConfig",
	}
	handler := func(ctx context.Context, req any) (any, error) {
		return srv.(TenantServiceServer).GetTenantConfig(ctx, req.(*GetTenantConfigRequest))
	}
	return interceptor(ctx, in, info, handler)
}

func verifyMembershipHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(VerifyMembershipRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(TenantServiceServer).VerifyMembership(ctx, in)
	}
	info := &grpc.UnaryServerInfo{
		Server:     srv,
		FullMethod: "/" + ServiceName + "/VerifyMembership",
	}
	handler := func(ctx context.Context, req any) (any, error) {
		return srv.(TenantServiceServer).VerifyMembership(ctx, req.(*VerifyMembershipRequest))
	}
	return interceptor(ctx, in, info, handler)
}

func getTenantBySlugHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(GetTenantBySlugRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(TenantServiceServer).GetTenantBySlug(ctx, in)
	}
	info := &grpc.UnaryServerInfo{
		Server:     srv,
		FullMethod: "/" + ServiceName + "/GetTenantBySlug",
	}
	handler := func(ctx context.Context, req any) (any, error) {
		return srv.(TenantServiceServer).GetTenantBySlug(ctx, req.(*GetTenantBySlugRequest))
	}
	return interceptor(ctx, in, info, handler)
}

func getTenantByDomainHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(GetTenantByDomainRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(TenantServiceServer).GetTenantByDomain(ctx, in)
	}
	info := &grpc.UnaryServerInfo{
		Server:     srv,
		FullMethod: "/" + ServiceName + "/GetTenantByDomain",
	}
	handler := func(ctx context.Context, req any) (any, error) {
		return srv.(TenantServiceServer).GetTenantByDomain(ctx, req.(*GetTenantByDomainRequest))
	}
	return interceptor(ctx, in, info, handler)
}

var tenantServiceDesc = grpc.ServiceDesc{
	ServiceName: ServiceName,
	HandlerType: (*TenantServiceServer)(nil),
	Methods: []grpc.MethodDesc{
		{MethodName: "GetTenantConfig", Handler: getTenantConfigHandler},
		{MethodName: "GetTenantBySlug", Handler: getTenantBySlugHandler},
		{MethodName: "GetTenantByDomain", Handler: getTenantByDomainHandler},
		{MethodName: "VerifyMembership", Handler: verifyMembershipHandler},
	},
	Streams:  []grpc.StreamDesc{},
	Metadata: "api/proto/tenant/v1/tenant.proto",
}
