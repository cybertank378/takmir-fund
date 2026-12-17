package entity

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
)

// AuditLog mirrors `audit_logs` in audit_db (append-only, immutable via PostgreSQL trigger).
type AuditLog struct {
	ID           uuid.UUID       `json:"id"`
	TenantID     uuid.UUID       `json:"tenant_id"`
	ActorID      *uuid.UUID      `json:"actor_id,omitempty"`
	ActorRole    string          `json:"actor_role"`
	ServiceName  string          `json:"service_name"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resource_type"`
	ResourceID   *uuid.UUID      `json:"resource_id,omitempty"`
	BeforeData   json.RawMessage `json:"before_data,omitempty"`
	AfterData    json.RawMessage `json:"after_data,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
}

// NormalizeIndonesiaPhone converts local phone formats (08xx, +628xx, 628xx) to WhatsApp chatId `628xxx@c.us`.
func NormalizeIndonesiaPhone(raw string) string {
	var digits strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	s := digits.String()
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "0") {
		s = "62" + s[1:]
	} else if !strings.HasPrefix(s, "62") {
		s = "62" + s
	}
	return s + "@c.us"
}

// MaskPhone masks a phone number for safe logging and notification_logs storage (PII protection).
func MaskPhone(raw string) string {
	var digits strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	s := digits.String()
	if len(s) <= 6 {
		return "****"
	}
	return s[:4] + "****" + s[len(s)-3:]
}
