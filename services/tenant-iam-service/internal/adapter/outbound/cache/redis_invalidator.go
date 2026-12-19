package cache

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"
)

// RedisSlugInvalidator invalidates cached tenant slug entries in Redis (used by api-gateway)
// and publishes an invalidation event on `masjidfin:tenant:invalidated` when tenant status changes.
type RedisSlugInvalidator struct {
	addr     string
	password string
}

// NewRedisSlugInvalidator constructs a lightweight Redis RESP invalidator (zero external deps).
func NewRedisSlugInvalidator(addr, password string) *RedisSlugInvalidator {
	return &RedisSlugInvalidator{
		addr:     strings.TrimSpace(addr),
		password: password,
	}
}

// InvalidateSlug removes `tenant:slug:<slug>` from Redis and publishes `<slug>` to `masjidfin:tenant:invalidated`.
func (r *RedisSlugInvalidator) InvalidateSlug(ctx context.Context, slug string) error {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if r == nil || r.addr == "" || slug == "" {
		return nil
	}

	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", r.addr)
	if err != nil {
		return fmt.Errorf("redis dial %s: %w", r.addr, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))

	var b strings.Builder
	if r.password != "" {
		writeRESP(&b, "AUTH", r.password)
	}
	writeRESP(&b, "DEL", "tenant:slug:"+slug)
	writeRESP(&b, "PUBLISH", "masjidfin:tenant:invalidated", slug)

	if _, err := conn.Write([]byte(b.String())); err != nil {
		return fmt.Errorf("redis write: %w", err)
	}
	buf := make([]byte, 256)
	_, _ = conn.Read(buf)
	return nil
}

// InvalidateDomain removes `tenant:domain:<domain>` from Redis and publishes `domain:<domain>` to `masjidfin:tenant:invalidated`.
func (r *RedisSlugInvalidator) InvalidateDomain(ctx context.Context, customDomain string) error {
	customDomain = strings.ToLower(strings.TrimSpace(customDomain))
	if r == nil || r.addr == "" || customDomain == "" {
		return nil
	}

	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", r.addr)
	if err != nil {
		return fmt.Errorf("redis dial %s: %w", r.addr, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))

	var b strings.Builder
	if r.password != "" {
		writeRESP(&b, "AUTH", r.password)
	}
	writeRESP(&b, "DEL", "tenant:domain:"+customDomain)
	writeRESP(&b, "PUBLISH", "masjidfin:tenant:invalidated", "domain:"+customDomain)

	if _, err := conn.Write([]byte(b.String())); err != nil {
		return fmt.Errorf("redis write: %w", err)
	}
	buf := make([]byte, 256)
	_, _ = conn.Read(buf)
	return nil
}

func writeRESP(b *strings.Builder, args ...string) {
	fmt.Fprintf(b, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(b, "$%d\r\n%s\r\n", len(a), a)
	}
}
