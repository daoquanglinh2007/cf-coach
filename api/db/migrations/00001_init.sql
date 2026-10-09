-- +goose Up
CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE users (
    handle          TEXT PRIMARY KEY
        CONSTRAINT users_handle_format CHECK (handle ~ '^[a-z0-9_.-]{1,24}$'),
    display_handle  TEXT NOT NULL
        CONSTRAINT users_display_matches CHECK (lower(display_handle) = handle),
    rating          INT,
    max_rating      INT,
    last_synced_at  TIMESTAMPTZ,
    CONSTRAINT users_max_ge_rating CHECK (max_rating >= rating)
);

CREATE TABLE problems (
    id            TEXT PRIMARY KEY
        CONSTRAINT problems_id_format CHECK (id ~ '^[1-9][0-9]{0,5}[A-Z][0-9]?$'),
    contest_id    INT  NOT NULL CONSTRAINT problems_contest_positive CHECK (contest_id > 0),
    idx           TEXT NOT NULL CONSTRAINT problems_idx_format CHECK (idx ~ '^[A-Z][0-9]?$'),
    name          TEXT NOT NULL CONSTRAINT problems_name_length CHECK (length(name) BETWEEN 1 AND 255),
    rating        INT  CONSTRAINT problems_rating_valid
                       CHECK (rating BETWEEN 800 AND 3500 AND rating % 100 = 0),
    tags          TEXT[] NOT NULL DEFAULT '{}',
    solved_count  INT  CONSTRAINT problems_solved_nonneg CHECK (solved_count >= 0),
    statement     TEXT,
    embedding     vector(384),
    CONSTRAINT problems_id_matches CHECK (id = contest_id::text || idx)
);

CREATE TABLE submissions (
    id          BIGINT PRIMARY KEY CONSTRAINT submissions_id_positive CHECK (id > 0),
    handle      TEXT NOT NULL REFERENCES users(handle) ON DELETE CASCADE,
    problem_id  TEXT NOT NULL REFERENCES problems(id),
    verdict     TEXT CONSTRAINT submissions_verdict_valid CHECK (verdict IN (
                    'FAILED', 'OK', 'PARTIAL', 'COMPILATION_ERROR', 'RUNTIME_ERROR',
                    'WRONG_ANSWER', 'PRESENTATION_ERROR', 'TIME_LIMIT_EXCEEDED',
                    'MEMORY_LIMIT_EXCEEDED', 'IDLENESS_LIMIT_EXCEEDED', 'SECURITY_VIOLATED',
                    'CRASHED', 'INPUT_PREPARATION_CRASHED', 'CHALLENGED', 'SKIPPED',
                    'TESTING', 'REJECTED', 'SUBMITTED')),
    language    TEXT NOT NULL CONSTRAINT submissions_language_length
                    CHECK (length(language) BETWEEN 1 AND 64),
    created_at  TIMESTAMPTZ NOT NULL
);
CREATE INDEX submissions_handle_created_idx ON submissions (handle, created_at);

CREATE TABLE rating_history (
  handle      TEXT NOT NULL REFERENCES users(handle) ON DELETE CASCADE,
  contest_id  INT  NOT NULL CONSTRAINT rating_history_contest_positive CHECK (contest_id > 0),
  old_rating  INT  NOT NULL,
  new_rating  INT  NOT NULL,
  changed_at  TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (handle, contest_id)
);
CREATE INDEX rating_history_handle_time_idx ON rating_history (handle, changed_at);

CREATE TABLE attempts (
  handle              TEXT NOT NULL REFERENCES users(handle) ON DELETE CASCADE,
  problem_id          TEXT NOT NULL REFERENCES problems(id),
  first_attempted_at  TIMESTAMPTZ NOT NULL,
  solved              BOOLEAN NOT NULL,
  solved_at           TIMESTAMPTZ,
  n_submissions       INT NOT NULL CONSTRAINT attempts_n_positive CHECK (n_submissions >= 1),
  PRIMARY KEY (handle, problem_id),
  CONSTRAINT attempts_solved_consistent CHECK (solved = (solved_at IS NOT NULL)),
  CONSTRAINT attempts_solved_after_first CHECK (solved_at >= first_attempted_at)
);
CREATE INDEX attempts_first_attempted_idx ON attempts (first_attempted_at);

CREATE TABLE sync_runs (
  id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  handle             TEXT NOT NULL
    CONSTRAINT sync_runs_handle_format CHECK (handle ~ '^[a-z0-9_.-]{1,24}$'),
  status             TEXT NOT NULL DEFAULT 'RUNNING'
    CONSTRAINT sync_runs_status_valid CHECK (status IN ('RUNNING', 'COMPLETED', 'FAILED')),
  started_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
  completed_at       TIMESTAMPTZ,
  n_new_submissions  INT NOT NULL DEFAULT 0
    CONSTRAINT sync_runs_n_nonneg CHECK (n_new_submissions >= 0),
  error_code         TEXT CONSTRAINT sync_runs_error_code_valid CHECK (error_code IN (
                      'handle_not_found', 'codeforces_unavailable', 'rate_limited',
                      'invalid_response', 'database_error', 'abandoned')),
  error              TEXT,
  CONSTRAINT sync_runs_completed_consistent CHECK ((status = 'RUNNING') = (completed_at IS NULL)),
  CONSTRAINT sync_runs_failed_has_code     CHECK ((status = 'FAILED') = (error_code IS NOT NULL)),
  CONSTRAINT sync_runs_error_only_failed   CHECK (error IS NULL OR status = 'FAILED'),
  CONSTRAINT sync_runs_completed_after     CHECK (completed_at >= started_at)
);
CREATE INDEX sync_runs_handle_started_idx ON sync_runs (handle, started_at DESC);

-- +goose Down
DROP TABLE IF EXISTS sync_runs, attempts, rating_history, submissions, problems, users;
DROP EXTENSION IF EXISTS vector;