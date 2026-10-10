package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

type HealthResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 1*time.Second)
	defer cancel()

	response := HealthResponse{
		Status: "ok",
		Checks: map[string]string{
			"postgres": "ok",
			"redis":    "ok",
		},
	}

	err := s.pool.Ping(ctx)
	if err != nil {
		response.Status = "degraded"
		response.Checks["postgres"] = err.Error()
	}
	err = s.rdb.Ping(ctx).Err()
	if err != nil {
		response.Status = "degraded"
		response.Checks["redis"] = err.Error()
	}

	w.Header().Set("Content-Type", "application/json")

	statusCode := http.StatusOK
	if response.Status != "ok" {
		statusCode = http.StatusServiceUnavailable
	}
	w.WriteHeader(statusCode)

	json.NewEncoder(w).Encode(response)
}
