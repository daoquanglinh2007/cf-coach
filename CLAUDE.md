# CF Coach — context for Claude

Linh (NUS CS, year 2, Codeforces Master, APIO) is building **CF Coach** by hand to learn a new stack for internship applications. The full plan is the build guide doc: https://claude.ai/artifact/PfvrxULRQU3Q4M4SLXekp7 (47 tasks, Phases 0–5, each with a "Done when" check). Read the relevant task there before helping.

## How Linh wants to be helped (most important)

- **Teach, don't do.** Linh writes the code. Give steps, hints, the questions to work out, and the doc links to read. Don't hand over finished code unless explicitly asked ("implement X for me", "give me the answer").
- **Don't edit files in this repo** unless Linh asks. Review code they paste, point at exact lines, explain *why*.
- Review style that has worked: first the errors that stop it running, then the rules that reject real data or let bad data in, then small style points. Say clearly when something is correct.
- Explain concepts from zero when asked ("explain for someone who doesn't know networking"). Analogies work well.
- When a step is done: give the test commands, a Conventional Commits message (`feat(api): …`, `feat(db): …`, `chore: …`), and name the next task.
- Linh sometimes says the wrong task number (e.g. "step 5 of task 0.5" meaning T0.6). Check against where they really are.

## Stack and layout

Monorepo, Ubuntu laptop, Docker Engine (user is in the `docker` group).

- `api/` — Go 1.27, module `github.com/daoquanglinh2007/cf-coach/api`. chi router, pgx v5 (pgxpool), go-redis v9, sqlc, goose, slog (JSON handler). Later: asynq, grpc.
- `ml/` — Python ≥3.12 with uv (package `cfcoach_ml`): torch, onnxruntime, sentence-transformers, psycopg 3, grpcio.
- `web/` — React + TypeScript + Vite + Tailwind v4 (`@tailwindcss/vite`); Vite proxies `/api` → `localhost:8080`.
- `proto/coach/v1/coach.proto` + `buf.yaml`/`buf.gen.yaml` — the `go_package` option still has a `<your-github>` placeholder (fix in T0.8).
- `compose.yaml` — `pgvector/pgvector:pg17` (user/pass/db all `coach`) and `redis:7`.
- `Makefile` — `include .env` + `export`, every target `.PHONY`: up, down, migrate, sqlc, proto, api, worker, ml, web, test. **Run make from the repo root; run sqlc from `api/`.** Shell commands like goose need `source .env` first (the Makefile loads it, the shell doesn't).

## Progress (as of 2026-10-10)

Done and committed: T0.1–T0.6.
- T0.4 `api/db/migrations/00001_init.sql` — six tables. Never edit it; schema changes go in `00002_…`.
- T0.5 `api/sqlc.yaml` (queries `db/queries`, schema `db/migrations`, package `store`, out `internal/store`, pgx/v5, vector → `pgvector.Vector`, nullable → pointer) and `UpsertUser` (`:one`, ON CONFLICT … EXCLUDED).
- T0.6 `cmd/api/main.go` (mustEnv, slog JSON, pgxpool + redis pings with a 5s timeout, `http.Server` with timeouts, graceful shutdown on SIGINT/SIGTERM via `signal.NotifyContext` + `select`), `internal/httpapi/server.go` (Server struct, RequestID/Recoverer/Timeout(30s) middleware, `/healthz` + `/api/healthz`), `health.go` (1s timeout, 200/503 JSON).

**Next: T0.7** (Tailwind page showing "API: ok"), then T0.8, T0.9, then Phase 1.

Known loose ends:
- `api/api` is a committed Go binary (from `go build ./cmd/api` inside `api/`). It should be `git rm --cached` and ignored.
- Suggested later refinements: give each health ping its own timeout, don't expose raw `err.Error()` publicly (T5.3), consider a `run() error` pattern in main.

## Schema differs from the build guide — the repo wins

- Handles: `VARCHAR(24)`, lowercase-only, CHECK `^[a-z0-9_.-]{1,24}$`; `users.display_handle` keeps Codeforces' capitalization. Go code must `strings.ToLower` handles at the boundary.
- `problems.id` CHECK `^[1-9][0-9]{0,5}[A-Z][0-9]?$` and `id = contest_id::text || idx`; rating 800–3500 in steps of 100; `embedding vector(384)` nullable, no index yet (HNSW comes in T2.11 as a new migration).
- `submissions.verdict` nullable with a fixed IN list; `language VARCHAR(64)`; `id BIGINT`.
- `rating_history` has `old_rating`, `new_rating`, `changed_at` (no FK to problems).
- `attempts.first_attempted_at` (the guide says `first_attempt_at`), with CHECKs `solved = (solved_at IS NOT NULL)` and `n_submissions >= 1`.
- `sync_runs`: status `'RUNNING' | 'COMPLETED' | 'FAILED'` (uppercase), `completed_at` (not finished_at), `error_code` in (`handle_not_found`, `codeforces_unavailable`, `rate_limited`, `invalid_response`, `database_error`, `abandoned`), plus free-text `error`. No `rejected` JSONB column yet: T1.8 needs a new migration for it. `handle` has no FK, so failed syncs of unknown handles can be logged.
- `refresh_problems` must run before any user sync (the submissions → problems FK).

## Phase map (details in the build guide)

- Phase 0 rest: T0.7 Tailwind health page · T0.8 proto/buf, commit generated code · T0.9 `docs/architecture.md`
- Phase 1 (Go data pipeline): T1.1 fixtures · T1.2 response types · T1.3 HTTP client · T1.4 Redis rate limiter (`SET cf:rl 1 NX PX 2100`) · T1.5 queries (CopyFrom + merge) · T1.6 asynq worker · T1.7 sync handler · T1.8 data-quality checks · T1.9 sync endpoints · T1.10 profile endpoint · T1.11 collect ~2,000 users overnight
- Phase 2 (PyTorch model): T2.1–T2.11 (time split, leak-free features, Elo + logistic baselines, MLP, calibration, ONNX, statements from open-r1/codeforces, embeddings)
- Phase 3 (serving): T3.1–T3.8 (Python gRPC + ONNX, Go client with 800 ms deadline, Redis cache, pgvector similar search, Elo fallback, Docker, observability)
- Phase 4 (frontend): T4.1–T4.10 (React Router, TanStack Query, Recharts, tests)
- Phase 5 (launch): T5.1–T5.8 (CI, VM + Caddy, k6, benchmarks, README, real users)
