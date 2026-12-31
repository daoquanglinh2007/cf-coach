package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/daoquanglinh2007/cf-coach/api/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestParseK(t *testing.T) {
	tests := []struct {
		raw    string
		want   int
		wantOK bool
	}{
		{"", 5, true},
		{"1", 1, true},
		{"20", 20, true},
		{"0", 0, false},
		{"21", 0, false},
		{"abc", 0, false},
	}
	for _, tt := range tests {
		got, ok := parseK(tt.raw)
		if ok != tt.wantOK || got != tt.want {
			t.Errorf("parseK(%q) = %d, %v; want %d, %v", tt.raw, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestHandleSimilarRejectsBadInput(t *testing.T) {
	// Refused before the database is used, so nil is fine.
	handler := NewServer(nil, nil, slog.Default(), nil, nil, nil).Routes()

	tests := []struct {
		path string
		want string
	}{
		{"/api/problems/abc/similar", "invalid problem id"},
		{"/api/problems/0A/similar", "invalid problem id"},
		{"/api/problems/1900AB/similar", "invalid problem id"},
		{"/api/problems/1900A/similar?k=0", "k must be 1..20"},
		{"/api/problems/1900A/similar?k=21", "k must be 1..20"},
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
				t.Errorf("error = %q, want %q", body["error"], tt.want)
			}
		})
	}
}

// similarHandler runs the routes on one transaction that is rolled back at
// the end, so a test can add rows without changing the real data.
func similarHandler(t *testing.T) (http.Handler, pgx.Tx) {
	t.Helper()
	ctx := context.Background()
	tx, err := testPool(t).Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	t.Cleanup(func() { tx.Rollback(ctx) })

	s := &Server{q: store.New(tx), logger: slog.Default()}
	return s.Routes(), tx
}

func TestHandleSimilar(t *testing.T) {
	h, _ := similarHandler(t)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/problems/1900a/similar", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var body SimilarResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}

	if body.ProblemID != "1900A" {
		t.Errorf("problem_id = %q, want 1900A (uppercased)", body.ProblemID)
	}
	if len(body.Items) != defaultK {
		t.Fatalf("%d items, want %d", len(body.Items), defaultK)
	}
	for i, it := range body.Items {
		if it.ProblemID == "1900A" {
			t.Errorf("item %d is the problem itself", i)
		}
		if it.Name == "" || !strings.HasPrefix(it.URL, "https://codeforces.com/contest/") {
			t.Errorf("item %d = %+v, want a name and a link", i, it)
		}
		if it.Similarity <= 0 || it.Similarity > 1 {
			t.Errorf("item %d similarity = %v, want in (0, 1]", i, it.Similarity)
		}
		if i > 0 && it.Similarity > body.Items[i-1].Similarity {
			t.Errorf("item %d is more similar than item %d: not sorted", i, i-1)
		}
	}
}

func TestHandleSimilarK(t *testing.T) {
	h, _ := similarHandler(t)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/problems/1900A/similar?k=20", nil))
	var body SimilarResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v; status %d", err, rec.Code)
	}
	if len(body.Items) != 20 {
		t.Errorf("%d items, want 20", len(body.Items))
	}
}

func TestHandleSimilarNotFoundAndNoEmbedding(t *testing.T) {
	ctx := context.Background()
	h, tx := similarHandler(t)

	// A problem without an embedding, only inside the transaction.
	_, err := tx.Exec(ctx, `INSERT INTO problems (id, contest_id, idx, name) VALUES ('999999Z', 999999, 'Z', 'Test problem')`)
	if err != nil {
		t.Fatalf("insert problem: %v", err)
	}

	tests := []struct {
		path string
		want int
	}{
		{"/api/problems/999998Z/similar", http.StatusNotFound},
		{"/api/problems/999999Z/similar", http.StatusUnprocessableEntity},
	}
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
		if rec.Code != tt.want {
			t.Errorf("%s: status = %d, want %d; body = %s", tt.path, rec.Code, tt.want, rec.Body.String())
		}
	}
}
