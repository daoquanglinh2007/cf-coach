package httpapi

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type Server struct {
	pool    *pgxpool.Pool
	rdb     *redis.Client
	logger  *slog.Logger
	handler http.Handler
}

func NewServer(pool *pgxpool.Pool, rdb *redis.Client, logger *slog.Logger) *Server {
	return &Server{
		pool:   pool,
		rdb:    rdb,
		logger: logger,
	}
}

func (s *Server) Routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(time.Second * 30))

	r.Get("/healthz", s.handleHealth)
	r.Get("/api/healthz", s.handleHealth)

	return r
}
