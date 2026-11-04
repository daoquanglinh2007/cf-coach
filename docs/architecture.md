# CF Coach — Architecture

CF Coach takes a Codeforces handle, shows the user's weakest tags, recommends
problems ranked by predicted solve probability, and finds similar problems.

This doc describes the system **as it is in the repo**, with planned parts marked
*(planned, Tn.n)*. Update it when the design changes.

## Components

| Component | Tech | Owns |
|---|---|---|
| `web/` | React + TypeScript + Vite + Tailwind v4 | The dashboard. Talks only to the Go API (Vite proxies `/api` → `:8080` in dev). |
| `api/` — HTTP server (`cmd/api`) | Go, chi, pgx v5, go-redis, sqlc | All public HTTP. Enqueues sync jobs. Similar-problem search via pgvector. |
| `api/` — worker (`cmd/worker`) *(planned, T1.6)* | Go, asynq | Codeforces ingestion jobs and the database writes they make. The only component that calls Codeforces. |
| `ml/` — model server *(planned, T3.2)* | Python, ONNX Runtime, grpcio | Solve-probability inference behind gRPC. |
| `ml/` — training jobs *(planned, Phase 2)* | Python, PyTorch, sentence-transformers | Offline training → `model.onnx`; problem embeddings → `problems.embedding`. |
| PostgreSQL 17 + pgvector | Docker (`compose.yaml`) | Source of truth for all data, including 384-dim problem embeddings. |
| Redis 7 | Docker (`compose.yaml`) | Job queue (asynq), global Codeforces rate limiter, response cache. |
| Codeforces API | external | Problems, submissions, rating history. The only external dependency. |

**Design rules**

1. Go owns HTTP, ingestion and database writes; Python owns ML. The one exception
   is the embedding job, which writes `problems.embedding`. The boundary is the
   gRPC contract in `proto/coach/v1/coach.proto`.
2. Every ML feature is computed only from data *before* the moment being
   predicted (no leakage), so evaluation numbers are honest.

## Diagram

```mermaid
flowchart LR
    browser([Browser])
    web["web/<br/>React + Vite"]
    api["api/ HTTP server<br/>Go · chi"]
    worker["api/ worker<br/>Go · asynq<br/>(planned)"]
    ml["ml/ model server<br/>Python · ONNX Runtime<br/>(planned)"]
    train["ml/ training jobs<br/>PyTorch<br/>(planned)"]
    pg[("PostgreSQL 17<br/>+ pgvector")]
    redis[("Redis 7")]
    cf["Codeforces API"]

    browser -- "HTTP" --> web
    web -- "HTTP/JSON /api/*" --> api
    api -- "SQL (pgx)" --> pg
    api -- "RESP: cache, enqueue" --> redis
    api -- "gRPC (800 ms deadline)" --> ml
    worker -- "RESP: jobs, rate limit" --> redis
    worker -- "HTTPS (≤ 1 call / 2 s)" --> cf
    worker -- "SQL: CopyFrom + merge" --> pg
    train -- "SQL: read attempts, write embeddings" --> pg
    train -- "model.onnx" --> ml

    style cf stroke-dasharray: 5 5
```

## Data model

Defined in `api/db/migrations/00001_init.sql` (never edited; changes go in new
migrations). Go accesses it through sqlc-generated code in `api/internal/store`.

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
    }
```

| Table | One row is… | Written by |
|---|---|---|
| `users` | a Codeforces account | worker (sync) |
| `problems` | a CF problem | worker (`refresh_problems`); `embedding` by the ml embedding job |
| `submissions` | one submission | worker |
| `rating_history` | one rated contest result | worker |
| `attempts` | one (user, problem) pair: first try, solved?, how many submissions — **the training data** | worker, rebuilt from `submissions` |
| `sync_runs` | one sync job and its outcome | worker |

Invariants enforced by CHECK constraints (the database rejects bad data even if
Go has a bug): lowercase handles, `problems.id = contest_id || idx`, ratings in
steps of 100, `solved ⇔ solved_at IS NOT NULL`, `solved_at ≥ first_attempted_at`,
`sync_runs` status/`completed_at`/`error_code` consistency.

## Key flows

**Sync a user** *(planned, T1.3–T1.9)*
1. `POST /api/users/{handle}/sync` → Go lowercases the handle, enqueues an asynq job, returns `202 {job_id}`.
2. The worker inserts a `sync_runs` row (`RUNNING`).
3. Each Codeforces call first takes the Redis lock `SET cf:rl 1 NX PX 2100`, so all workers together make at most one call per ~2 s.
4. Submissions and rating history are bulk-loaded with `CopyFrom` into a staging table, then merged; `attempts` is rebuilt for that user.
5. `sync_runs` becomes `COMPLETED` or `FAILED` with an `error_code`. `GET /api/jobs/{id}` reports it.

`refresh_problems` must run before any user sync, because `submissions.problem_id` references `problems.id`.

**Recommend** *(planned, T3.2–T3.6)*
1. `GET /api/users/{handle}/recommendations` → Go checks the Redis cache.
2. On a miss, Go calls `CoachService.Recommend` over gRPC with an 800 ms deadline.
3. If the ML service is down or slow, Go falls back to an Elo-based estimate, so the user always gets an answer.

**Similar problems** *(planned, T3.5)*: Go queries `problems.embedding` with pgvector nearest-neighbour search (HNSW index added in T2.11).

**Train** *(planned, Phase 2)*: Python reads `attempts`, splits by time, builds leak-free features, trains Elo / logistic / MLP models, calibrates, and exports `model.onnx`.

## HTTP API

| Method | Path | Status |
|---|---|---|
| `GET` | `/healthz`, `/api/healthz` | **built** — pings Postgres + Redis, `200 ok` or `503 degraded` |
| `POST` | `/api/users/{handle}/sync` | planned, T1.9 |
| `GET` | `/api/jobs/{id}` | planned, T1.9 |
| `GET` | `/api/users/{handle}/profile` | planned, T1.10 |
| `GET` | `/api/users/{handle}/recommendations?count=&tag=` | planned, T3.4 |
| `GET` | `/api/problems/{id}/similar?k=` | planned, T3.5 |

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
- **pgvector instead of a separate vector database.** Embeddings sit next to the problem rows; one less service.

## Local development

```bash
cp .env.example .env   # DATABASE_URL, REDIS_ADDR, API_PORT, ML_ADDR, MODEL_PATH
make up                # Postgres + Redis in Docker
make migrate           # apply goose migrations
make api               # Go API on :8080
make web               # Vite dev server, proxies /api to :8080
```

Run `make` from the repo root; run `sqlc` from `api/`. `make proto` regenerates
Go and Python stubs from `proto/`.
