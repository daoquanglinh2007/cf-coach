package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/daoquanglinh2007/cf-coach/api/internal/ingest"
	"github.com/daoquanglinh2007/cf-coach/api/internal/reccache"
	"github.com/daoquanglinh2007/cf-coach/api/internal/store"
	"github.com/daoquanglinh2007/cf-coach/api/internal/tasks"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

type Handlers struct {
	q   *store.Queries
	in  *ingest.Ingester
	rdb *redis.Client
}

func NewHandlers(q *store.Queries, in *ingest.Ingester, rdb *redis.Client) *Handlers {
	return &Handlers{
		q:   q,
		in:  in,
		rdb: rdb,
	}
}

func (h *Handlers) HandleSyncUser(ctx context.Context, t *asynq.Task) error {
	var payload tasks.SyncUserPayload
	err := json.Unmarshal(t.Payload(), &payload)

	if err != nil {
		return fmt.Errorf("decode sync_user payload: %w: %w", err, asynq.SkipRetry)
	}
	slog.Info("sync_user received", "handle", payload.Handle)

	runID, err := h.q.CreateSyncRun(ctx, payload.Handle)
	if err != nil {
		return err
	}

	res, err := h.in.SyncUser(ctx, payload.Handle)
	rej := []byte("{}")
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err != nil {
		code, retry := ingest.ErrorCode(err)
		msg := err.Error()
		ferr := h.q.FinishSyncRun(fctx, store.FinishSyncRunParams{
			ID:        runID,
			Status:    "FAILED",
			ErrorCode: &code,
			Error:     &msg,
			Rejected:  rej,
		})
		if ferr != nil {
			slog.Error("finish sync run", "run_id", runID, "err", ferr)
		}
		slog.Warn("sync_user failed", "handle", payload.Handle, "code", code, "err", err)
		if !retry {
			return fmt.Errorf("sync %s: %w: %w", payload.Handle, err, asynq.SkipRetry)
		}
		return err
	}

	rej, err = json.Marshal(res.Rejected)
	if err != nil {
		return fmt.Errorf("marshal rejected: %w", err)
	}
	if len(res.Rejected) > 0 {
		slog.Warn("sync_user rejected rows", "handle", payload.Handle, "rejected", res.Rejected)
	}

	err = h.q.FinishSyncRun(fctx, store.FinishSyncRunParams{
		ID:              runID,
		Status:          "COMPLETED",
		NNewSubmissions: int32(res.NewSubmissions),
		ErrorCode:       nil,
		Error:           nil,
		Rejected:        rej,
	})
	if err != nil {
		return err
	}

	// New data, so old recommendations are stale. The sync itself worked,
	// so a Redis error is only logged: the keys expire in 10 minutes anyway.
	deleted, err := reccache.Clear(fctx, h.rdb, payload.Handle)
	if err != nil {
		slog.Warn("clear recommendations cache", "handle", payload.Handle, "err", err)
	}
	slog.Info("sync_user completed", "handle", payload.Handle, "new_submissions", res.NewSubmissions, "cache_keys_deleted", deleted)
	return nil
}

func (h *Handlers) HandleRefreshProblems(ctx context.Context, t *asynq.Task) error {
	err := h.in.RefreshProblems(ctx)
	if err != nil {
		return fmt.Errorf("refresh problems: %w", err)
	}
	slog.Info("refresh_problems completed")
	return nil
}
