# CF Coach — Phase 1 summary: the Go data pipeline

What Phase 1 built, how each piece works, why it was built that way, the
trade-offs, and what to read. It is the companion to `docs/ml-plan.md`
(Phase 2). `docs/architecture.md` is the reference for the whole system;
`docs/data.md` records what the pipeline collected. As of commit `72cf1cb`,
2026-12-26.

---

## 1. The goal

> Any Codeforces handle can be synced into PostgreSQL **reliably**, and there is
> a training dataset of a few thousand users.

The hard constraint is the Codeforces API: **at most one request every two
seconds**. Go faster and it answers `FAILED: Call limit exceeded`. Most of
Phase 1 is about respecting that limit while staying correct when anything
fails halfway: the network, Codeforces, Redis, Postgres, or the worker itself.

What came out of it:

- an HTTP client for five Codeforces methods, with typed errors and retries;
- a rate limiter shared by every process through Redis;
- a job queue (asynq) with a worker that syncs users and refreshes problems;
- bulk-loading SQL that writes a user's whole history in one transaction;
- data-quality checks that drop bad rows and count them;
- three HTTP endpoints: start a sync, check a job, read a profile;
- a one-off collector that sampled 1,972 users by rating band and synced them
  overnight (2,148,476 submissions, 1,043,443 attempts).

---

## 2. How the pieces fit

```
                 POST /api/users/{h}/sync          cmd/collect (one-off)
                          │                               │ user.ratedList ×1
                          ▼                               ▼
                 ┌──────────────────┐   enqueue    ┌──────────────┐
  cmd/api ──────►│ Redis: asynq     │◄─────────────│ low queue    │
  (HTTP)         │ queues default>low│             │ 1,972 tasks  │
     ▲           └────────┬─────────┘             └──────────────┘
     │ GET /api/jobs/{id} │ dequeue (strict priority)
     │                    ▼
     │           ┌──────────────────┐  SET cf:rl NX PX 2100   ┌────────────┐
     │           │ cmd/worker ×N    │────────────────────────►│ Redis lock │
     │           │ sync_user        │                          └────────────┘
     │           │ refresh_problems │──── HTTPS (≤ 1 call / 2.1 s) ───► Codeforces
     │           └────────┬─────────┘
     │                    │ one transaction: CopyFrom → temp table → merge
     │                    ▼
     └──────────── PostgreSQL: users · problems · submissions ·
                   rating_history · attempts · sync_runs
```

**One sync, step by step** (`worker.HandleSyncUser` wraps `ingest.SyncUser`):

1. `sync_runs` gets a `RUNNING` row.
2. `user.info` → the user's rating and display handle.
3. `user.rating` → every rated contest.
4. Read the newest stored submission ID for this handle.
5. `user.status` in pages of 1,000, newest first. Stop at the first ID that is
   already stored (an **incremental sync**).
6. Check each submission against the quality rules; count the rejects.
7. In **one transaction**: upsert the user, bulk-load the rating history and
   submissions, rebuild this user's `attempts`, set `last_synced_at`.
8. Mark `sync_runs` `COMPLETED` (new rows + rejected counts) or `FAILED` (error
   code + message).

---

## 3. Each piece: the idea, the algorithm, and why

### T1.1–T1.2 Fixtures and response types

- **Idea:** save real Codeforces responses once (`api/testdata/`: `user.info`,
  a not-found `user.info`, `user.rating`, `user.status`, `problemset.problems`).
  Every test reads these files, so tests never call the live API.
- **Algorithm:** one generic `Envelope[T]` struct (`status`, `comment`,
  `result T`) and plain structs for `User`, `Problem`, `Submission`,
  `RatingChange` and `ProblemStatistics`. Fields Codeforces can omit (`rating`,
  `verdict`) are pointers, so "missing" is `nil` and not a fake 0.
- **Why:** tests that hit the network are slow and flaky, and they burn the rate
  limit. Generics remove one envelope type per method. Pointers keep "unrated"
  different from "rated 0", which the database's nullable columns need too.

### T1.3 HTTP client with typed errors and retries

- **Idea:** one place that knows how Codeforces fails, and turns each failure
  into a Go error the rest of the code can act on.
- **Algorithm** (`internal/codeforces/client.go`):
  1. Wait for the rate limiter, then send the request (10 s HTTP timeout,
     60 s for `user.ratedList`).
  2. Classify the result into four sentinel errors plus a detailed `APIError`:

     | what happened | error | retried? |
     |---|---|---|
     | `Call limit exceeded`, or HTTP 429 | `ErrRateLimited` | yes |
     | network error, body cut off, 5xx | `ErrUnavailable` | yes |
     | `User with handle … not found` | `ErrHandleNotFound` | no |
     | bad JSON, or a status that is neither OK nor FAILED | `ErrInvalidResponse` | no |
     | any other `FAILED` | `*APIError{StatusCode, Comment}` | no |

  3. Retry only retryable errors: up to 4 attempts, waiting 1 s, 2 s, then 4 s
     (**exponential backoff**). Stop early if the context is cancelled.
- **Why:** callers use `errors.Is`/`errors.As` instead of matching strings.
  `ingest.ErrorCode` then maps each error to one `sync_runs.error_code` and
  decides whether asynq should retry the whole job. Doubling the wait gives
  Codeforces room to recover instead of hammering it. A JSON `FAILED` body is
  checked *before* the HTTP status, because Codeforces often sends useful
  `comment` text with a 4xx or 5xx status.

### T1.4 Global rate limiter in Redis

- **Idea:** every process asks one shared Redis key for permission before each
  Codeforces call.
- **Algorithm** (`limiter.go`): `SET cf:rl 1 NX PX 2100`. `NX` means "only if
  the key doesn't exist"; `PX 2100` means it deletes itself after 2.1 s. If the
  SET succeeds, you may call. If not, sleep 100 ms and try again, until it works
  or the context is cancelled.
- **Why it works:** Redis runs commands one at a time, so only one caller can
  create the key. The key expires on its own, so a worker that crashes after
  taking it can't block anyone for more than 2.1 s: there is no "unlock" step to
  forget. The extra 0.1 s is a safety margin over Codeforces' 2 s.
- **Why Redis and not `time.Ticker` in Go:** a ticker only limits one process.
  Two workers, or the worker plus `cmd/collect`, would together go twice as fast
  and get banned. One key in Redis is shared by everything.

### T1.5 Queries: sqlc, `CopyFrom`, temp table, merge

- **Idea:** write SQL by hand, let sqlc generate typed Go for it, and load big
  batches fast.
- **Algorithm** (`store/bulk.go`, `mergeViaTemp`):
  1. `CREATE TEMP TABLE tmp_x (LIKE x) ON COMMIT DROP`
  2. `CopyFrom` the rows into it: Postgres's `COPY` protocol, which streams rows
     with no per-row round trip.
  3. `INSERT INTO x SELECT … FROM tmp_x ON CONFLICT …` to merge into the real
     table:
     - `submissions`, `rating_history`: `DO NOTHING` (history never changes);
     - `problems`: `DO UPDATE` (ratings, tags and solved counts change).
- **`RebuildAttempts`:** one `INSERT … SELECT … GROUP BY handle, problem_id`
  over this user's submissions. It computes:
  - `first_attempted_at = min(created_at)`,
  - `solved = bool_or(verdict = 'OK')`,
  - `solved_at = min(created_at) FILTER (WHERE verdict = 'OK')`,
  - `n_submissions = count(*)`.

  It then upserts with `ON CONFLICT DO UPDATE`.
- **Why:**
  - **`COPY` is fast.** A user with 10,000 submissions is one stream, not 10,000
    `INSERT`s.
  - **`COPY` can't handle conflicts, so the temp table does.** `COPY` fails on
    the first duplicate key, while `INSERT … SELECT … ON CONFLICT` can skip or
    update duplicates.
  - **Rebuilding `attempts` from scratch is simple and always correct.** It's
    a pure function of `submissions`, so it can never drift from them, at the
    cost of recomputing a user's attempts on every sync.
  - **sqlc keeps the SQL plain and checked.** It's checked against the
    migrations when the code is generated, with no ORM magic.

### T1.6 Job queue (asynq) and the worker

- **Idea:** HTTP requests must return quickly, but a sync takes seconds to
  minutes, so the API only *enqueues* a job. A separate worker process does the
  work.
- **Algorithm:** two task types, `sync_user {handle}` and `refresh_problems`.
  - **Worker:** concurrency 2, queues `default` (weight 10) and `low` (weight 1)
    with `StrictPriority`. `low` runs only when `default` is empty.
  - **Scheduler:** runs `refresh_problems` `@daily`.
  - **Per-task options:** `MaxRetry(3)`, `Timeout(3 min)`, `Retention(1 h)`
    (finished jobs can still be looked up), `Unique(10 min)` (no double-queuing
    one handle).
- **Why:**
  - **asynq stores jobs in Redis,** which is already there for the limiter. If
    a worker dies, the job isn't lost, and asynq retries it later.
  - **Concurrency 2 is enough:** the limiter, not the CPU, is the bottleneck.
  - **Two queues with strict priority:** a person clicking "sync" never waits
    behind the 1,972-task overnight backlog.

### T1.7 The sync handler

- **Idea:** fetch a user's history and write it so that a crash anywhere leaves
  the database either fully before or fully after the sync.
- **Algorithm:** the eight steps in §2. Points worth remembering:
  - **Incremental paging:** `user.status` returns newest first, so the sync
    stops at the first submission ID it already has. A re-sync of an active user
    usually costs one page.
  - **One transaction for all writes:** if anything fails, `tx.Rollback` undoes
    everything, so there's never a half-synced user.
  - **`refresh_problems` must have run first:** `submissions.problem_id` is a
    foreign key to `problems`. The sync refuses to run on an empty `problems`
    table.
  - **The sync log is written outside the transaction:** `FinishSyncRun` uses
    `context.WithoutCancel` + a 5 s timeout, so a cancelled or timed-out sync
    still records *why* it failed.
- **Why:** an idempotent, all-or-nothing sync is safe to retry. That's what
  makes "asynq retries failed jobs" a feature and not a source of duplicate
  rows.

### T1.8 Data-quality checks

- **Idea:** drop bad rows instead of failing the whole sync, and count every drop
  so nothing disappears silently.
- **Algorithm** (`ingest/quality.go`, `cleanSubmissions`): one pass, the first
  failing rule wins:

  | reason | rule | why it can happen |
  |---|---|---|
  | `duplicate_id` | the same ID seen earlier in this fetch | pages shift if the user submits *while* we page by offset |
  | `bad_id` | ID ≤ 0 | malformed data |
  | `unknown_problem` | problem not in `problems` | gym, or a contest newer than the last refresh |
  | `bad_verdict` | verdict not in the fixed list | Codeforces adds a new verdict |
  | `bad_language` | empty or > 64 characters | would break the column |
  | `bad_time` | before 2010-01-01 | malformed timestamp |

  The counts go to `sync_runs.rejected` as JSONB, for example
  `{"unknown_problem": 214}`.
- **Why:** one odd submission shouldn't cost a user their whole history. The
  same rules also exist as CHECK constraints in Postgres (lowercase handles,
  ratings in steps of 100, `solved ⇔ solved_at IS NOT NULL`, …). That gives two
  layers: Go filters and counts, and the database is the last line of defence if
  Go has a bug.

### T1.9 Sync endpoints

- `POST /api/users/{handle}/sync`:
  1. Trim and lowercase the handle and check it against `^[a-z0-9_.-]{1,24}$`.
     A bad handle gets `400`.
  2. Enqueue the sync and return `202 Accepted` with `{job_id, handle, state}`
     and a `Location: /api/jobs/{id}` header.
  3. A sync already queued for that handle gets `409`. Redis being down gets
     `503`.
- `GET /api/jobs/{id}` reads the task through asynq's `Inspector`: state, retry
  count, last error, completion time. An unknown or expired job gets `404`.
- **Why `202` + polling:** this is the standard pattern for long-running work.
  The client gets an answer in milliseconds and polls until the job is done, and
  no HTTP connection stays open for a minute.

### T1.10 Profile endpoint

- `GET /api/users/{handle}/profile` returns the user's rating, max rating, last
  sync, attempted/solved totals, and **per-tag** attempted/solved counts.
- **Algorithm:** `ListTagStats` joins `attempts` to `problems`, then
  `CROSS JOIN LATERAL unnest(p.tags)` turns one row per problem into one row per
  (problem, tag). Then `GROUP BY tag` with `COUNT(*) FILTER (WHERE solved)`.
- **Why in SQL:** Postgres does the grouping next to the data and sends back
  about 38 rows, not every attempt. This query is also the seed of Phase 3's
  "weakest tags".

### T1.11 Collecting the training data

- **Idea:** get a dataset with enough users at **every** level, not just
  beginners.
- **Algorithm** (`cmd/collect`):
  1. One `user.ratedList?activeOnly=true` call (60 s timeout, through the same
     limiter) returned 36,065 users.
  2. Put each user in one of 12 bands: `<1000`, 200-wide bands from 1000 to
     2800, and `3000+`.
  3. In each band, sort the handles, shuffle them with a seeded PCG generator
     (`-seed 1`) and take the first 250. Bands smaller than 250 are taken whole.
  4. Enqueue one `sync_user` per handle on the `low` queue, with task ID
     `collect:<handle>`. Running the command twice enqueues nothing new.
- **Why stratified:** a random sample would be about 49% `<1000` and contain
  almost no 2400+ users, so the model would never learn the top. Equal bands give
  every level data, at the cost of not looking like Codeforces as a whole
  (`docs/data.md` has the real band sizes, for re-weighting).
- **Why sorted then shuffled with a seed:** the same seed and the same ratedList
  always give the same sample. The run can be reproduced and explained.
- **The run:** 01:56 → 06:42 (UTC+7), about 6 s per user (3+ calls at 2.1 s
  each). 15 transient failures, all retried successfully by asynq; every sampled
  handle synced.

### Tests

There are about 40 test functions:

- `httptest.Server` fakes for the client: success, not found, retries, giving
  up, cut-off bodies, cancellation.
- Two goroutines for the limiter, to show calls at least 2 s apart.
- Integration tests for the store, against the local Postgres.
- Table tests for each quality rule and each error code.
- Tests for the sampler: reproducible, capped per band, no duplicates.

---

## 4. Trade-offs worth thinking about

**Offset paging vs. a cursor.** `user.status` only offers `from`/`count`
(offsets). If the user submits while we page, everything shifts by one and a
submission appears twice. That's why `duplicate_id` exists. A cursor ("give me
everything older than ID X") wouldn't have this problem, but Codeforces doesn't
offer one.

**Stop at the newest stored ID: cheap, but blind to updates.** A re-sync costs
one page. But anything older than that ID is never looked at again. Two open
issues come from this:

- A submission stored while still `TESTING` stays `TESTING` forever (1 row).
- A submission rejected as `unknown_problem` never comes back, even after its
  problem is added (417,430 rows, mostly gym).

The alternative is to re-fetch a window, such as the last N days, and upsert
verdicts. That costs more calls on every sync.

**Rebuild `attempts` vs. update it incrementally.** A rebuild is a pure function
of `submissions`, simple and always correct. The cost is reading all of a user's
submissions on every sync, which is fine at about 1,000 per user.

**A spacing lock vs. a token bucket.** The `SET NX PX` lock allows exactly one
call per 2.1 s, never bursts, and has no fairness: whoever polls first wins. A
token bucket would allow short bursts and needs a Lua script. Since Codeforces
itself bans bursts, the simple lock is the right choice here.

**Backoff without jitter.** Retries wait exactly 1, 2, 4 s. With many workers
failing at the same moment, they'd all retry at the same moment too, the
"thundering herd". Adding random jitter fixes that. At concurrency 2 behind a
global lock it doesn't matter yet.

**Retries at two levels.** The client retries a single call up to 4 times;
asynq retries the whole job up to 3 times. That's robust, but a dead Codeforces
costs up to 4 × 4 attempts per user before the job finally fails. Fine for a
nightly batch; for an interactive sync you might cap the time instead.

**Drop and count vs. fail the sync.** Dropping keeps users' data flowing. The
cost: the dropped rows aren't stored, only counted, so you can't later tell which
problems they were (gym vs. new contest).

**What's not stored.** The sync drops two things from each submission:

- **`participantType`** (contest, virtual, practice). Phase 2 can't tell an
  in-contest solve from practice, although that's a very different situation.
- **Team members.** A team submission is credited to the user being synced.

Both would be cheap to add in a new migration if a model needs them.

**Snapshots vs. history.** `users.rating` and `problems.solved_count` are
overwritten on each sync. Only `rating_history` keeps the past, which is why
Phase 2 must use it for ratings and must not use `solved_count`.

**One scheduler per worker.** Each worker process runs its own asynq scheduler,
so two workers run `refresh_problems` twice a day. That's harmless (an upsert),
but wasteful. The fix is one scheduler process.

**The asynq job-status endpoint only checks `default`.** `GET /api/jobs/{id}`
can't see `collect:` tasks on `low`. Fine for the web app, but surprising when
debugging the bulk run.

**Postgres CHECK constraints vs. Go-only validation.** Rules live in two places,
and changing one means a migration. In exchange, no bug in Go can put an invalid
row in the database, and the schema documents the rules.

---

## 5. Open issues carried into Phase 2

From the 2026-12-26 review. Linh chose not to fix them before training (see
`CLAUDE.md`):

- frozen `TESTING`/`SUBMITTED` verdicts (1 row);
- `unknown_problem` rows lost for good (417,430, mostly gym; the share rises
  with rating);
- a renamed handle fails the sync with an FK error;
- a `409` duplicate sync returns no job ID;
- `/api/jobs/{id}` looks only in the default queue;
- every worker runs its own daily scheduler;
- 3 `RUNNING` rows from a test on 24–25 Dec that nothing marks `abandoned`.

---

## 6. What to read

### Go

- [Effective Go](https://go.dev/doc/effective_go) and
  [Go by Example](https://gobyexample.com/): the basics, quickly.
- [`net/http`](https://pkg.go.dev/net/http) (clients, timeouts) and
  [`net/http/httptest`](https://pkg.go.dev/net/http/httptest) (fake servers in
  tests).
- [`context`](https://pkg.go.dev/context) and the blog post
  [Go Concurrency Patterns: Context](https://go.dev/blog/context): cancellation
  and deadlines everywhere.
- [Working with Errors in Go 1.13](https://go.dev/blog/go1.13-errors):
  `errors.Is`, `errors.As`, `%w`.
- [Tutorial: Getting started with generics](https://go.dev/doc/tutorial/generics):
  `Envelope[T]` and `get[T]`.
- [`log/slog`](https://pkg.go.dev/log/slog) and
  [`math/rand/v2`](https://pkg.go.dev/math/rand/v2) (seeded PCG).

### Postgres, pgx, sqlc, goose

- PostgreSQL docs: [`INSERT … ON CONFLICT`](https://www.postgresql.org/docs/17/sql-insert.html),
  [`COPY`](https://www.postgresql.org/docs/17/sql-copy.html),
  [transactions](https://www.postgresql.org/docs/17/tutorial-transactions.html),
  [aggregate `FILTER`](https://www.postgresql.org/docs/17/sql-expressions.html#SYNTAX-AGGREGATES),
  [CHECK constraints](https://www.postgresql.org/docs/17/ddl-constraints.html),
  [populating a database fast](https://www.postgresql.org/docs/17/populate.html).
- [pgx v5](https://pkg.go.dev/github.com/jackc/pgx/v5): `CopyFrom`,
  `pgxpool`, transactions.
- [sqlc docs](https://docs.sqlc.dev/) and
  [goose](https://github.com/pressly/goose).

### Redis and jobs

- Redis [`SET` with `NX`/`PX`](https://redis.io/docs/latest/commands/set/) and
  the [distributed locks pattern](https://redis.io/docs/latest/develop/use/patterns/distributed-locks/).
- [asynq wiki](https://github.com/hibiken/asynq/wiki): queue priority, retries,
  unique tasks, task retention, the scheduler, the Inspector.
- [go-redis docs](https://redis.uptrace.dev/guide/).

### Design ideas

- AWS Architecture Blog, [Exponential Backoff and Jitter](https://aws.amazon.com/blogs/architecture/exponential-backoff-and-jitter/).
- Stripe, [Designing robust and predictable APIs with idempotency](https://stripe.com/blog/idempotency):
  why "safe to retry" matters.
- MDN, [HTTP 202 Accepted](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Status/202):
  the enqueue-and-poll pattern.
- Martin Kleppmann, *Designing Data-Intensive Applications*: chapters 1, 3 and 7
  (reliability, storage, transactions) explain most of the choices above.
- Rate-limiting algorithms (fixed window, token bucket, leaky bucket):
  Cloudflare's [How we built rate limiting](https://blog.cloudflare.com/counting-things-a-lot-of-different-things/)
  is a readable start.
- [Codeforces API docs](https://codeforces.com/apiHelp): the methods, objects
  and limits the whole phase is built on.
