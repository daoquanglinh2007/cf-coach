package httpapi

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/daoquanglinh2007/cf-coach/api/internal/tasks"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
)

var handleRe = regexp.MustCompile(`^[a-z0-9_.-]{1,24}$`)

func normalizeHandle(raw string) (string, bool) {
	h := strings.ToLower(strings.TrimSpace(raw))
	return h, handleRe.MatchString(h)
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	raw := chi.URLParam(r, "handle")
	handle, ok := normalizeHandle(raw)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid handle")
		return
	}
	task, err := tasks.NewSyncUserTask(handle)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create sync task")
		return
	}
	info, err := s.queue.EnqueueContext(r.Context(), task)
	if errors.Is(err, asynq.ErrDuplicateTask) {
		writeError(w, http.StatusConflict, "sync already queued for this handle")
		return
	} else if err != nil {
		s.logger.Error("enqueue sync", "err", err)
		writeError(w, http.StatusServiceUnavailable, "queue unavailable")
		return
	}
	resp := SyncResponse{
		JobID:  info.ID,
		Handle: handle,
		State:  info.State.String(),
	}
	w.Header().Set("Location", "/api/jobs/"+info.ID)
	writeJSON(w, http.StatusAccepted, resp)
}

type SyncResponse struct {
	JobID  string `json:"job_id"`
	Handle string `json:"handle"`
	State  string `json:"state"`
}
