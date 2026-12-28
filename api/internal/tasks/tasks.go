package tasks

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/hibiken/asynq"
)

const (
	TypeSyncUser        = "sync_user"
	TypeRefreshProblems = "refresh_problems"
	QueueDefault        = "default"
	QueueLow            = "low"
)

type SyncUserPayload struct {
	Handle string `json:"handle"`
}

func NewSyncUserTask(handle string) *asynq.Task {
	handle = strings.ToLower(handle)
	payload := SyncUserPayload{Handle: handle}

	data, _ := json.Marshal(payload) // can't fail: the payload is one string field

	return asynq.NewTask(TypeSyncUser, data, asynq.MaxRetry(3), asynq.Timeout(3*time.Minute), asynq.Retention(1*time.Hour), asynq.Unique(10*time.Minute))
}

func NewRefreshProblemsTask() *asynq.Task {
	return asynq.NewTask(TypeRefreshProblems, nil)
}
