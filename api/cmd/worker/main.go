package main

import (
	"context"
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

	dbURL := mustEnv("DATABASE_URL")
	redisAddr := mustEnv("REDIS_ADDR")
	redisOpt := asynq.RedisClientOpt{Addr: redisAddr}

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		slog.Error("failed to create database pool", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err = pool.Ping(pingCtx); err != nil {
		slog.Error("failed to ping database", "error", err)
		pool.Close()
		os.Exit(1)
	}
	slog.Info("database connected")

	rdb := redis.NewClient(&redis.Options{
		Addr:                  redisAddr,
		ContextTimeoutEnabled: true,
	})
	defer rdb.Close()

	if err = rdb.Ping(pingCtx).Err(); err != nil {
		slog.Error("failed to ping redis", "error", err)
		rdb.Close()
		pool.Close()
		os.Exit(1)
	}
	slog.Info("redis connected")

	limiter := codeforces.NewRedisLimiter(rdb)
	cf := codeforces.NewClient("https://codeforces.com/api", limiter)
	in := ingest.New(pool, cf)
	h := worker.NewHandlers(store.New(pool), in)

	srv := asynq.NewServer(redisOpt, asynq.Config{
		Concurrency:    2,
		Queues:         map[string]int{tasks.QueueDefault: 10, tasks.QueueLow: 1},
		StrictPriority: true,
	})

	mux := asynq.NewServeMux()
	mux.HandleFunc(tasks.TypeSyncUser, h.HandleSyncUser)
	mux.HandleFunc(tasks.TypeRefreshProblems, h.HandleRefreshProblems)

	scheduler := asynq.NewScheduler(redisOpt, &asynq.SchedulerOpts{})

	_, err = scheduler.Register("@daily", tasks.NewRefreshProblemsTask())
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
