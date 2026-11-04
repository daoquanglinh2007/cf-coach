-- +goose Up
-- Real Codeforces indexes also include D10 (contest 207) and 01..14 (contest 921).
ALTER TABLE problems
  DROP CONSTRAINT problems_id_check,
  DROP CONSTRAINT problems_idx_check,
  ADD CONSTRAINT problems_id_check CHECK (id ~ '^[1-9][0-9]{0,5}([A-Z][0-9]{0,2}|[0-9]{2})$'),
  ADD CONSTRAINT problems_idx_check CHECK (idx ~ '^([A-Z][0-9]{0,2}|[0-9]{2})$');

-- +goose Down
-- The old rules can't hold these problems, so going down deletes them and their history.
DELETE FROM attempts WHERE problem_id IN (SELECT id FROM problems WHERE idx !~ '^[A-Z][0-9]?$');
DELETE FROM submissions WHERE problem_id IN (SELECT id FROM problems WHERE idx !~ '^[A-Z][0-9]?$');
DELETE FROM problems WHERE idx !~ '^[A-Z][0-9]?$';
ALTER TABLE problems
  DROP CONSTRAINT problems_id_check,
  DROP CONSTRAINT problems_idx_check,
  ADD CONSTRAINT problems_id_check CHECK (id ~ '^[1-9][0-9]{0,5}[A-Z][0-9]?$'),
  ADD CONSTRAINT problems_idx_check CHECK (idx ~ '^[A-Z][0-9]?$');