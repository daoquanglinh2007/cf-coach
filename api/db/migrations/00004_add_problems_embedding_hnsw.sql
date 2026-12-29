-- +goose Up
CREATE INDEX problems_embedding_hnsw_idx ON problems
  USING hnsw (embedding vector_cosine_ops);

-- +goose Down
DROP INDEX problems_embedding_hnsw_idx;
