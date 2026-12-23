package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/daoquanglinh2007/cf-coach/api/internal/tasks"
	"github.com/daoquanglinh2007/cf-coach/api/internal/worker"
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	redisAddr := mustEnv("REDIS_ADDR")
	redisOpt := asynq.RedisClientOpt{Addr: redisAddr}

	srv := asynq.NewServer(redisOpt, asynq.Config{Concurrency: 2})

	mux := asynq.NewServeMux()
	h := &worker.Handlers{}
	mux.HandleFunc(tasks.TypeSyncUser, h.HandleSyncUser)
	mux.HandleFunc(tasks.TypeRefreshProblems, h.HandleRefreshProblems)

	scheduler := asynq.NewScheduler(redisOpt, &asynq.SchedulerOpts{})

	_, err := scheduler.Register("@daily", tasks.NewRefreshProblemsTask())
	if err != nil {
		slog.Error("failed to register refresh_problems task", "error", err)
		os.Exit(1)
	}

	if err = srv.Ping(); err != nil {
		slog.Error("redis not reachable", "error", err)
		os.Exit(1)
	}

	if err = srv.Start(mux); err != nil {
		slog.Error("failed to start server", "error", err)
		os.Exit(1)
	}
	if err = scheduler.Start(); err != nil {
		slog.Error("failed to start scheduler", "error", err)
		srv.Shutdown()
		os.Exit(1)
	}
	slog.Info("worker started")

	<-ctx.Done()
	// Ctrl+C arrived
	slog.Info("shutting down")
	scheduler.Shutdown()
	srv.Shutdown()
}
