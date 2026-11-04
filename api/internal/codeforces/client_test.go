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

	c := NewClient(srv.URL, &fakeLimiter{})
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

// writePartialBody sends the headers and the start of a JSON body, so the
// client is past http.Client.Do and is blocked reading the body.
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
