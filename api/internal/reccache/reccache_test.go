package reccache

import (
	"context"
	"os"
	"testing"

	"github.com/redis/go-redis/v9"
)

func TestKey(t *testing.T) {
	tests := []struct {
		count int
		tags  []string
		want  string
	}{
		{10, nil, "rec:veshh:10:"},
		{5, []string{"dp"}, "rec:veshh:5:dp"},
		{10, []string{"data structures", "dp"}, "rec:veshh:10:data structures,dp"},
	}
	for _, tt := range tests {
		if got := Key("veshh", tt.count, tt.tags); got != tt.want {
			t.Errorf("Key(veshh, %d, %v) = %q, want %q", tt.count, tt.tags, got, tt.want)
		}
	}
}

func TestClear(t *testing.T) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		t.Skip("REDIS_ADDR is not set")
	}
	ctx := context.Background()
	rdb := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { rdb.Close() })

	// "a" and "ab": the pattern rec:a:* must not delete ab's key.
	keys := []string{"rec:cleartest_a:10:", "rec:cleartest_a:5:dp", "rec:cleartest_ab:10:"}
	for _, k := range keys {
		if err := rdb.Set(ctx, k, "{}", TTL).Err(); err != nil {
			t.Fatalf("set %s: %v", k, err)
		}
	}
	t.Cleanup(func() { rdb.Del(ctx, keys...) })

	n, err := Clear(ctx, rdb, "cleartest_a")
	if err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if n != 2 {
		t.Errorf("deleted %d keys, want 2", n)
	}
	if left := rdb.Exists(ctx, keys...).Val(); left != 1 {
		t.Errorf("%d keys left, want 1 (cleartest_ab's)", left)
	}

	n, err = Clear(ctx, rdb, "cleartest_a")
	if err != nil || n != 0 {
		t.Errorf("second Clear = %d, %v; want 0, nil", n, err)
	}
}
