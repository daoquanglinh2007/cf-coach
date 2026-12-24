-- name: LatestSubmissionsID :one
SELECT COALESCE(max(id), 0)::bigint AS latest_id
FROM submissions
WHERE handle = $1;