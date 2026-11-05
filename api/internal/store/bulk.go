package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func mergeViaTemp(ctx context.Context, tx pgx.Tx, table string, cols []string, src pgx.CopyFromSource, mergeSQL string) (int64, error) {
	tmp := "tmp_" + table
	create := fmt.Sprintf("CREATE TEMP TABLE %s (LIKE %s) ON COMMIT DROP", tmp, table)
	if _, err := tx.Exec(ctx, create); err != nil {
		return 0, fmt.Errorf("create %s: %w", tmp, err)
	}

	if _, err := tx.CopyFrom(ctx, pgx.Identifier{tmp}, cols, src); err != nil {
		return 0, fmt.Errorf("copy into %s: %w", tmp, err)
	}

	tag, err := tx.Exec(ctx, mergeSQL)
	if err != nil {
		return 0, fmt.Errorf("merge into %s: %w", table, err)
	}

	if _, err := tx.Exec(ctx, "DROP TABLE "+tmp); err != nil {
		return 0, fmt.Errorf("drop %s: %w", tmp, err)
	}

	return tag.RowsAffected(), nil
}

func UpsertProblems(ctx context.Context, tx pgx.Tx, rows []Problem) error {
	_, err := mergeViaTemp(ctx, tx, "problems",
		[]string{"id", "contest_id", "idx", "name", "rating", "tags", "solved_count"},
		pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
			row := rows[i]
			return []any{row.ID, row.ContestID, row.Idx, row.Name, row.Rating, row.Tags, row.SolvedCount}, nil
		}),
		`INSERT INTO problems (id, contest_id, idx, name, rating, tags, solved_count)
		 SELECT id, contest_id, idx, name, rating, tags, solved_count FROM tmp_problems
		 ON CONFLICT (id) DO UPDATE SET
		  	name = EXCLUDED.name,
		  	rating = EXCLUDED.rating,
		  	tags = EXCLUDED.tags,
				solved_count = EXCLUDED.solved_count`)

	return err
}

func InsertSubmissions(ctx context.Context, tx pgx.Tx, rows []Submission) (int64, error) {
	return mergeViaTemp(ctx, tx, "submissions",
		[]string{"id", "handle", "problem_id", "verdict", "language", "created_at"},
		pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
			row := rows[i]
			return []any{row.ID, row.Handle, row.ProblemID, row.Verdict, row.Language, row.CreatedAt}, nil
		}),
		`INSERT INTO submissions (id, handle, problem_id, verdict, language, created_at)
		 SELECT id, handle, problem_id, verdict, language, created_at FROM tmp_submissions
		 ON CONFLICT (id) DO NOTHING`)
}

func InsertRatingChanges(ctx context.Context, tx pgx.Tx, rows []RatingHistory) (int64, error) {
	return mergeViaTemp(ctx, tx, "rating_history",
		[]string{"handle", "contest_id", "old_rating", "new_rating", "changed_at"},
		pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
			row := rows[i]
			return []any{row.Handle, row.ContestID, row.OldRating, row.NewRating, row.ChangedAt}, nil
		}),
		`INSERT INTO rating_history (handle, contest_id, old_rating, new_rating, changed_at)
		 SELECT handle, contest_id, old_rating, new_rating, changed_at FROM tmp_rating_history
		 ON CONFLICT (handle, contest_id) DO NOTHING`)
}
