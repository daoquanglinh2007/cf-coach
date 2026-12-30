-- name: ListProblemIDs :many
SELECT id FROM problems;

-- name: GetProblemsByIDs :many
SELECT id, contest_id, idx, name, rating, tags
FROM problems
WHERE id = ANY(@ids::text[]);
