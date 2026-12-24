-- name: CreateSyncRun :one
INSERT INTO sync_runs (handle)
VALUES ($1)
RETURNING id;

-- name: FinishSyncRun :exec
UPDATE sync_runs SET
  status = $2,
  n_new_submissions = $3,
  error_code = $4,
  error = $5,
  rejected = $6,
  completed_at = now()
WHERE id = $1;