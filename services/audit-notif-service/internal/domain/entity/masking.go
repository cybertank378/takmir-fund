package entity

import (
	"bytes"
	"encoding/json"
	"strings"
)

const MaskedValue = "***MASKED***"

// MaskEmail partially masks an email address (e.g. "j***@gmail.com").
func MaskEmail(raw string) string {
	s := strings.TrimSpace(raw)
	at := strings.Index(s, "@")
	if at <= 0 {
		return MaskedValue
	}
	return s[:1] + "***" + s[at:]
}

// MaskJSONPayload recursively scans a JSON object/array and masks sensitive PII fields
// (full mask for password/pin/credit_card/token/ktp_number, partial mask for email & phone).
// Uses json.Decoder.UseNumber() so int64 Rupiah amounts never lose precision via float64.
func MaskJSONPayload(raw json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return raw // preserve non-JSON bytes without crashing
	}

	masked := maskNode(parsed)
	out, err := json.Marshal(masked)
	if err != nil {
		return raw
	}
	return out
}

func maskNode(v any) any {
	switch node := v.(type) {
	case map[string]any:
		res := make(map[string]any, len(node))
		for k, val := range node {
			res[k] = maskField(k, val)
		}
		return res
	case []any:
		res := make([]any, len(node))
		for i, item := range node {
			res[i] = maskNode(item)
		}
		return res
	default:
		return v
	}
}

func maskField(key string, val any) any {
	k := strings.ToLower(strings.TrimSpace(key))

	if isFullMaskKey(k) {
		return MaskedValue
	}

	if s, ok := val.(string); ok {
		if strings.Contains(k, "email") {
			return MaskEmail(s)
		}
		if strings.Contains(k, "phone") || k == "no_hp" || k == "whatsapp" {
			return maskPhonePreservePrefix(s)
		}
		return s
	}

	return maskNode(val)
}

func isFullMaskKey(k string) bool {
	sensitiveTokens := []string{
		"password",
		"pin",
		"credit_card",
		"token",
		"ktp_number",
		"ktp",
		"secret",
		"api_key",
	}
	for _, tok := range sensitiveTokens {
		if k == tok || strings.Contains(k, tok) {
			return true
		}
	}
	return false
}

func maskPhonePreservePrefix(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	hasPlus := strings.HasPrefix(trimmed, "+")
	masked := MaskPhone(trimmed)
	if hasPlus && masked != "****" {
		return "+" + masked
	}
	return masked
}
