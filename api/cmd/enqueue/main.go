package main

import (
	"flag"
	"log/slog"
	"os"

	"github.com/daoquanglinh2007/cf-coach/api/internal/tasks"
	"github.com/hibiken/asynq"
)

func mustEnv(key string) string {
	value, exists := os.LookupEnv(key)
	if !exists || value == "" {
		slog.Error("environment variable not set", "key", key)
		os.Exit(1)
	}
	return value
}

func main() {
	taskType := flag.String("task", "", "sync_user or refresh_problems")
	handle := flag.String("handle", "", "Codeforces handle (for sync_user)")
	flag.Parse()

	redisAddr := mustEnv("REDIS_ADDR")
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: redisAddr})
	defer client.Close()

	var task *asynq.Task
	var err error

	switch *taskType {
	case tasks.TypeSyncUser:
		if *handle == "" {
			slog.Error("handle is required for sync_user task")
			os.Exit(2)
		} else {
			task, err = tasks.NewSyncUserTask(*handle)
			if err != nil {
				slog.Error("failed to create sync_user task", "error", err)
				os.Exit(1)
			}
		}
	case tasks.TypeRefreshProblems:
		task = tasks.NewRefreshProblemsTask()
	default:
		slog.Error("unknown-task", "task", *taskType)
		flag.Usage()
		os.Exit(2)
	}

	info, err := client.Enqueue(task)
	if err != nil {
		slog.Error("failed to enqueue task", "error", err)
		os.Exit(1)
	}
	slog.Info("enqueued", "id", info.ID, "type", info.Type, "queue", info.Queue)
}
