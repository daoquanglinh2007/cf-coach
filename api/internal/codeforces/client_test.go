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

func TestClientSuccess(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		http.ServeFile(w, r, "../../testdata/user_rating.json")
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL)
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

	c := NewClient(srv.URL)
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

	c := NewClient(srv.URL)
	c.backoff = time.Millisecond

	// call c.UserRating, then check: no error, 20 rows, requests.Load() == 3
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

	c := NewClient(srv.URL)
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

	c := NewClient(srv.URL)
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
