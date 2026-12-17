package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// RateLimiter enforces per-IP request quotas using Redis (with automatic in-memory fallback).
type RateLimiter struct {
	rdb *redis.Client
	mu  sync.Mutex
	mem map[string]memBucket
}

type memBucket struct {
	count   int64
	resetAt time.Time
}

func NewRateLimiter(redisAddr, redisPassword string) *RateLimiter {
	var rdb *redis.Client
	if redisAddr != "" {
		rdb = redis.NewClient(&redis.Options{
			Addr:        redisAddr,
			Password:    redisPassword,
			DialTimeout: 500 * time.Millisecond,
		})
	}
	return &RateLimiter{
		rdb: rdb,
		mem: make(map[string]memBucket),
	}
}

func (rl *RateLimiter) Close() error {
	if rl == nil || rl.rdb == nil {
		return nil
	}
	return rl.rdb.Close()
}

// Allow increments the counter for key within window and returns true if count <= limit.
func (rl *RateLimiter) Allow(ctx context.Context, key string, limit int64, window time.Duration) bool {
	if rl.rdb != nil {
		n, err := rl.rdb.Incr(ctx, key).Result()
		if err == nil {
			if n == 1 {
				_ = rl.rdb.Expire(ctx, key, window).Err()
			}
			return n <= limit
		}
	}

	// Fallback to in-memory counter if Redis is unavailable.
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()
	b, ok := rl.mem[key]
	if !ok || now.After(b.resetAt) {
		rl.mem[key] = memBucket{count: 1, resetAt: now.Add(window)}
		return true
	}
	b.count++
	rl.mem[key] = b
	return b.count <= limit
}

// Middleware enforces limit requests per window per client IP on the given bucketName.
func (rl *RateLimiter) Middleware(bucketName string, limit int64, window time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := clientIP(r)
			key := fmt.Sprintf("gw:rl:%s:%s", bucketName, ip)
			if !rl.Allow(r.Context(), key, limit, window) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"success": false,
					"error": map[string]any{
						"code":    "RATE_LIMIT_EXCEEDED",
						"message": "Terlalu banyak permintaan. Silakan coba lagi beberapa saat.",
					},
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func clientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if idx := strings.Index(xff, ","); idx > 0 {
			return strings.TrimSpace(xff[:idx])
		}
		return xff
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
