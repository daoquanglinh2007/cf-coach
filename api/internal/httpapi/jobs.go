package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/daoquanglinh2007/cf-coach/api/internal/tasks"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
)

type JobResponse struct {
	ID          string     `json:"id"`
	Type        string     `json:"type"`
	State       string     `json:"state"`
	Retried     int        `json:"retried"`
	MaxRetry    int        `json:"max_retry"`
	LastError   string     `json:"last_error,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	info, err := s.inspector.GetTaskInfo(tasks.QueueDefault, id)
	if errors.Is(err, asynq.ErrTaskNotFound) {
		writeError(w, http.StatusNotFound, "job not found")
		return
	} else if errors.Is(err, asynq.ErrQueueNotFound) {
		writeError(w, http.StatusNotFound, "queue not found")
		return
	} else if err != nil {
		s.logger.Error("get job info", "err", err)
		writeError(w, http.StatusServiceUnavailable, "queue unavailable")
		return
	}

	resp := JobResponse{
		ID:        info.ID,
		Type:      info.Type,
		State:     info.State.String(),
		Retried:   info.Retried,
		MaxRetry:  info.MaxRetry,
		LastError: info.LastErr,
		CompletedAt: func() *time.Time {
			if info.CompletedAt.IsZero() {
				return nil
			}
			return &info.CompletedAt
		}(),
	}
	writeJSON(w, http.StatusOK, resp)
}
