package service

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

type Limiter struct{ redis *redis.Client }

func NewLimiter(rdb *redis.Client) *Limiter { return &Limiter{rdb} }

// Allow counts an attempt and reports whether key is within limit per window.
func (l *Limiter) Allow(ctx context.Context, key string, limit int64, window time.Duration) (bool, error) {
	key = "rate:" + key
	pipe := l.redis.TxPipeline()
	count := pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, window)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, fmt.Errorf("rate limit: %w", err)
	}
	return count.Val() <= limit, nil
}
