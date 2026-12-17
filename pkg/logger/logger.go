package logger

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"go.opentelemetry.io/otel/trace"
)

const maskedValue = "***MASKED***"

// New creates a structured JSON slog.Logger writing to w at the given minimum level,
// with automatic PII masking for sensitive attributes (phone, email, password, token, etc.).
// If w is nil, it defaults to os.Stdout.
func New(w io.Writer, level slog.Level) *slog.Logger {
	if w == nil {
		w = os.Stdout
	}
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: MaskSensitiveAttr,
	})
	return slog.New(handler)
}

// MaskSensitiveAttr is a slog.HandlerOptions ReplaceAttr function that prevents PII
// and credentials (phone, email, password, token, secret, api_key, pin, ktp_number)
// from ever appearing in plaintext inside JSON application logs.
func MaskSensitiveAttr(_ []string, a slog.Attr) slog.Attr {
	key := strings.ToLower(strings.TrimSpace(a.Key))
	if key == "" {
		return a
	}

	switch {
	case isHardSecretKey(key):
		return slog.String(a.Key, maskedValue)
	case strings.Contains(key, "email"):
		return slog.String(a.Key, MaskEmail(a.Value.String()))
	case strings.Contains(key, "phone") || strings.Contains(key, "whatsapp") || key == "hp" || key == "no_hp":
		return slog.String(a.Key, MaskPhone(a.Value.String()))
	default:
		return a
	}
}

func isHardSecretKey(key string) bool {
	for _, needle := range []string{
		"password", "passwd", "secret", "token", "api_key", "apikey",
		"authorization", "cookie", "pin", "ktp", "credit_card", "card_number",
	} {
		if strings.Contains(key, needle) {
			return true
		}
	}
	return false
}

// MaskEmail partially masks an email address (e.g. "j***@gmail.com").
func MaskEmail(email string) string {
	email = strings.TrimSpace(email)
	if email == "" {
		return ""
	}
	parts := strings.SplitN(email, "@", 2)
	if len(parts) != 2 || parts[0] == "" {
		return maskedValue
	}
	return parts[0][:1] + "***@" + parts[1]
}

// MaskPhone partially masks a phone number keeping prefix and last 4 digits (e.g. "+62812****7890").
func MaskPhone(phone string) string {
	phone = strings.TrimSpace(phone)
	if phone == "" {
		return ""
	}
	if len(phone) <= 6 {
		return maskedValue
	}
	prefixLen := 5
	if strings.HasPrefix(phone, "+") {
		prefixLen = 6
	}
	if prefixLen+4 >= len(phone) {
		return phone[:2] + "****" + phone[len(phone)-2:]
	}
	return phone[:prefixLen] + "****" + phone[len(phone)-4:]
}

// ParseLevel converts a string log level (debug, info, warn, error) into slog.Level.
// Unrecognized values default to slog.LevelInfo.
func ParseLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// FromContext returns a child logger derived from base with tenant_id, user_id,
// request_id, trace_id, and span_id attached whenever present in ctx.
// If base is nil, slog.Default() is used.
func FromContext(ctx context.Context, base *slog.Logger) *slog.Logger {
	if base == nil {
		base = slog.Default()
	}
	if ctx == nil {
		return base
	}

	attrs := make([]any, 0, 10)
	if tenantID, ok := tenantctx.TenantID(ctx); ok {
		attrs = append(attrs, slog.String("tenant_id", tenantID.String()))
	}
	if userID, ok := tenantctx.UserID(ctx); ok {
		attrs = append(attrs, slog.String("user_id", userID.String()))
	}
	if reqID, ok := tenantctx.RequestID(ctx); ok {
		attrs = append(attrs, slog.String("request_id", reqID))
	}
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		attrs = append(attrs,
			slog.String("trace_id", sc.TraceID().String()),
			slog.String("span_id", sc.SpanID().String()),
		)
	}

	if len(attrs) == 0 {
		return base
	}
	return base.With(attrs...)
}
