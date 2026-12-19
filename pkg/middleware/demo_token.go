package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// DemoTokenPrefix marks stateless HMAC-SHA256 signed demo session tokens.
	DemoTokenPrefix = "demo_v1."
	// MinDemoSecretLen enforces at least 32 characters for DEMO_SESSION_SECRET.
	MinDemoSecretLen = 32
	// DefaultDemoSessionTTL is the default validity window for demo sessions.
	DefaultDemoSessionTTL = 2 * time.Hour
)

// ErrInvalidDemoSecret indicates DEMO_SESSION_SECRET is missing or shorter than 32 characters.
var ErrInvalidDemoSecret = errors.New("middleware: DEMO_SESSION_SECRET must be at least 32 characters")

type demoTokenClaims struct {
	Actor       Actor  `json:"actor"`
	FinanceRole string `json:"finance_role,omitempty"`
	IssuedAt    int64  `json:"iat"`
	ExpiresAt   int64  `json:"exp"`
}

// SignDemoToken generates a signed stateless demo token in the format:
// demo_v1.<base64url_json>.<base64url_hmac_sha256>.
// Returns the signed token string and its Unix expiration timestamp (exp).
func SignDemoToken(secret string, actor Actor, financeRole string, ttl time.Duration) (string, int64, error) {
	if len(secret) < MinDemoSecretLen {
		return "", 0, ErrInvalidDemoSecret
	}
	actor.normalize()
	if actor.ID == uuid.Nil {
		return "", 0, errors.New("middleware: demo actor id is required")
	}
	if ttl <= 0 {
		ttl = DefaultDemoSessionTTL
	}

	now := time.Now().UTC()
	exp := now.Add(ttl).Unix()
	claims := demoTokenClaims{
		Actor:       actor,
		FinanceRole: financeRole,
		IssuedAt:    now.Unix(),
		ExpiresAt:   exp,
	}

	payloadJSON, err := json.Marshal(claims)
	if err != nil {
		return "", 0, fmt.Errorf("middleware: marshal demo token claims: %w", err)
	}

	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadJSON)
	signingInput := DemoTokenPrefix + payloadB64
	mac := computeDemoHMAC(secret, signingInput)
	sigB64 := base64.RawURLEncoding.EncodeToString(mac)

	return signingInput + "." + sigB64, exp, nil
}

// VerifyDemoToken validates a `demo_v1.<payload>.<sig>` token using constant-time HMAC-SHA256
// comparison and checks expiration. Returns the decoded Actor and optional financeRole.
func VerifyDemoToken(secret, rawToken string) (*Actor, string, error) {
	if len(secret) < MinDemoSecretLen {
		return nil, "", ErrUnauthenticated
	}
	if !strings.HasPrefix(rawToken, DemoTokenPrefix) {
		return nil, "", ErrUnauthenticated
	}

	parts := strings.Split(rawToken, ".")
	if len(parts) != 3 || parts[0] != "demo_v1" || parts[1] == "" || parts[2] == "" {
		return nil, "", ErrUnauthenticated
	}

	providedSig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, "", ErrUnauthenticated
	}

	signingInput := parts[0] + "." + parts[1]
	expectedSig := computeDemoHMAC(secret, signingInput)
	if !hmac.Equal(providedSig, expectedSig) {
		return nil, "", ErrUnauthenticated
	}

	payloadJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, "", ErrUnauthenticated
	}

	var claims demoTokenClaims
	if err := json.Unmarshal(payloadJSON, &claims); err != nil {
		return nil, "", ErrUnauthenticated
	}
	claims.Actor.normalize()
	if claims.Actor.ID == uuid.Nil {
		return nil, "", ErrUnauthenticated
	}
	if claims.ExpiresAt <= time.Now().UTC().Unix() {
		return nil, "", ErrUnauthenticated
	}

	return &claims.Actor, claims.FinanceRole, nil
}

func computeDemoHMAC(secret, data string) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	_, _ = h.Write([]byte(data))
	return h.Sum(nil)
}
