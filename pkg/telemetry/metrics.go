package telemetry

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	// HTTPRequestsTotal counts total HTTP requests partitioned by service, method, path, and status code.
	HTTPRequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total number of HTTP requests processed by MasjidFin services.",
		},
		[]string{"service", "method", "path", "status"},
	)

	// HTTPRequestDurationSeconds observes HTTP request latency for P95/P99 SLO tracking.
	HTTPRequestDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request duration in seconds for P95/P99 latency tracking.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
		},
		[]string{"service", "method", "path", "status"},
	)

	// OutboxPendingEvents tracks the current number of unpublished outbox events per service.
	OutboxPendingEvents = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "outbox_pending_events",
			Help: "Number of pending unpublished events in the transactional outbox table.",
		},
		[]string{"service"},
	)
)

// MetricsHandler returns the Prometheus HTTP handler to mount at /metrics.
func MetricsHandler() http.Handler {
	return promhttp.Handler()
}

// SetOutboxPendingEvents updates the outbox_pending_events gauge for the given service.
func SetOutboxPendingEvents(service string, count float64) {
	if service == "" {
		service = "unknown"
	}
	OutboxPendingEvents.WithLabelValues(service).Set(count)
}

// HTTPMetricsMiddleware records http_requests_total and http_request_duration_seconds
// for every HTTP request, normalizing UUID path segments to bound label cardinality.
func HTTPMetricsMiddleware(serviceName string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/metrics" {
				next.ServeHTTP(w, r)
				return
			}
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, statusCode: http.StatusOK}
			next.ServeHTTP(rec, r)

			duration := time.Since(start).Seconds()
			path := normalizeMetricPath(r.URL.Path)
			statusStr := strconv.Itoa(rec.statusCode)

			HTTPRequestsTotal.WithLabelValues(serviceName, r.Method, path, statusStr).Inc()
			HTTPRequestDurationSeconds.WithLabelValues(serviceName, r.Method, path, statusStr).Observe(duration)
		})
	}
}

type statusRecorder struct {
	http.ResponseWriter
	statusCode int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.statusCode = code
	r.ResponseWriter.WriteHeader(code)
}

// normalizeMetricPath replaces UUID path segments with ":id" to prevent unbounded Prometheus cardinality.
func normalizeMetricPath(p string) string {
	if p == "" || p == "/" {
		return "/"
	}
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		if len(seg) == 36 {
			if _, err := uuid.Parse(seg); err == nil {
				parts[i] = ":id"
			}
		}
	}
	return strings.Join(parts, "/")
}
