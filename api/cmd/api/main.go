package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"net/http"

	"github.com/daoquanglinh2007/cf-coach/api/internal/httpapi"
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
	apiPort := mustEnv("API_PORT")

	slog.Info("config loaded", "port", apiPort)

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

	queue := asynq.NewClientFromRedisClient(rdb)
	inspector := asynq.NewInspectorFromRedisClient(rdb)

	api := httpapi.NewServer(pool, rdb, logger, queue, inspector)
	slog.Info("starting server", "port", apiPort)
	handler := api.Routes()

	srv := &http.Server{
		Addr:              ":" + apiPort,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      35 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErr := make(chan error, 1)

	go func() {
		serverErr <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		// Ctrl+C arrived first
		slog.Info("shutting down server")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			slog.Error("server shutdown failed", "error", err)
		} else {
			slog.Info("server stopped")
		}

	case err = <-serverErr:
		// the server failed on its own first
		if !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server failed", "error", err)
		}
		rdb.Close()
		pool.Close()
		os.Exit(1)
	}
}
