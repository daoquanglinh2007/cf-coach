-- name: RebuildAttempts :exec
INSERT INTO attempts (handle, problem_id, first_attempted_at, solved, solved_at, n_submissions)
SELECT
  s.handle,
  s.problem_id,
  min(s.created_at),
  COALESCE(bool_or(s.verdict = 'OK'), false),
  min(s.created_at) FILTER (WHERE s.verdict = 'OK'),
  count(*)
FROM submissions s
WHERE s.handle = $1
GROUP BY s.handle, s.problem_id
ON CONFLICT (handle, problem_id) DO UPDATE SET
  first_attempted_at = EXCLUDED.first_attempted_at,
  solved = EXCLUDED.solved,
  solved_at = EXCLUDED.solved_at,
  n_submissions = EXCLUDED.n_submissions;