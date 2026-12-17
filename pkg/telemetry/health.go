package telemetry

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"
)

// ReadinessCheck represents a single dependency health check (PostgreSQL, Redis, NATS, etc.).
type ReadinessCheck struct {
	Name  string
	Check func(ctx context.Context) error
}

// HealthzHandler returns a standard Kubernetes liveness probe handler (GET /healthz).
func HealthzHandler(serviceName string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  "alive",
			"service": serviceName,
		})
	}
}

// ReadyzHandler returns a standard Kubernetes readiness probe handler (GET /readyz)
// that verifies all registered dependency checks (PostgreSQL, Redis, NATS) within 2 seconds.
func ReadyzHandler(serviceName string, checks ...ReadinessCheck) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		results := make(map[string]string, len(checks))
		allOK := true
		for _, c := range checks {
			if c.Check == nil {
				continue
			}
			if err := c.Check(ctx); err != nil {
				results[c.Name] = "unhealthy: " + err.Error()
				allOK = false
			} else {
				results[c.Name] = "ok"
			}
		}

		statusCode := http.StatusOK
		statusText := "ready"
		if !allOK {
			statusCode = http.StatusServiceUnavailable
			statusText = "not_ready"
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(statusCode)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  statusText,
			"service": serviceName,
			"checks":  results,
		})
	}
}

// TCPReadinessCheck creates a ReadinessCheck that verifies TCP connectivity to host:port
// (useful for Redis, NATS, or internal gRPC endpoints).
func TCPReadinessCheck(name, addr string) ReadinessCheck {
	cleaned := strings.TrimSpace(addr)
	cleaned = strings.TrimPrefix(cleaned, "nats://")
	cleaned = strings.TrimPrefix(cleaned, "http://")
	cleaned = strings.TrimPrefix(cleaned, "https://")
	return ReadinessCheck{
		Name: name,
		Check: func(ctx context.Context) error {
			if cleaned == "" {
				return nil
			}
			var d net.Dialer
			conn, err := d.DialContext(ctx, "tcp", cleaned)
			if err != nil {
				return err
			}
			return conn.Close()
		},
	}
}
