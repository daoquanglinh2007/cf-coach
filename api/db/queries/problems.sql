-- name: ListProblemIDs :many
SELECT id FROM problems;

-- name: GetProblemsByIDs :many
SELECT id, contest_id, idx, name, rating, tags
FROM problems
WHERE id = ANY(@ids::text[]);

-- name: GetProblemEmbedding :one
SELECT embedding FROM problems
WHERE id = $1;

-- name: ListSimilarProblems :many
SELECT id, contest_id, idx, name, rating, tags,
  (embedding <=> @embedding::vector)::float8 AS distance
FROM problems
WHERE id <> @id
ORDER BY embedding <=> @embedding::vector
LIMIT @k::int;
