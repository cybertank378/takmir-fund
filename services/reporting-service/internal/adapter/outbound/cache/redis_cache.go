package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/masjidfin/backend/services/reporting-service/internal/domain/entity"
)

type TVSummaryCache struct {
	rdb *redis.Client
	ttl time.Duration
}

func NewTVSummaryCache(addr, password string, ttl time.Duration) *TVSummaryCache {
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	rdb := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: password,
	})
	return &TVSummaryCache{rdb: rdb, ttl: ttl}
}

func (c *TVSummaryCache) Close() error {
	if c == nil || c.rdb == nil {
		return nil
	}
	return c.rdb.Close()
}

func keyForTenant(tenantID uuid.UUID) string {
	return fmt.Sprintf("reporting:tv_summary:%s", tenantID.String())
}

func (c *TVSummaryCache) Get(ctx context.Context, tenantID uuid.UUID) (*entity.TVSummary, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}
	raw, err := c.rdb.Get(ctx, keyForTenant(tenantID)).Bytes()
	if err != nil {
		return nil, false
	}
	var out entity.TVSummary
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, false
	}
	return &out, true
}

func (c *TVSummaryCache) Set(ctx context.Context, tenantID uuid.UUID, summary entity.TVSummary) {
	if c == nil || c.rdb == nil {
		return
	}
	raw, err := json.Marshal(summary)
	if err != nil {
		return
	}
	_ = c.rdb.Set(ctx, keyForTenant(tenantID), raw, c.ttl).Err()
}

func (c *TVSummaryCache) Invalidate(ctx context.Context, tenantID uuid.UUID) {
	if c == nil || c.rdb == nil {
		return
	}
	_ = c.rdb.Del(ctx, keyForTenant(tenantID)).Err()
}
