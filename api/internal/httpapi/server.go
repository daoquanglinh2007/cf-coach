package httpapi

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/daoquanglinh2007/cf-coach/api/internal/store"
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
	queue     *asynq.Client
	inspector *asynq.Inspector
	q         *store.Queries
	ml        Recommender
}

func NewServer(pool *pgxpool.Pool, rdb *redis.Client, logger *slog.Logger, queue *asynq.Client, inspector *asynq.Inspector, ml Recommender) *Server {
	return &Server{
		pool:      pool,
		rdb:       rdb,
		logger:    logger,
		queue:     queue,
		inspector: inspector,
		q:         store.New(pool),
		ml:        ml,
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
	r.Get("/api/users/{handle}/profile", s.handleProfile)
	r.Get("/api/users/{handle}/recommendations", s.handleRecommendations)
	r.Get("/api/problems/{id}/similar", s.handleSimilar)

	return r
}
