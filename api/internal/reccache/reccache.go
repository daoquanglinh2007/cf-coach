// Package reccache names the Redis keys of cached recommendation lists and
// deletes them. The API writes them; the worker clears them after a sync.
package reccache

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const TTL = 10 * time.Minute

// Key is rec:{handle}:{count}:{tags}. tags must be sorted and unique, so the
// same question always gets the same key.
func Key(handle string, count int, tags []string) string {
	return fmt.Sprintf("rec:%s:%d:%s", handle, count, strings.Join(tags, ","))
}

// Clear deletes every cached list of handle and returns how many it deleted.
// handle must be a valid handle: it has no * ? [ ] that SCAN would read as a
// pattern.
func Clear(ctx context.Context, rdb *redis.Client, handle string) (int64, error) {
	var keys []string
	iter := rdb.Scan(ctx, 0, "rec:"+handle+":*", 100).Iterator()
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if err := iter.Err(); err != nil {
		return 0, fmt.Errorf("scan cache keys: %w", err)
	}
	if len(keys) == 0 {
		return 0, nil
	}
	n, err := rdb.Del(ctx, keys...).Result()
	if err != nil {
		return 0, fmt.Errorf("delete cache keys: %w", err)
	}
	return n, nil
}
