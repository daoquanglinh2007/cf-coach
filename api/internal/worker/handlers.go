package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/daoquanglinh2007/cf-coach/api/internal/tasks"
	"github.com/hibiken/asynq"
)

type Handlers struct {
}

func (h *Handlers) HandleSyncUser(ctx context.Context, t *asynq.Task) error {
	var payload tasks.SyncUserPayload
	err := json.Unmarshal(t.Payload(), &payload)

	if err != nil {
		return fmt.Errorf("decode sync_user payload: %v: %w", err, asynq.SkipRetry)
	}
	slog.Info("sync_user received", "handle", payload.Handle)
	return nil
}

func (h *Handlers) HandleRefreshProblems(ctx context.Context, t *asynq.Task) error {
	slog.Info("refresh_problems received")
	return nil
}
