package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandleProfileRejectsBadHandle(t *testing.T) {
	srv := NewServer(nil, nil, slog.Default(), nil, nil, nil)
	handler := srv.Routes()

	paths := []string{
		"/api/users/bad%20handle/profile",                    // space
		"/api/users/" + strings.Repeat("a", 25) + "/profile", // too long
		"/api/users/%C3%BCnicode/profile",                    // ü
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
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
