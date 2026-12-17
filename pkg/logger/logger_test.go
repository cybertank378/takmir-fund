package logger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/tenantctx"
)

func TestParseLevel(t *testing.T) {
	tests := []struct {
		input string
		want  slog.Level
	}{
		{input: "debug", want: slog.LevelDebug},
		{input: "DEBUG", want: slog.LevelDebug},
		{input: "info", want: slog.LevelInfo},
		{input: "warn", want: slog.LevelWarn},
		{input: "WARNING", want: slog.LevelWarn},
		{input: "error", want: slog.LevelError},
		{input: "  error  ", want: slog.LevelError},
		{input: "unknown", want: slog.LevelInfo},
		{input: "", want: slog.LevelInfo},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			if got := logger.ParseLevel(tc.input); got != tc.want {
				t.Fatalf("ParseLevel(%q) = %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}

func TestNewJSONFormatAndLevelFilter(t *testing.T) {
	var buf bytes.Buffer
	log := logger.New(&buf, slog.LevelWarn)

	log.Info("should be ignored")
	if buf.Len() != 0 {
		t.Fatalf("expected Info log to be filtered out at Warn level, got: %s", buf.String())
	}

	log.Warn("low balance alert", slog.Int64("balance", 50000))

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("expected valid JSON log output, err = %v, raw = %s", err, buf.String())
	}
	if entry["level"] != "WARN" {
		t.Errorf("level = %v, want WARN", entry["level"])
	}
	if entry["msg"] != "low balance alert" {
		t.Errorf("msg = %v, want 'low balance alert'", entry["msg"])
	}
	if entry["balance"] != float64(50000) {
		t.Errorf("balance = %v, want 50000", entry["balance"])
	}
}

func TestFromContext(t *testing.T) {
	tenantID := uuid.Must(uuid.NewV7())
	userID := uuid.Must(uuid.NewV7())

	tests := []struct {
		name       string
		ctx        context.Context
		wantFields map[string]string
		absentKeys []string
	}{
		{
			name:       "all context fields present",
			ctx:        tenantctx.WithRequestID(tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), tenantID), userID), "req-xyz-789"),
			wantFields: map[string]string{"tenant_id": tenantID.String(), "user_id": userID.String(), "request_id": "req-xyz-789"},
		},
		{
			name:       "only tenant_id present",
			ctx:        tenantctx.WithTenantID(context.Background(), tenantID),
			wantFields: map[string]string{"tenant_id": tenantID.String()},
			absentKeys: []string{"user_id", "request_id"},
		},
		{
			name:       "uuid.Nil and empty request_id are omitted",
			ctx:        tenantctx.WithRequestID(tenantctx.WithUserID(tenantctx.WithTenantID(context.Background(), uuid.Nil), uuid.Nil), ""),
			absentKeys: []string{"tenant_id", "user_id", "request_id"},
		},
		{
			name:       "empty context omits all correlation fields",
			ctx:        context.Background(),
			absentKeys: []string{"tenant_id", "user_id", "request_id"},
		},
		{
			name:       "nil context omits all correlation fields",
			ctx:        nil,
			absentKeys: []string{"tenant_id", "user_id", "request_id"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			base := logger.New(&buf, slog.LevelDebug)

			log := logger.FromContext(tc.ctx, base)
			log.Info("journal posted")

			var entry map[string]any
			if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
				t.Fatalf("failed to parse JSON log: %v (raw: %s)", err, buf.String())
			}

			for k, want := range tc.wantFields {
				if got, ok := entry[k]; !ok || got != want {
					t.Errorf("field %q = %v (present=%v), want %q", k, got, ok, want)
				}
			}
			for _, k := range tc.absentKeys {
				if got, ok := entry[k]; ok {
					t.Errorf("expected field %q to be absent, got %v", k, got)
				}
			}
		})
	}
}

func TestFromContextNilBaseUsesDefault(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })

	slog.SetDefault(logger.New(&buf, slog.LevelInfo))

	ctx := tenantctx.WithRequestID(context.Background(), "req-default-1")
	log := logger.FromContext(ctx, nil)
	log.Info("fallback check")

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("failed to parse JSON log: %v", err)
	}
	if entry["request_id"] != "req-default-1" {
		t.Errorf("request_id = %v, want req-default-1", entry["request_id"])
	}
}

func TestFromContextExtractsTraceAndSpanID(t *testing.T) {
	var buf bytes.Buffer
	base := logger.New(&buf, slog.LevelInfo)

	traceID, err := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	if err != nil {
		t.Fatalf("TraceIDFromHex: %v", err)
	}
	spanID, err := trace.SpanIDFromHex("00f067aa0ba902b7")
	if err != nil {
		t.Fatalf("SpanIDFromHex: %v", err)
	}
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     spanID,
		TraceFlags: trace.FlagsSampled,
	})
	ctx := trace.ContextWithSpanContext(context.Background(), sc)

	logger.FromContext(ctx, base).Info("traced event")

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("parse JSON log: %v", err)
	}
	if entry["trace_id"] != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Errorf("trace_id = %v, want 4bf92f3577b34da6a3ce929d0e0e4736", entry["trace_id"])
	}
	if entry["span_id"] != "00f067aa0ba902b7" {
		t.Errorf("span_id = %v, want 00f067aa0ba902b7", entry["span_id"])
	}
}

func TestPIIMaskingInJSONLogs(t *testing.T) {
	var buf bytes.Buffer
	log := logger.New(&buf, slog.LevelInfo)

	log.Info("donor checkout",
		slog.String("donor_email", "jamaah@masjid.id"),
		slog.String("phone", "+6281234567890"),
		slog.String("password", "SuperSecret123!"),
		slog.String("access_token", "eyJhbGciOiJFZERTQSJ9.secret"),
		slog.String("campaign", "Renovasi Masjid"),
	)

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("parse JSON log: %v", err)
	}
	if entry["donor_email"] != "j***@masjid.id" {
		t.Errorf("donor_email = %v, want j***@masjid.id", entry["donor_email"])
	}
	if entry["phone"] != "+62812****7890" {
		t.Errorf("phone = %v, want +62812****7890", entry["phone"])
	}
	if entry["password"] != "***MASKED***" {
		t.Errorf("password = %v, want ***MASKED***", entry["password"])
	}
	if entry["access_token"] != "***MASKED***" {
		t.Errorf("access_token = %v, want ***MASKED***", entry["access_token"])
	}
	if entry["campaign"] != "Renovasi Masjid" {
		t.Errorf("campaign = %v, want Renovasi Masjid", entry["campaign"])
	}

	// Edge cases for MaskEmail, MaskPhone, MaskSensitiveAttr, and New(nil, ...)
	if got := logger.MaskEmail(""); got != "" {
		t.Errorf("MaskEmail empty = %q", got)
	}
	if got := logger.MaskEmail("invalid-email"); got != "***MASKED***" {
		t.Errorf("MaskEmail invalid = %q", got)
	}
	if got := logger.MaskPhone(""); got != "" {
		t.Errorf("MaskPhone empty = %q", got)
	}
	if got := logger.MaskPhone("12345"); got != "***MASKED***" {
		t.Errorf("MaskPhone short = %q", got)
	}
	if got := logger.MaskPhone("08123456"); got != "08****56" {
		t.Errorf("MaskPhone medium = %q", got)
	}
	if got := logger.MaskPhone("081234567890"); got != "08123****7890" {
		t.Errorf("MaskPhone local = %q", got)
	}
	if a := logger.MaskSensitiveAttr(nil, slog.String("", "x")); a.Value.String() != "x" {
		t.Errorf("empty key attr = %v", a)
	}
	if logger.New(nil, slog.LevelInfo) == nil {
		t.Fatal("New(nil, ...) returned nil")
	}
}
