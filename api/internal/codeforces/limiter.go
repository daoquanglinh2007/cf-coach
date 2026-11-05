package codeforces

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	rateLimitKey      = "cf:rl"
	rateLimitInterval = 2100 * time.Millisecond
	rateLimitPoll     = 100 * time.Millisecond
)

type RedisLimiter struct {
	rdb *redis.Client
	key string
}

func NewRedisLimiter(rdb *redis.Client) *RedisLimiter {
	return &RedisLimiter{
		rdb: rdb,
		key: rateLimitKey,
	}
}

func (l *RedisLimiter) Wait(ctx context.Context) error {
	for {
		ok, err := l.rdb.SetNX(ctx, l.key, "1", rateLimitInterval).Result()
		if err != nil {
			return fmt.Errorf("redis rate limit: %w", err)
		}
		if ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(rateLimitPoll):
		}
	}
}
