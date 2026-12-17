package entity_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/masjidfin/backend/services/audit-notif-service/internal/domain/entity"
)

func TestMaskJSONPayloadRecursive(t *testing.T) {
	input := json.RawMessage(`{
		"user": {
			"name": "Budi Santoso",
			"email": "john.doe@gmail.com",
			"phone_number": "+6281234567890",
			"password": "SuperSecretPassword123!",
			"pin": "123456",
			"ktp_number": "3671011234560001"
		},
		"payment": {
			"amount": 9007199254740993,
			"credit_card": "4111-1111-1111-1234",
			"access_token": "eyJhbGciOiJFZERTQSJ9.abc"
		},
		"items": [
			{"donor_email": "siti@masjid.id", "donor_phone": "081298765432"}
		]
	}`)

	masked := entity.MaskJSONPayload(input)
	rawStr := string(masked)

	// Sensitive values MUST NOT appear anywhere in output.
	forbidden := []string{
		"SuperSecretPassword123!",
		"123456",
		"3671011234560001",
		"4111-1111-1111-1234",
		"eyJhbGciOiJFZERTQSJ9.abc",
		"john.doe@gmail.com",
		"siti@masjid.id",
		"6281234567890",
		"081298765432",
	}
	for _, secret := range forbidden {
		if strings.Contains(rawStr, secret) {
			t.Fatalf("PII leak: found %q in masked output: %s", secret, rawStr)
		}
	}

	// Verify exact structure & int64 preservation.
	var out map[string]any
	dec := json.NewDecoder(strings.NewReader(rawStr))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("decode masked output: %v", err)
	}

	user := out["user"].(map[string]any)
	if user["name"] != "Budi Santoso" {
		t.Errorf("non-PII name altered: %v", user["name"])
	}
	if user["password"] != entity.MaskedValue || user["pin"] != entity.MaskedValue || user["ktp_number"] != entity.MaskedValue {
		t.Errorf("expected ***MASKED*** on password/pin/ktp_number: %+v", user)
	}
	if user["email"] != "j***@gmail.com" {
		t.Errorf("email = %v, want j***@gmail.com", user["email"])
	}
	if user["phone_number"] != "+6281****890" {
		t.Errorf("phone_number = %v, want +6281****890", user["phone_number"])
	}

	payment := out["payment"].(map[string]any)
	if payment["amount"].(json.Number).String() != "9007199254740993" {
		t.Errorf("int64 precision lost on amount: %v", payment["amount"])
	}
	if payment["credit_card"] != entity.MaskedValue || payment["access_token"] != entity.MaskedValue {
		t.Errorf("expected ***MASKED*** on credit_card/access_token: %+v", payment)
	}
}
