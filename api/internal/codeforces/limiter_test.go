package codeforces

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func newTestLimiter(t *testing.T) *RedisLimiter {
	t.Helper()

	redisAddr := os.Getenv("REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("REDIS_ADDR is not set")
	}

	rdb := redis.NewClient(&redis.Options{
		Addr: redisAddr,
	})
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		t.Fatalf("failed to ping Redis: %v", err)
	}

	l := NewRedisLimiter(rdb)
	l.key = "test:rl:" + t.Name()

	if err := rdb.Del(context.Background(), l.key).Err(); err != nil {
		t.Fatalf("failed to delete key: %v", err)
	}

	t.Cleanup(func() {
		if err := rdb.Del(context.Background(), l.key).Err(); err != nil {
			t.Errorf("failed to delete key in cleanup: %v", err)
		}
		if err := rdb.Close(); err != nil {
			t.Errorf("failed to close Redis client: %v", err)
		}
	})
	return l
}

func TestRedisLimiterSpacesCalls(t *testing.T) {
	var wg sync.WaitGroup
	var mu sync.Mutex

	l := newTestLimiter(t)
	times := make([]time.Time, 0, 4)
	for i := 0; i < 2; i++ {
		wg.Go(func() {
			for j := 0; j < 2; j++ {
				if err := l.Wait(context.Background()); err != nil {
					t.Errorf("Wait failed: %v", err)
					return
				}
				mu.Lock()
				times = append(times, time.Now())
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if len(times) != 4 {
		t.Fatalf("expected 4 timestamps, got %d", len(times))
	}

	slices.SortFunc(times, time.Time.Compare)

	for i := 1; i < len(times); i++ {
		if times[i].Sub(times[i-1]) < 2*time.Second {
			t.Errorf("calls are too close: %v and %v", times[i-1], times[i])
		}
	}
}

func TestRedisLimiterRespectsCancel(t *testing.T) {
	l := newTestLimiter(t)
	if err := l.Wait(context.Background()); err != nil {
		t.Fatalf("Wait failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	err := l.Wait(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected context.DeadlineExceeded, got: %v", err)
	}
}
