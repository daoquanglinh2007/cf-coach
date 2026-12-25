package codeforces

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

type fakeLimiter struct {
	calls atomic.Int32
}

func (f *fakeLimiter) Wait(ctx context.Context) error {
	f.calls.Add(1)
	return nil
}

func TestClientSuccess(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		http.ServeFile(w, r, "../../testdata/user_rating.json")
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, &fakeLimiter{})
	c.backoff = time.Millisecond

	// call c.UserRating, then check: no error, 20 rows, requests.Load() == 1
	ratings, err := c.UserRating(context.Background(), "tourist")
	if err != nil {
		t.Fatalf("UserRating: %v", err)
	}
	if len(ratings) != 20 {
		t.Errorf("len = %d, want 20", len(ratings))
	}
	if requests.Load() != 1 {
		t.Errorf("requests = %d, want 1", requests.Load())
	}
}

func TestClientHandleNotFound(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		body, err := os.ReadFile("../../testdata/user_info_not_found.json")
		if err != nil {
			t.Errorf("read fixture: %v", err)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		w.Write(body)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, &fakeLimiter{})
	c.backoff = time.Millisecond

	_, err := c.UserInfo(context.Background(), []string{"nonexistent_handle"})
	if err == nil {
		t.Fatal("UserInfo: expected error, got nil")
	}
	if !errors.Is(err, ErrHandleNotFound) {
		t.Fatalf("UserInfo: expected ErrHandleNotFound, got %v", err)
	}
	if requests.Load() != 1 {
		t.Errorf("requests = %d, want 1", requests.Load())
	}
}

func TestClientRetriesThenSuccess(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if requests.Load() < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		http.ServeFile(w, r, "../../testdata/user_rating.json")
	}))
	t.Cleanup(srv.Close)

	limiter := &fakeLimiter{}

	c := NewClient(srv.URL, limiter)
	c.backoff = time.Millisecond

	ratings, err := c.UserRating(context.Background(), "tourist")
	if err != nil {
		t.Fatalf("UserRating: %v", err)
	}
	if len(ratings) != 20 {
		t.Errorf("len = %d, want 20", len(ratings))
	}
	if requests.Load() != 3 {
		t.Errorf("requests = %d, want 3", requests.Load())
	}
	if limiter.calls.Load() != 3 {
		t.Errorf("limiter calls = %d, want 3", limiter.calls.Load())
	}
}

func TestClientGivesUp(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, &fakeLimiter{})
	c.backoff = time.Millisecond
	c.maxAttempts = 3

	_, err := c.UserRating(context.Background(), "tourist")
	if err == nil {
		t.Fatal("UserRating: expected error, got nil")
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("UserRating: expected ErrUnavailable, got %v", err)
	}
	if requests.Load() != 3 {
		t.Errorf("requests = %d, want 3", requests.Load())
	}
}

func TestClientRetriesOnCallLimit(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"status":"FAILED","comment":"Call limit exceeded"}`))
			return
		}
		http.ServeFile(w, r, "../../testdata/user_rating.json")
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, &fakeLimiter{})
	c.backoff = time.Millisecond

	ratings, err := c.UserRating(context.Background(), "tourist")
	if err != nil {
		t.Fatalf("UserRating: %v", err)
	}
	if len(ratings) != 20 {
		t.Errorf("len = %d, want 20", len(ratings))
	}
	if requests.Load() != 2 {
		t.Errorf("requests = %d, want 2", requests.Load())
	}
}

func TestClientRequestURLs(t *testing.T) {
	tests := []struct {
		name      string
		call      func(c *Client) error
		result    string
		wantPath  string
		wantQuery string
	}{
		{
			name: "UserRating",
			call: func(c *Client) error {
				_, err := c.UserRating(context.Background(), "tourist")
				return err
			},
			result:    `[]`,
			wantPath:  "/user.rating",
			wantQuery: "handle=tourist",
		},
		{
			name: "UserInfo",
			call: func(c *Client) error {
				_, err := c.UserInfo(context.Background(), []string{"tourist", "benq"})
				return err
			},
			result:    `[]`,
			wantPath:  "/user.info",
			wantQuery: "handles=tourist%3Bbenq",
		},
		{
			name: "UserStatus",
			call: func(c *Client) error {
				_, err := c.UserStatus(context.Background(), "tourist", 1, 50)
				return err
			},
			result:    `[]`,
			wantPath:  "/user.status",
			wantQuery: "count=50&from=1&handle=tourist",
		},
		{
			name: "UserRatedList",
			call: func(c *Client) error {
				_, err := c.UserRatedList(context.Background(), true)
				return err
			},
			result:    `[]`,
			wantPath:  "/user.ratedList",
			wantQuery: "activeOnly=true&includeRetired=false",
		},
		{
			name: "ProblemsetProblems",
			call: func(c *Client) error {
				_, err := c.ProblemsetProblems(context.Background())
				return err
			},
			result:    `{"problems":[],"problemStatistics":[]}`,
			wantPath:  "/problemset.problems",
			wantQuery: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tt.wantPath {
					t.Errorf("path = %q, want %q", r.URL.Path, tt.wantPath)
				}
				if r.URL.RawQuery != tt.wantQuery {
					t.Errorf("query = %q, want %q", r.URL.RawQuery, tt.wantQuery)
				}
				w.Write([]byte(`{"status":"OK","result":` + tt.result + `}`))
			}))
			t.Cleanup(srv.Close)

			if err := tt.call(NewClient(srv.URL, &fakeLimiter{})); err != nil {
				t.Fatalf("call: %v", err)
			}
		})
	}
}

func TestClientClassifiesResponses(t *testing.T) {
	tests := []struct {
		name         string
		status       int
		body         string
		wantErr      error
		wantRequests int32
	}{
		{"call limit on 503", http.StatusServiceUnavailable, `{"status":"FAILED","comment":"Call limit exceeded"}`, ErrRateLimited, 3},
		{"429 with HTML", http.StatusTooManyRequests, `<html>slow down</html>`, ErrRateLimited, 3},
		{"503 with HTML", http.StatusServiceUnavailable, `<html>down</html>`, ErrUnavailable, 3},
		{"500 with other comment", http.StatusInternalServerError, `{"status":"FAILED","comment":"oops"}`, ErrUnavailable, 3},
		{"200 with HTML", http.StatusOK, `<html>maintenance</html>`, ErrInvalidResponse, 1},
		{"200 with empty object", http.StatusOK, `{}`, ErrInvalidResponse, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.WriteHeader(tt.status)
				w.Write([]byte(tt.body))
			}))
			t.Cleanup(srv.Close)

			c := NewClient(srv.URL, &fakeLimiter{})
			c.backoff = time.Millisecond
			c.maxAttempts = 3

			_, err := c.UserRating(context.Background(), "tourist")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if requests.Load() != tt.wantRequests {
				t.Errorf("requests = %d, want %d", requests.Load(), tt.wantRequests)
			}
		})
	}
}

func TestClientKeepsAPIErrorDetails(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"status":"FAILED","comment":"count: Field should be a number"}`))
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, &fakeLimiter{})
	c.backoff = time.Millisecond

	_, err := c.UserRating(context.Background(), "tourist")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, want *APIError", err)
	}
	if apiErr.StatusCode != http.StatusBadRequest {
		t.Errorf("StatusCode = %d, want %d", apiErr.StatusCode, http.StatusBadRequest)
	}
	if requests.Load() != 1 {
		t.Errorf("requests = %d, want 1", requests.Load())
	}
}

func writePartialBody(w http.ResponseWriter) {
	w.Write([]byte(`{"status":"OK","result":[`))
	w.(http.Flusher).Flush()
}

func TestClientRetriesTruncatedBody(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		writePartialBody(w)
		panic(http.ErrAbortHandler) // cuts the connection without logging
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, &fakeLimiter{})
	c.backoff = time.Millisecond
	c.maxAttempts = 2

	_, err := c.UserRating(context.Background(), "tourist")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if requests.Load() != 2 {
		t.Errorf("requests = %d, want 2", requests.Load())
	}
}

func TestClientRetriesStalledBody(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		writePartialBody(w)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, &fakeLimiter{})
	c.http.Timeout = 100 * time.Millisecond
	c.backoff = time.Millisecond
	c.maxAttempts = 2

	_, err := c.UserRating(context.Background(), "tourist")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if requests.Load() != 2 {
		t.Errorf("requests = %d, want 2", requests.Load())
	}
}

func TestClientStopsWhenCancelledMidBody(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		writePartialBody(w)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, &fakeLimiter{})
	c.backoff = time.Hour

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_, err := c.UserRating(ctx, "tourist")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if requests.Load() != 1 {
		t.Errorf("requests = %d, want 1", requests.Load())
	}
}

func TestClientStopsWhenCancelledDuringBackoff(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, &fakeLimiter{})
	c.backoff = time.Hour

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_, err := c.UserRating(ctx, "tourist")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if requests.Load() != 1 {
		t.Errorf("requests = %d, want 1", requests.Load())
	}
}

func TestUserRatedListDecodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Real responses carry 14 fields; the extra ones must be ignored.
		w.Write([]byte(`{"status":"OK","result":[
			{"handle":"Tourist","rating":3400,"maxRating":3900,"avatar":"x","rank":"legendary grandmaster"},
			{"handle":"newbie_1","rating":-28,"maxRating":350}]}`))
	}))
	t.Cleanup(srv.Close)

	users, err := NewClient(srv.URL, &fakeLimiter{}).UserRatedList(context.Background(), true)
	if err != nil {
		t.Fatalf("UserRatedList: %v", err)
	}
	if len(users) != 2 {
		t.Fatalf("got %d users, want 2", len(users))
	}
	if users[0].Handle != "Tourist" || users[0].Rating == nil || *users[0].Rating != 3400 {
		t.Errorf("users[0] = %+v, want Tourist with rating 3400", users[0])
	}
	if users[1].Rating == nil || *users[1].Rating != -28 {
		t.Errorf("users[1] rating = %v, want -28", users[1].Rating)
	}
}

func TestWithHTTPTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.Write([]byte(`{"status":"OK","result":[]}`))
	}))
	t.Cleanup(srv.Close)

	base := NewClient(srv.URL, &fakeLimiter{})
	base.maxAttempts = 1 // no retries, so the test stays fast

	short := base.WithHTTPTimeout(50 * time.Millisecond)
	if _, err := short.UserRatedList(context.Background(), true); !errors.Is(err, ErrUnavailable) {
		t.Errorf("short timeout: err = %v, want ErrUnavailable", err)
	}

	// The original client must keep its own timeout.
	if base.http.Timeout != 10*time.Second {
		t.Errorf("base timeout = %v, want 10s (WithHTTPTimeout changed it)", base.http.Timeout)
	}
	if _, err := base.UserRatedList(context.Background(), true); err != nil {
		t.Errorf("base client: %v", err)
	}
}
