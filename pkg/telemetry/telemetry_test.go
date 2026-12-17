package telemetry_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/masjidfin/backend/pkg/telemetry"
)

func TestInitTracerHTTPAndNATSTracePropagation(t *testing.T) {
	shutdown, err := telemetry.InitTracer(context.Background(), "test-service", "1.0.0")
	if err != nil {
		t.Fatalf("InitTracer failed: %v", err)
	}
	defer func() { _ = shutdown(context.Background()) }()

	var capturedTraceID, capturedSpanID string
	var natsHdr nats.Header

	h := telemetry.HTTPMetricsMiddleware("test-service")(
		telemetry.HTTPMiddleware("test-service")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var ok bool
			capturedTraceID, ok = telemetry.TraceIDFromContext(r.Context())
			if !ok {
				t.Error("expected valid trace ID in HTTP context")
			}
			capturedSpanID, ok = telemetry.SpanIDFromContext(r.Context())
			if !ok {
				t.Error("expected valid span ID in HTTP context")
			}
			natsHdr = telemetry.InjectNATSHeaders(r.Context(), nil)
			w.WriteHeader(http.StatusCreated)
		})),
	)

	id := uuid.Must(uuid.NewV7()).String()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ledger/journals/"+id+"/approve", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.Code)
	}
	if rec.Header().Get("X-Trace-ID") != capturedTraceID || capturedTraceID == "" {
		t.Fatalf("X-Trace-ID header = %q, captured = %q", rec.Header().Get("X-Trace-ID"), capturedTraceID)
	}
	if capturedSpanID == "" {
		t.Fatal("expected non-empty span ID")
	}

	// Verify NATS header propagation preserves the same trace ID.
	extractedCtx := telemetry.ExtractNATSHeaders(context.Background(), natsHdr)
	natsTraceID, ok := telemetry.TraceIDFromContext(extractedCtx)
	if !ok || natsTraceID != capturedTraceID {
		t.Fatalf("NATS extracted trace_id = %q (ok=%v), want %q", natsTraceID, ok, capturedTraceID)
	}

	// Verify Prometheus /metrics endpoint exposes our 3 required metrics with normalized path.
	telemetry.SetOutboxPendingEvents("test-service", 7)
	mReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	mRec := httptest.NewRecorder()
	telemetry.MetricsHandler().ServeHTTP(mRec, mReq)

	body := mRec.Body.String()
	for _, want := range []string{
		"http_requests_total",
		"http_request_duration_seconds",
		`outbox_pending_events{service="test-service"} 7`,
		"/api/v1/ledger/journals/:id/approve",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("expected /metrics output to contain %q", want)
		}
	}
}

func TestGRPCInterceptorTracePropagation(t *testing.T) {
	shutdown, err := telemetry.InitTracer(context.Background(), "grpc-test", "1.0.0")
	if err != nil {
		t.Fatalf("InitTracer failed: %v", err)
	}
	defer func() { _ = shutdown(context.Background()) }()

	clientInt := telemetry.GRPCUnaryClientInterceptor("grpc-client")
	serverInt := telemetry.GRPCUnaryServerInterceptor("grpc-server")

	var clientTraceID, serverTraceID string
	err = clientInt(context.Background(), "/tenant.v1.TenantService/GetTenantConfig", nil, nil, nil,
		func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, opts ...grpc.CallOption) error {
			clientTraceID, _ = telemetry.TraceIDFromContext(ctx)
			md, _ := metadata.FromOutgoingContext(ctx)
			inCtx := metadata.NewIncomingContext(context.Background(), md)

			_, srvErr := serverInt(inCtx, req, &grpc.UnaryServerInfo{FullMethod: method}, func(sCtx context.Context, _ any) (any, error) {
				serverTraceID, _ = telemetry.TraceIDFromContext(sCtx)
				return "ok", nil
			})
			return srvErr
		},
	)
	if err != nil {
		t.Fatalf("gRPC interceptor chain failed: %v", err)
	}
	if clientTraceID == "" || clientTraceID != serverTraceID {
		t.Fatalf("gRPC trace mismatch: client=%q server=%q", clientTraceID, serverTraceID)
	}
}

func TestHealthzAndReadyzHandlers(t *testing.T) {
	// Liveness probe (/healthz)
	rec := httptest.NewRecorder()
	telemetry.HealthzHandler("ledger-service").ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"alive"`) {
		t.Fatalf("healthz = %d %s", rec.Code, rec.Body.String())
	}

	// Readiness probe (/readyz) — healthy
	recOK := httptest.NewRecorder()
	telemetry.ReadyzHandler("ledger-service",
		telemetry.ReadinessCheck{Name: "postgres", Check: func(context.Context) error { return nil }},
		telemetry.ReadinessCheck{Name: "nats", Check: func(context.Context) error { return nil }},
	).ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if recOK.Code != http.StatusOK || !strings.Contains(recOK.Body.String(), `"ready"`) {
		t.Fatalf("readyz ok = %d %s", recOK.Code, recOK.Body.String())
	}

	// Readiness probe (/readyz) — degraded dependency returns 503
	recFail := httptest.NewRecorder()
	telemetry.ReadyzHandler("ledger-service",
		telemetry.ReadinessCheck{Name: "postgres", Check: func(context.Context) error { return nil }},
		telemetry.ReadinessCheck{Name: "redis", Check: func(context.Context) error { return errors.New("connection refused") }},
	).ServeHTTP(recFail, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if recFail.Code != http.StatusServiceUnavailable || !strings.Contains(recFail.Body.String(), `"not_ready"`) {
		t.Fatalf("readyz fail = %d %s", recFail.Code, recFail.Body.String())
	}
}
