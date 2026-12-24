-- name: UpsertUser :one
INSERT INTO users(handle, display_handle, rating, max_rating)
VALUES ($1, $2, $3, $4)
ON CONFLICT (handle) DO UPDATE SET
  display_handle = EXCLUDED.display_handle,
  rating = EXCLUDED.rating,
  max_rating = EXCLUDED.max_rating
RETURNING *;

-- name: MarkUserSynced :exec
UPDATE users SET last_synced_at = now()
WHERE handle = $1;