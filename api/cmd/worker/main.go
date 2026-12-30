package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/daoquanglinh2007/cf-coach/api/internal/codeforces"
	"github.com/daoquanglinh2007/cf-coach/api/internal/ingest"
	"github.com/daoquanglinh2007/cf-coach/api/internal/store"

	"github.com/daoquanglinh2007/cf-coach/api/internal/tasks"
	"github.com/daoquanglinh2007/cf-coach/api/internal/worker"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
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

	if err := run(ctx); err != nil {
		slog.Error("worker failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	dbURL := mustEnv("DATABASE_URL")
	redisAddr := mustEnv("REDIS_ADDR")

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		return fmt.Errorf("create database pool: %w", err)
	}
	defer pool.Close()

	if err := pool.Ping(pingCtx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	slog.Info("database connected")

	rdb := redis.NewClient(&redis.Options{
		Addr:                  redisAddr,
		ContextTimeoutEnabled: true,
	})
	defer rdb.Close()

	if err := rdb.Ping(pingCtx).Err(); err != nil {
		return fmt.Errorf("ping redis: %w", err)
	}
	slog.Info("redis connected")

	limiter := codeforces.NewRedisLimiter(rdb)
	cf := codeforces.NewClient("https://codeforces.com/api", limiter)
	in := ingest.New(pool, cf)
	h := worker.NewHandlers(store.New(pool), in, rdb)

	srv := asynq.NewServerFromRedisClient(rdb, asynq.Config{
		Concurrency:    2,
		Queues:         map[string]int{tasks.QueueDefault: 10, tasks.QueueLow: 1},
		StrictPriority: true,
	})

	mux := asynq.NewServeMux()
	mux.HandleFunc(tasks.TypeSyncUser, h.HandleSyncUser)
	mux.HandleFunc(tasks.TypeRefreshProblems, h.HandleRefreshProblems)

	// Own connection: the scheduler logs an error at shutdown if it shares rdb.
	scheduler := asynq.NewScheduler(asynq.RedisClientOpt{Addr: redisAddr}, &asynq.SchedulerOpts{})

	if _, err := scheduler.Register("@daily", tasks.NewRefreshProblemsTask()); err != nil {
		return fmt.Errorf("register refresh_problems task: %w", err)
	}

	if err := srv.Start(mux); err != nil {
		return fmt.Errorf("start server: %w", err)
	}
	defer srv.Shutdown()

	if err := scheduler.Start(); err != nil {
		return fmt.Errorf("start scheduler: %w", err)
	}
	defer scheduler.Shutdown()
	slog.Info("worker started")

	<-ctx.Done()
	// Ctrl+C arrived
	slog.Info("shutting down")
	return nil
}
