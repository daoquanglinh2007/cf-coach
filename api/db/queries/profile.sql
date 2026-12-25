-- name: GetUser :one
SELECT * FROM users
WHERE handle = $1;

-- name: GetAttemptTotals :one
SELECT COUNT(*) AS attempted, COUNT(*) FILTER (WHERE solved) AS solved
FROM attempts
WHERE handle = $1;

-- name: ListTagStats :many
SELECT t.tag::TEXT AS tag, COUNT(*) AS attempted, COUNT(*) FILTER (WHERE a.solved) AS solved
FROM attempts a
JOIN problems p ON p.id = a.problem_id
CROSS JOIN LATERAL unnest(p.tags) AS t(tag)
WHERE a.handle = $1
GROUP BY t.tag
ORDER BY attempted DESC, tag;