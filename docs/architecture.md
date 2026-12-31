# CF Coach — Architecture

CF Coach takes a Codeforces handle, shows the user's weakest tags, recommends
problems ranked by predicted solve probability, and finds similar problems.

This doc describes the system **as it is in the repo**, with planned parts marked
*(planned, Tn.n)*. Update it when the design changes.

## Components

| Component | Tech | Owns |
|---|---|---|
| `web/` | React + TypeScript + Vite + Tailwind v4 | The dashboard. Talks only to the Go API (Vite proxies `/api` → `:8080` in dev). |
| `api/` — HTTP server (`cmd/api`) | Go, chi, pgx v5, go-redis, sqlc | All public HTTP. Enqueues sync jobs. Calls the ML server through `internal/mlclient` (gRPC, 800 ms deadline). Similar problems via pgvector (HNSW, `<=>`). |
| `api/` — worker (`cmd/worker`) | Go, asynq | Codeforces ingestion jobs (`sync_user`, daily `refresh_problems`) and the database writes they make. |
| `api/` — collect (`cmd/collect`) | Go, asynq client | One-off CLI: samples rated users by band from `user.ratedList` and enqueues bulk syncs on the `low` queue (T1.11). |
| `api/` — enqueue (`cmd/enqueue`) | Go, asynq client | Dev CLI: enqueue one `sync_user` or `refresh_problems` task by hand. |
| `ml/` — model server (`cfcoach_ml.serve`) | Python, ONNX Runtime, grpcio, psycopg pool | `CoachService` (Recommend, PredictSolve) on `:50051`, plus gRPC health and reflection. Picks candidates and reasons in `recommend.py`. |
| `ml/` — training jobs *(planned, Phase 2)* | Python, PyTorch, sentence-transformers | Offline training → `model.onnx`; problem embeddings → `problems.embedding`. |
| PostgreSQL 17 + pgvector | Docker (`compose.yaml`) | Source of truth for all data, including 384-dim problem embeddings. |
| Redis 7 | Docker (`compose.yaml`) | Job queue (asynq), global Codeforces rate limiter, response cache. |
| Codeforces API | external | Problems, submissions, rating history. The only external dependency. |

**Design rules**

1. Go owns HTTP, ingestion and database writes; Python owns ML. The one exception
   is the embedding job, which writes `problems.embedding`. The boundary is the
   gRPC contract in `proto/coach/v1/coach.proto`.
2. Only Go code calls Codeforces, and every call goes through the shared Redis
   rate limiter. The worker makes almost all calls; `cmd/collect` makes one
   `user.ratedList` call per run, through the same limiter.
3. Every ML feature is computed only from data *before* the moment being
   predicted (no leakage), so evaluation numbers are honest.

## Diagram

```mermaid
flowchart LR
    browser([Browser])
    web["web/<br/>React + Vite"]
    api["api/ HTTP server<br/>Go · chi"]
    worker["api/ worker<br/>Go · asynq"]
    collect["api/ cmd/collect<br/>Go CLI"]
    ml["ml/ model server<br/>Python · ONNX Runtime"]
    train["ml/ training jobs<br/>PyTorch<br/>(planned)"]
    pg[("PostgreSQL 17<br/>+ pgvector")]
    redis[("Redis 7")]
    cf["Codeforces API"]

    browser -- "HTTP" --> web
    web -- "HTTP/JSON /api/*" --> api
    api -- "SQL (pgx)" --> pg
    api -- "RESP: enqueue, job status (cache planned)" --> redis
    collect -- "RESP: enqueue on low" --> redis
    collect -- "HTTPS: user.ratedList" --> cf
    api -- "gRPC (800 ms deadline)" --> ml
    worker -- "RESP: jobs, rate limit" --> redis
    worker -- "HTTPS (≤ 1 call / 2 s)" --> cf
    worker -- "SQL: CopyFrom + merge" --> pg
    train -- "SQL: read attempts, write embeddings" --> pg
    train -- "model.onnx" --> ml

    style cf stroke-dasharray: 5 5
```

## Data model

Defined in `api/db/migrations/` (goose; a migration is never edited after
commit, changes go in a new one):

- `00001_init.sql` — the six tables below.
- `00002_allow_all_problem_indexes.sql` — problem indexes may also be `D10`
  style (letter + up to 2 digits, contest 207) or two digits `01`–`14`
  (contest 921).
- `00003_add_sync_runs_rejected.sql` — `sync_runs.rejected`, a JSONB object of
  rejected-row counts per reason.
 Go accesses it through sqlc-generated code in `api/internal/store`.

```mermaid
erDiagram
    users ||--o{ submissions : makes
    users ||--o{ rating_history : has
    users ||--o{ attempts : has
    problems ||--o{ submissions : "submitted to"
    problems ||--o{ attempts : "attempted in"

    users {
        varchar handle PK "lowercase, ^[a-z0-9_.-]{1,24}$"
        varchar display_handle "CF capitalization"
        int rating
        int max_rating
        timestamptz last_synced_at
    }
    problems {
        text id PK "contest_id || idx, e.g. 1850C"
        int contest_id
        text idx
        varchar name
        int rating "800-3500, step 100"
        text_array tags
        int solved_count
        text statement
        vector embedding "384 dims, nullable"
    }
    submissions {
        bigint id PK "CF submission id"
        varchar handle FK
        text problem_id FK
        text verdict "nullable, fixed CF list"
        varchar language
        timestamptz created_at
    }
    rating_history {
        varchar handle PK, FK
        int contest_id PK
        int old_rating
        int new_rating
        timestamptz changed_at
    }
    attempts {
        varchar handle PK, FK
        text problem_id PK, FK
        timestamptz first_attempted_at
        bool solved "= (solved_at IS NOT NULL)"
        timestamptz solved_at
        int n_submissions ">= 1"
    }
    sync_runs {
        bigint id PK
        varchar handle "no FK: logs unknown handles too"
        text status "RUNNING | COMPLETED | FAILED"
        timestamptz started_at
        timestamptz completed_at
        int n_new_submissions
        text error_code "set iff FAILED"
        text error
        jsonb rejected "reason -> count, e.g. unknown_problem"
    }
```

| Table | One row is… | Written by |
|---|---|---|
| `users` | a Codeforces account | worker (sync) |
| `problems` | a CF problem | worker (`refresh_problems`); `embedding` by the ml embedding job |
| `submissions` | one submission | worker |
| `rating_history` | one rated contest result | worker |
| `attempts` | one (user, problem) pair: first try, solved?, how many submissions — **the training data** | worker, rebuilt from `submissions` |
| `sync_runs` | one sync job, its outcome and how many rows it rejected | worker |

Invariants enforced by CHECK constraints (the database rejects bad data even if
Go has a bug): lowercase handles, `problems.id = contest_id || idx`, ratings in
steps of 100, `solved ⇔ solved_at IS NOT NULL`, `solved_at ≥ first_attempted_at`,
`sync_runs` status/`completed_at`/`error_code` consistency.

## Key flows

**Sync a user** *(built, T1.3–T1.9)*
1. `POST /api/users/{handle}/sync` → Go trims and lowercases the handle, checks it against `^[a-z0-9_.-]{1,24}$` (else `400`), and enqueues a `sync_user` task on the `default` queue. It returns `202 {job_id, handle, state}` with a `Location: /api/jobs/{id}` header, or `409` if a sync for that handle is already queued (asynq `Unique`, 10 min).
2. The worker inserts a `sync_runs` row (`RUNNING`).
3. Each Codeforces call first takes the Redis lock `SET cf:rl 1 NX PX 2100`, so all workers together make at most one call per ~2 s. The HTTP client retries transient failures with backoff and returns typed errors.
4. The worker fetches `user.info`, `user.rating`, then `user.status` in pages of 1,000, newest first, stopping at the newest submission ID already stored (incremental sync).
5. Data-quality checks drop bad submissions (`duplicate_id`, `bad_id`, `unknown_problem`, `bad_verdict`, `bad_language`, `bad_time`) and count them per reason.
6. In one transaction: upsert the user; bulk-load rating history and submissions with `CopyFrom` into a temp table, then `INSERT … ON CONFLICT DO NOTHING`; rebuild `attempts` for that user from `submissions`; set `last_synced_at`.
7. `sync_runs` becomes `COMPLETED` (with `n_new_submissions` and `rejected`) or `FAILED` with an `error_code`. Errors are mapped to codes; `handle_not_found` is not retried, the others are retried up to 3 times. `GET /api/jobs/{id}` reports the asynq task state.

Task settings: `MaxRetry(3)`, `Timeout(3 min)`, `Retention(1 h)` so finished jobs can still be looked up, `Unique(10 min)`.

`refresh_problems` (`problemset.problems` → `problems`) runs `@daily` from the asynq scheduler and must run before any user sync, because `submissions.problem_id` references `problems.id`.

**Bulk collection** *(built, T1.11)*
1. `go run ./cmd/collect -per-band 250 -seed 1 -out FILE` (from `api/`) calls `user.ratedList?activeOnly=true` once (60 s timeout, through the rate limiter).
2. It groups users into 12 rating bands, takes up to `-per-band` handles per band with a seeded shuffle, prints the plan and optionally writes the handles to a file. `-dry-run` stops here.
3. It enqueues one `sync_user` per handle on the `low` queue with task ID `collect:<handle>`, so running it twice enqueues nothing new.
4. The worker serves `default` and `low` with `StrictPriority`: a sync from the web app always runs before the bulk backlog. Concurrency is 2; the rate limiter is the real bottleneck (~6 s per user, ~2,000 users in under 5 h).

See `docs/data.md` for what the first run collected.

**Recommend** *(built up to the endpoint, T3.1–T3.4; fallback planned, T3.6)*
1. `GET /api/users/{handle}/recommendations` → Go checks the Redis key `rec:{handle}:{count}:{tags}` (tags sorted and lowercased). A hit returns the cached JSON (`X-Cache: HIT`).
2. On a miss, Go calls `CoachService.Recommend` over gRPC with an 800 ms deadline, adds name, rating, tags and link from `problems`, and caches the answer for 10 minutes (errors are never cached). A completed sync deletes the handle's keys (`reccache.Clear`: `SCAN` + `DEL`).
3. The ML server loads `problems`, `first_seen` and `model.onnx` once at startup. Per call it reads one user's attempts and rating history from a psycopg pool, takes rated, never-tried, non-`*special` problems from rating − 200 to + 400, builds their features with the training code (`build_features`), keeps the user's own 20–60% quantile band of `p_solve`, puts the 3 weakest tags first and allows at most 3 per tag (~130–370 ms).
4. Error codes: `INVALID_ARGUMENT` (bad handle, `count` not 1..50, > 500 ids), `NOT_FOUND` (handle not in `users`), `FAILED_PRECONDITION` (no rated contest), `UNAVAILABLE` (database down). `PredictSolve` leaves out unknown and unrated problems. The Go client turns these codes into `ErrInvalidArgument`, `ErrNotFound`, `ErrNoRating` and `ErrUnavailable`. `UNAVAILABLE` and `DEADLINE_EXCEEDED` both become `ErrUnavailable`, which means: use the fallback.
5. If the ML service is down or slow, Go falls back to an Elo-based estimate, so the user always gets an answer.

**Similar problems** *(built, T3.5)*: Go queries `problems.embedding` with pgvector nearest-neighbour search (HNSW index added in T2.11). Two queries: the problem's embedding by id, then `ORDER BY embedding <=> $1 LIMIT k` without the problem itself. k is 1..20 because `hnsw.ef_search` (40) limits one scan. ~1 ms, see `docs/perf.md`.

**Train** *(planned, Phase 2)*: Python reads `attempts`, splits by time, builds leak-free features, trains Elo / logistic / MLP models, calibrates, and exports `model.onnx`.

## HTTP API

| Method | Path | Status |
|---|---|---|
| `GET` | `/healthz`, `/api/healthz` | **built** — pings Postgres + Redis, `200 ok` or `503 degraded` |
| `POST` | `/api/users/{handle}/sync` | **built** — `202` + job, `400` bad handle, `409` already queued, `503` Redis down |
| `GET` | `/api/jobs/{id}` | **built** — asynq task state, retries, last error; `404` if unknown or expired (1 h retention) |
| `GET` | `/api/users/{handle}/profile` | **built** — rating, max rating, last sync, attempted/solved totals, per-tag attempted/solved/solve rate; `400` / `404` / `500` |
| `GET` | `/api/users/{handle}/recommendations?count=&tag=` | **built** — cached 10 min in Redis (`rec:{handle}:{count}:{tags}`, `X-Cache: HIT/MISS`), cleared by a completed sync. `400` bad handle, count or tag; `404` unknown user; `422` no rated contest; `503` ML server down or slow (T3.6: Elo fallback) |
| `GET` | `/api/problems/{id}/similar?k=` | **built** — k nearest problems by embedding (default 5, max 20), `similarity` = 1 − cosine distance. `400` bad id or k; `404` unknown problem; `422` no embedding yet |

Middleware on every request: request ID, panic recovery, 30 s timeout. The
server has read/write/idle timeouts and shuts down gracefully on SIGINT/SIGTERM.

## Decisions

- **Lowercase `handle` as the key, plus `display_handle`.** Codeforces handles are case-insensitive; one canonical key avoids duplicate users. Cost: Go must `strings.ToLower` at every boundary.
- **CHECK constraints in the database, not only Go validation.** The schema is the last line of defence and documents the rules. Cost: changing a rule needs a migration.
- **sqlc instead of an ORM.** Plain SQL, checked against the schema at generate time, typed Go output. Cost: dynamic queries are awkward.
- **goose migrations, never edited after commit.** Every environment replays the same history.
- **Go ↔ Python over gRPC.** Each language does what it is best at, and the contract is typed and versioned (`coach.v1`). Cost: one more service to run; mitigated by the Elo fallback.
- **Generated proto code is committed.** Docker builds and CI don't need buf or network access to buf.build. Cost: regenerate with `make proto` after every proto change.
- **Python stubs live at `ml/src/coach/`.** The generated stubs use absolute `coach.v1` imports, so `coach` must be top-level. Cost: a non-editable install must ship both `cfcoach_ml` and `coach` (handle in T3.7).
- **One global Redis rate limiter for Codeforces.** All workers share it, so adding workers can't get us banned.
- **Two asynq queues with strict priority (`default` > `low`).** Bulk collection can sit in `low` for hours without delaying a user who clicks "sync". Cost: if `default` never empties, `low` starves (fine at this scale).
- **Bulk sample is stratified by rating band, not random.** Random sampling would give mostly <1000 users and almost no strong ones; equal bands give the model data at every level. Cost: statistics over the sample are not Codeforces-wide (see `docs/data.md`).
- **Drop and count bad rows instead of failing the sync.** One bad submission shouldn't lose a user's whole history; `sync_runs.rejected` keeps the drop visible.
- **pgvector instead of a separate vector database.** Embeddings sit next to the problem rows; one less service.

## Local development

```bash
cp .env.example .env   # DATABASE_URL, REDIS_ADDR, API_PORT, ML_ADDR, MODEL_PATH
make up                # Postgres + Redis in Docker
make migrate           # apply goose migrations
make api               # Go API on :8080
make worker            # asynq worker (needs refresh_problems to have run once)
make ml                # gRPC model server on :50051 (needs ml/artifacts/model.onnx)
make web               # Vite dev server, proxies /api to :8080
```

Run `make` from the repo root; run `sqlc` from `api/`. `make proto` regenerates
Go and Python stubs from `proto/`.
