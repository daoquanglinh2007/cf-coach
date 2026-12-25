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

func NewSyncUserTask(handle string) (*asynq.Task, error) {
	handle = strings.ToLower(handle)
	payload := SyncUserPayload{Handle: handle}

	data, err := json.Marshal(payload)

	if err != nil {
		return nil, err
	}

	result := asynq.NewTask(TypeSyncUser, data, asynq.MaxRetry(3), asynq.Timeout(3*time.Minute), asynq.Retention(1*time.Hour), asynq.Unique(10*time.Minute))
	return result, nil
}

func NewRefreshProblemsTask() *asynq.Task {
	return asynq.NewTask(TypeRefreshProblems, nil)
}
