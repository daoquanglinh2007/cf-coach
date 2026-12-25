package httpapi

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type Server struct {
	pool      *pgxpool.Pool
	rdb       *redis.Client
	logger    *slog.Logger
	handler   http.Handler
	queue     *asynq.Client
	inspector *asynq.Inspector
}

func NewServer(pool *pgxpool.Pool, rdb *redis.Client, logger *slog.Logger, queue *asynq.Client, inspector *asynq.Inspector) *Server {
	return &Server{
		pool:      pool,
		rdb:       rdb,
		logger:    logger,
		queue:     queue,
		inspector: inspector,
	}
}

func (s *Server) Routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(time.Second * 30))

	r.Get("/healthz", s.handleHealth)
	r.Get("/api/healthz", s.handleHealth)
	r.Get("/api/jobs/{id}", s.handleGetJob)
	r.Post("/api/users/{handle}/sync", s.handleSync)

	return r
}
