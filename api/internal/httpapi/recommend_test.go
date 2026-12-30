package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/daoquanglinh2007/cf-coach/api/internal/mlclient"
	"github.com/daoquanglinh2007/cf-coach/api/internal/reccache"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// fakeML counts calls and returns resp or err.
type fakeML struct {
	calls int
	resp  mlclient.Recommendations
	err   error
}

func (f *fakeML) Recommend(ctx context.Context, handle string, count int, tags []string) (mlclient.Recommendations, error) {
	f.calls++
	return f.resp, f.err
}

func TestParseCount(t *testing.T) {
	tests := []struct {
		raw    string
		want   int
		wantOK bool
	}{
		{"", 10, true},
		{"1", 1, true},
		{"50", 50, true},
		{"0", 0, false},
		{"51", 0, false},
		{"-3", 0, false},
		{"abc", 0, false},
		{"2.5", 0, false},
	}
	for _, tt := range tests {
		got, ok := parseCount(tt.raw)
		if ok != tt.wantOK || got != tt.want {
			t.Errorf("parseCount(%q) = %d, %v; want %d, %v", tt.raw, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestParseTags(t *testing.T) {
	tests := []struct {
		name   string
		raw    []string
		want   []string
		wantOK bool
	}{
		{"none", nil, []string{}, true},
		{"sorted and unique", []string{"greedy", "dp", "greedy"}, []string{"dp", "greedy"}, true},
		{"lowercased and trimmed", []string{" Data Structures "}, []string{"data structures"}, true},
		{"empty dropped", []string{"", "  ", "dp"}, []string{"dp"}, true},
		{"special and digits", []string{"*special", "2-sat"}, []string{"*special", "2-sat"}, true},
		{"comma", []string{"dp,greedy"}, nil, false},
		{"too long", []string{strings.Repeat("a", 33)}, nil, false},
		{"too many", strings.Split("a b c d e f g h i j k", " "), nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseTags(tt.raw)
			if ok != tt.wantOK {
				t.Fatalf("parseTags(%q) ok = %v, want %v", tt.raw, ok, tt.wantOK)
			}
			if ok && !slices.Equal(got, tt.want) {
				t.Errorf("parseTags(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestHandleRecommendationsRejectsBadInput(t *testing.T) {
	// Refused before Redis or the ML server is used, so nil is fine.
	handler := NewServer(nil, nil, slog.Default(), nil, nil, nil).Routes()

	tests := []struct {
		path string
		want string
	}{
		{"/api/users/bad%20handle/recommendations", "invalid handle"},
		{"/api/users/veshh/recommendations?count=0", "count must be 1..50"},
		{"/api/users/veshh/recommendations?count=abc", "count must be 1..50"},
		{"/api/users/veshh/recommendations?tag=dp%2Cgreedy", "invalid tag"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
			}
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("body is not JSON: %v", err)
			}
			if body["error"] != tt.want {
				t.Errorf(`error = %q, want %q`, body["error"], tt.want)
			}
		})
	}
}

func testRedis(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		t.Skip("REDIS_ADDR is not set")
	}
	rdb := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { rdb.Close() })
	return rdb
}

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// get calls the handler and returns the status, the X-Cache header and the body.
func get(t *testing.T, h http.Handler, path string) (int, string, RecommendationsResponse) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var body RecommendationsResponse
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("body is not JSON: %v; body = %s", err, rec.Body.String())
		}
	}
	return rec.Code, rec.Header().Get("X-Cache"), body
}

func TestHandleRecommendationsCache(t *testing.T) {
	ctx := context.Background()
	pool, rdb := testPool(t), testRedis(t)
	const handle = "cachetest_user" // not a real user: the fake ML doesn't check
	reccache.Clear(ctx, rdb, handle)
	t.Cleanup(func() { reccache.Clear(ctx, rdb, handle) })

	ml := &fakeML{resp: mlclient.Recommendations{
		Items: []mlclient.Recommendation{
			{ProblemID: "4A", PSolve: 0.97, Reason: "Rated 800, -400 from your 1200"},
			{ProblemID: "1A", PSolve: 0.91, Reason: "Weak tag: math (40% solve rate)"},
		},
		ModelVersion: "test",
	}}
	h := NewServer(pool, rdb, slog.Default(), nil, nil, ml).Routes()
	path := "/api/users/" + handle + "/recommendations?count=2"

	code, xcache, first := get(t, h, path)
	if code != http.StatusOK || xcache != "MISS" || ml.calls != 1 {
		t.Fatalf("1st call: status %d, X-Cache %q, ml calls %d; want 200, MISS, 1", code, xcache, ml.calls)
	}
	if len(first.Items) != 2 || first.Items[0].ProblemID != "4A" || first.Items[1].ProblemID != "1A" {
		t.Fatalf("items = %+v, want 4A then 1A (the model's order)", first.Items)
	}
	if got := first.Items[0]; got.Name != "Watermelon" || got.URL != "https://codeforces.com/contest/4/problem/A" || len(got.Tags) == 0 {
		t.Errorf("4A = %+v, want the name, link and tags from the problems table", got)
	}

	code, xcache, second := get(t, h, path)
	if code != http.StatusOK || xcache != "HIT" || ml.calls != 1 {
		t.Fatalf("2nd call: status %d, X-Cache %q, ml calls %d; want 200, HIT, 1", code, xcache, ml.calls)
	}
	if !reflect.DeepEqual(second, first) { // DeepEqual follows the *int32 Rating pointers
		t.Errorf("cached answer differs:\n got %+v\nwant %+v", second, first)
	}

	if n, err := reccache.Clear(ctx, rdb, handle); err != nil || n != 1 {
		t.Fatalf("Clear = %d, %v; want 1, nil", n, err)
	}
	if _, xcache, _ := get(t, h, path); xcache != "MISS" || ml.calls != 2 {
		t.Errorf("after Clear: X-Cache %q, ml calls %d; want MISS, 2", xcache, ml.calls)
	}
}

func TestHandleRecommendationsMLErrors(t *testing.T) {
	ctx := context.Background()
	rdb := testRedis(t)
	const handle = "errtest_user"
	t.Cleanup(func() { reccache.Clear(ctx, rdb, handle) })

	tests := []struct {
		err  error
		want int
	}{
		{fmt.Errorf("%w: bad", mlclient.ErrInvalidArgument), http.StatusBadRequest},
		{fmt.Errorf("%w: no", mlclient.ErrNotFound), http.StatusNotFound},
		{fmt.Errorf("%w: no", mlclient.ErrNoRating), http.StatusUnprocessableEntity},
		{fmt.Errorf("%w: down", mlclient.ErrUnavailable), http.StatusServiceUnavailable},
		{errors.New("boom"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			h := NewServer(nil, rdb, slog.Default(), nil, nil, &fakeML{err: tt.err}).Routes()

			code, _, _ := get(t, h, "/api/users/"+handle+"/recommendations")
			if code != tt.want {
				t.Errorf("status = %d, want %d", code, tt.want)
			}
			// An error is never cached: the next call must ask again.
			if n := rdb.Exists(ctx, reccache.Key(handle, 10, nil)).Val(); n != 0 {
				t.Errorf("an error answer was cached")
			}
		})
	}
}
