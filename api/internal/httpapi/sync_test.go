package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeHandle(t *testing.T) {
	tests := []struct {
		name   string
		raw    string
		want   string
		wantOK bool
	}{
		{"plain", "tourist", "tourist", true},
		{"lowercased", "Tourist", "tourist", true},
		{"trimmed", "  daoquanglinh2k7 ", "daoquanglinh2k7", true},
		{"dot dash underscore", "a.b-c_d", "a.b-c_d", true},
		{"one character", "a", "a", true},
		{"24 characters", strings.Repeat("a", 24), strings.Repeat("a", 24), true},
		{"25 characters", strings.Repeat("a", 25), strings.Repeat("a", 25), false},
		{"empty", "", "", false},
		{"only spaces", "   ", "", false},
		{"space inside", "bad handle", "bad handle", false},
		{"slash", "x/y", "x/y", false},
		{"non-ASCII", "ünicode", "ünicode", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := normalizeHandle(tt.raw)
			if ok != tt.wantOK {
				t.Fatalf("normalizeHandle(%q) ok = %v, want %v", tt.raw, ok, tt.wantOK)
			}
			// The handle only matters when it is valid.
			if ok && got != tt.want {
				t.Errorf("normalizeHandle(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestHandleSyncRejectsBadHandle(t *testing.T) {
	// A bad handle is refused before the queue is used, so nil is fine
	// for every dependency. If the handler ever touched s.queue on this
	// path, the test would panic and tell you.
	srv := NewServer(nil, nil, slog.Default(), nil, nil, nil)
	handler := srv.Routes()

	paths := []string{
		"/api/users/bad%20handle/sync",                    // space
		"/api/users/" + strings.Repeat("a", 25) + "/sync", // too long
		"/api/users/%C3%BCnicode/sync",                    // ü
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, path, nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}

			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("body is not JSON: %v; body = %s", err, rec.Body.String())
			}
			if body["error"] != "invalid handle" {
				t.Errorf(`body["error"] = %q, want "invalid handle"`, body["error"])
			}
		})
	}
}
