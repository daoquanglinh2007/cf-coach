-- +goose Up
ALTER TABLE sync_runs
  ADD rejected JSONB NOT NULL DEFAULT '{}',
  ADD CONSTRAINT sync_runs_rejected_is_object CHECK (jsonb_typeof(rejected) = 'object');

-- +goose Down
ALTER TABLE sync_runs
  DROP COLUMN rejected;