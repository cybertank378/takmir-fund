package grpc

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/status"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/usecase"
)

const (
	ServiceName   = "ledger.v1.LedgerService"
	JSONCodecName = "json"
)

func init() {
	if encoding.GetCodec(JSONCodecName) == nil {
		encoding.RegisterCodec(jsonCodec{})
	}
}

type jsonCodec struct{}

func (jsonCodec) Name() string               { return JSONCodecName }
func (jsonCodec) Marshal(v any) ([]byte, error) { return json.Marshal(v) }
func (jsonCodec) Unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

type GetFundSummaryRequest struct {
	TenantID string `json:"tenant_id"`
	AsOfDate string `json:"as_of_date,omitempty"`
}

type FundSummaryItem struct {
	FundID          string `json:"fund_id"`
	Code            string `json:"code"`
	Name            string `json:"name"`
	RestrictionType string `json:"restriction_type"`
	TotalInflow     int64  `json:"total_inflow"`
	TotalOutflow    int64  `json:"total_outflow"`
	Balance         int64  `json:"balance"`
}

type GetFundSummaryResponse struct {
	Funds []FundSummaryItem `json:"funds"`
}

type LedgerServiceServer interface {
	GetFundSummary(context.Context, *GetFundSummaryRequest) (*GetFundSummaryResponse, error)
}

type Server struct {
	uc *usecase.LedgerUseCase
}

func NewServer(uc *usecase.LedgerUseCase) *Server {
	return &Server{uc: uc}
}

func RegisterLedgerServiceServer(s *grpc.Server, srv LedgerServiceServer) {
	s.RegisterService(&ledgerServiceDesc, srv)
}

func (s *Server) GetFundSummary(ctx context.Context, req *GetFundSummaryRequest) (*GetFundSummaryResponse, error) {
	tenantID, err := uuid.Parse(req.TenantID)
	if err != nil || tenantID == uuid.Nil {
		return nil, status.Error(codes.InvalidArgument, "invalid tenant_id")
	}

	var asOf *time.Time
	if req.AsOfDate != "" {
		parsed, err := time.Parse("2006-01-02", req.AsOfDate)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid as_of_date (expected YYYY-MM-DD)")
		}
		asOf = &parsed
	}

	items, err := s.uc.GetFundSummary(tenantctx.WithTenantID(ctx, tenantID), asOf)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "get fund summary: %v", err)
	}

	resp := &GetFundSummaryResponse{Funds: make([]FundSummaryItem, 0, len(items))}
	for _, it := range items {
		resp.Funds = append(resp.Funds, FundSummaryItem{
			FundID:          it.FundID.String(),
			Code:            it.Code,
			Name:            it.Name,
			RestrictionType: string(it.RestrictionType),
			TotalInflow:     it.TotalInflow,
			TotalOutflow:    it.TotalOutflow,
			Balance:         it.Balance,
		})
	}
	return resp, nil
}

func getFundSummaryHandler(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
	in := new(GetFundSummaryRequest)
	if err := dec(in); err != nil {
		return nil, err
	}
	if interceptor == nil {
		return srv.(LedgerServiceServer).GetFundSummary(ctx, in)
	}
	info := &grpc.UnaryServerInfo{
		Server:     srv,
		FullMethod: "/" + ServiceName + "/GetFundSummary",
	}
	handler := func(ctx context.Context, req any) (any, error) {
		return srv.(LedgerServiceServer).GetFundSummary(ctx, req.(*GetFundSummaryRequest))
	}
	return interceptor(ctx, in, info, handler)
}

var ledgerServiceDesc = grpc.ServiceDesc{
	ServiceName: ServiceName,
	HandlerType: (*LedgerServiceServer)(nil),
	Methods: []grpc.MethodDesc{
		{MethodName: "GetFundSummary", Handler: getFundSummaryHandler},
	},
	Streams:  []grpc.StreamDesc{},
	Metadata: "api/proto/ledger/v1/ledger.proto",
}
