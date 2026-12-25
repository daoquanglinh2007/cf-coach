package store

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func newTestTx(t *testing.T) pgx.Tx {
	t.Helper()

	ctx := context.Background()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not set")
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("pool.Begin: %v", err)
	}
	t.Cleanup(func() { tx.Rollback(ctx) })
	return tx
}

func TestUpsertProblems(t *testing.T) {
	ctx := context.Background()
	tx := newTestTx(t)

	rating := int32(1500)
	solvedCount := int32(100)
	p := Problem{
		ID:          "1A",
		ContestID:   1,
		Idx:         "A",
		Name:        "Watermelon",
		Rating:      &rating,
		Tags:        []string{"math"},
		SolvedCount: &solvedCount,
	}

	if err := UpsertProblems(ctx, tx, []Problem{p}); err != nil {
		t.Fatalf("first upsert: %v", err)
	}

	const statement = "This is a statement."
	if _, err := tx.Exec(ctx, `UPDATE problems SET statement = $1 WHERE id = $2`, statement, p.ID); err != nil {
		t.Fatalf("set statement: %v", err)
	}

	newRating := int32(1600)
	newSolvedCount := int32(200)
	p.Name = "Watermelon II"
	p.Rating = &newRating
	p.Tags = []string{"math", "greedy"}
	p.SolvedCount = &newSolvedCount
	if err := UpsertProblems(ctx, tx, []Problem{p}); err != nil {
		t.Fatalf("second upsert: %v", err)
	}

	var gotName string
	var gotRating, gotSolvedCount int32
	var gotTags []string
	var gotStatement *string
	if err := tx.QueryRow(ctx,
		`SELECT name, rating, tags, solved_count, statement FROM problems WHERE id = $1`, p.ID,
	).Scan(&gotName, &gotRating, &gotTags, &gotSolvedCount, &gotStatement); err != nil {
		t.Fatalf("query back: %v", err)
	}

	if gotName != p.Name {
		t.Errorf("name = %q, want %q", gotName, p.Name)
	}
	if gotRating != newRating {
		t.Errorf("rating = %d, want %d", gotRating, newRating)
	}
	if !slices.Equal(gotTags, p.Tags) {
		t.Errorf("tags = %v, want %v", gotTags, p.Tags)
	}
	if gotSolvedCount != newSolvedCount {
		t.Errorf("solved_count = %d, want %d", gotSolvedCount, newSolvedCount)
	}
	if gotStatement == nil {
		t.Fatal("statement was wiped")
	}
	if *gotStatement != statement {
		t.Errorf("statement = %q, want %q", *gotStatement, statement)
	}
}

const (
	testHandle  = "test_user"
	otherHandle = "other_user"
)

func seedUsersAndProblems(t *testing.T, tx pgx.Tx) {
	t.Helper()
	ctx := context.Background()

	q := New(tx)
	if _, err := q.UpsertUser(ctx, UpsertUserParams{Handle: testHandle, DisplayHandle: "Test_User"}); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := q.UpsertUser(ctx, UpsertUserParams{Handle: otherHandle, DisplayHandle: "Other_User"}); err != nil {
		t.Fatalf("seed other user: %v", err)
	}

	problems := []Problem{
		{ID: "1A", ContestID: 1, Idx: "A", Name: "Problem A", Tags: []string{}},
		{ID: "1B", ContestID: 1, Idx: "B", Name: "Problem B", Tags: []string{}},
		{ID: "1C", ContestID: 1, Idx: "C", Name: "Problem C", Tags: []string{}},
	}
	if err := UpsertProblems(ctx, tx, problems); err != nil {
		t.Fatalf("seed problems: %v", err)
	}
}

// at turns a small number into a fixed time, so tests can compare exact times.
func at(seconds int64) time.Time {
	return time.Unix(seconds, 0).UTC()
}

func TestInsertSubmissions(t *testing.T) {
	ctx := context.Background()
	tx := newTestTx(t)
	seedUsersAndProblems(t, tx)

	ok := "OK"
	wa := "WRONG_ANSWER"
	rows := []Submission{
		{ID: 1, Handle: testHandle, ProblemID: "1A", Verdict: &wa, Language: "C++20", CreatedAt: at(1000)},
		{ID: 2, Handle: testHandle, ProblemID: "1A", Verdict: &ok, Language: "C++20", CreatedAt: at(2000)},
		{ID: 3, Handle: testHandle, ProblemID: "1B", Verdict: nil, Language: "Python 3", CreatedAt: at(3000)},
	}

	n, err := InsertSubmissions(ctx, tx, rows)
	if err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if n != 3 {
		t.Errorf("first insert: new rows = %d, want 3", n)
	}

	n, err = InsertSubmissions(ctx, tx, rows)
	if err != nil {
		t.Fatalf("second insert: %v", err)
	}
	if n != 0 {
		t.Errorf("second insert: new rows = %d, want 0", n)
	}

	var got Submission
	if err := tx.QueryRow(ctx,
		`SELECT handle, problem_id, verdict, language, created_at FROM submissions WHERE id = 2`,
	).Scan(&got.Handle, &got.ProblemID, &got.Verdict, &got.Language, &got.CreatedAt); err != nil {
		t.Fatalf("query back: %v", err)
	}
	if got.Handle != testHandle {
		t.Errorf("handle = %q, want %q", got.Handle, testHandle)
	}
	if got.ProblemID != "1A" {
		t.Errorf("problem_id = %q, want %q", got.ProblemID, "1A")
	}
	if got.Verdict == nil || *got.Verdict != "OK" {
		t.Errorf("verdict is not OK")
	}
	if got.Language != "C++20" {
		t.Errorf("language = %q, want %q", got.Language, "C++20")
	}
	if !got.CreatedAt.Equal(at(2000)) {
		t.Errorf("created_at = %v, want %v", got.CreatedAt, at(2000))
	}

	var nilVerdict *string
	if err := tx.QueryRow(ctx, `SELECT verdict FROM submissions WHERE id = 3`).Scan(&nilVerdict); err != nil {
		t.Fatalf("query back nil verdict: %v", err)
	}
	if nilVerdict != nil {
		t.Errorf("verdict = %q, want NULL", *nilVerdict)
	}
}

func TestInsertRatingChanges(t *testing.T) {
	ctx := context.Background()
	tx := newTestTx(t)
	seedUsersAndProblems(t, tx)

	rows := []RatingHistory{
		{Handle: testHandle, ContestID: 1, OldRating: 0, NewRating: 500, ChangedAt: at(1000)},
		{Handle: testHandle, ContestID: 2, OldRating: 500, NewRating: 900, ChangedAt: at(2000)},
	}

	n, err := InsertRatingChanges(ctx, tx, rows)
	if err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if n != 2 {
		t.Errorf("first insert: new rows = %d, want 2", n)
	}

	n, err = InsertRatingChanges(ctx, tx, rows)
	if err != nil {
		t.Fatalf("second insert: %v", err)
	}
	if n != 0 {
		t.Errorf("second insert: new rows = %d, want 0", n)
	}

	var got RatingHistory
	if err := tx.QueryRow(ctx,
		`SELECT old_rating, new_rating, changed_at FROM rating_history WHERE handle = $1 AND contest_id = 2`, testHandle,
	).Scan(&got.OldRating, &got.NewRating, &got.ChangedAt); err != nil {
		t.Fatalf("query back: %v", err)
	}
	if got.OldRating != 500 {
		t.Errorf("old_rating = %d, want 500", got.OldRating)
	}
	if got.NewRating != 900 {
		t.Errorf("new_rating = %d, want 900", got.NewRating)
	}
	if !got.ChangedAt.Equal(at(2000)) {
		t.Errorf("changed_at = %v, want %v", got.ChangedAt, at(2000))
	}
}

func TestRebuildAttempts(t *testing.T) {
	ctx := context.Background()
	tx := newTestTx(t)
	seedUsersAndProblems(t, tx)
	q := New(tx)

	ok := "OK"
	wa := "WRONG_ANSWER"
	rows := []Submission{
		// 1A: wrong, then solved twice.
		{ID: 1, Handle: testHandle, ProblemID: "1A", Verdict: &wa, Language: "C++20", CreatedAt: at(1000)},
		{ID: 2, Handle: testHandle, ProblemID: "1A", Verdict: &ok, Language: "C++20", CreatedAt: at(2000)},
		{ID: 3, Handle: testHandle, ProblemID: "1A", Verdict: &ok, Language: "C++20", CreatedAt: at(3000)},
		// 1B: wrong only.
		{ID: 4, Handle: testHandle, ProblemID: "1B", Verdict: &wa, Language: "C++20", CreatedAt: at(1500)},
		// 1C: no verdict yet.
		{ID: 5, Handle: testHandle, ProblemID: "1C", Verdict: nil, Language: "C++20", CreatedAt: at(1600)},
		// Another user, who must stay out of test_user's rebuild.
		{ID: 6, Handle: otherHandle, ProblemID: "1A", Verdict: &ok, Language: "C++20", CreatedAt: at(1700)},
	}
	if _, err := InsertSubmissions(ctx, tx, rows); err != nil {
		t.Fatalf("insert submissions: %v", err)
	}

	if err := q.RebuildAttempts(ctx, testHandle); err != nil {
		t.Fatalf("first rebuild: %v", err)
	}

	checkAttempt := func(problemID string, wantFirst int64, wantSolvedAt *int64, wantN int32) {
		t.Helper()

		var a Attempt
		if err := tx.QueryRow(ctx,
			`SELECT first_attempted_at, solved, solved_at, n_submissions
			 FROM attempts WHERE handle = $1 AND problem_id = $2`, testHandle, problemID,
		).Scan(&a.FirstAttemptedAt, &a.Solved, &a.SolvedAt, &a.NSubmissions); err != nil {
			t.Errorf("%s: query back: %v", problemID, err)
			return
		}

		if !a.FirstAttemptedAt.Equal(at(wantFirst)) {
			t.Errorf("%s: first_attempted_at = %v, want %v", problemID, a.FirstAttemptedAt, at(wantFirst))
		}
		if a.NSubmissions != wantN {
			t.Errorf("%s: n_submissions = %d, want %d", problemID, a.NSubmissions, wantN)
		}
		if wantSolvedAt == nil {
			if a.Solved {
				t.Errorf("%s: solved = true, want false", problemID)
			}
			if a.SolvedAt != nil {
				t.Errorf("%s: solved_at = %v, want NULL", problemID, *a.SolvedAt)
			}
			return
		}
		if !a.Solved {
			t.Errorf("%s: solved = false, want true", problemID)
		}
		if a.SolvedAt == nil || !a.SolvedAt.Equal(at(*wantSolvedAt)) {
			t.Errorf("%s: solved_at = %v, want %v", problemID, a.SolvedAt, at(*wantSolvedAt))
		}
	}

	firstOK := int64(2000)
	checkAttempt("1A", 1000, &firstOK, 3)
	checkAttempt("1B", 1500, nil, 1)
	checkAttempt("1C", 1600, nil, 1)

	var otherCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM attempts WHERE handle = $1`, otherHandle).Scan(&otherCount); err != nil {
		t.Fatalf("count other user's attempts: %v", err)
	}
	if otherCount != 0 {
		t.Errorf("other user's attempts = %d, want 0", otherCount)
	}

	// 1B gets solved later, so the second rebuild must overwrite its row.
	later := []Submission{
		{ID: 7, Handle: testHandle, ProblemID: "1B", Verdict: &ok, Language: "C++20", CreatedAt: at(4000)},
	}
	if _, err := InsertSubmissions(ctx, tx, later); err != nil {
		t.Fatalf("insert later submission: %v", err)
	}
	if err := q.RebuildAttempts(ctx, testHandle); err != nil {
		t.Fatalf("second rebuild: %v", err)
	}

	solvedLater := int64(4000)
	checkAttempt("1A", 1000, &firstOK, 3)
	checkAttempt("1B", 1500, &solvedLater, 2)
	checkAttempt("1C", 1600, nil, 1)
}

func TestSyncRuns(t *testing.T) {
	ctx := context.Background()
	tx := newTestTx(t)
	q := New(tx)

	getRun := func(id int64) SyncRun {
		t.Helper()

		var r SyncRun
		if err := tx.QueryRow(ctx,
			`SELECT handle, status, completed_at, n_new_submissions, error_code, error FROM sync_runs WHERE id = $1`, id,
		).Scan(&r.Handle, &r.Status, &r.CompletedAt, &r.NNewSubmissions, &r.ErrorCode, &r.Error); err != nil {
			t.Fatalf("query run %d: %v", id, err)
		}
		return r
	}

	// sync_runs has no foreign key, so this handle doesn't need a users row.
	id, err := q.CreateSyncRun(ctx, testHandle)
	if err != nil {
		t.Fatalf("create run: %v", err)
	}
	running := getRun(id)
	if running.Handle != testHandle {
		t.Errorf("handle = %q, want %q", running.Handle, testHandle)
	}
	if running.Status != "RUNNING" {
		t.Errorf("status = %q, want RUNNING", running.Status)
	}
	if running.CompletedAt != nil {
		t.Errorf("completed_at = %v, want NULL", *running.CompletedAt)
	}

	err = q.FinishSyncRun(ctx, FinishSyncRunParams{ID: id, Status: "COMPLETED", NNewSubmissions: 42, Rejected: []byte("{}")})
	if err != nil {
		t.Fatalf("finish completed run: %v", err)
	}
	completed := getRun(id)
	if completed.Status != "COMPLETED" {
		t.Errorf("status = %q, want COMPLETED", completed.Status)
	}
	if completed.CompletedAt == nil {
		t.Error("completed_at is NULL")
	}
	if completed.NNewSubmissions != 42 {
		t.Errorf("n_new_submissions = %d, want 42", completed.NNewSubmissions)
	}
	if completed.ErrorCode != nil || completed.Error != nil {
		t.Error("error_code and error should both be NULL")
	}

	failedID, err := q.CreateSyncRun(ctx, testHandle)
	if err != nil {
		t.Fatalf("create second run: %v", err)
	}
	if failedID == id {
		t.Errorf("second run reused id %d", id)
	}

	code := "rate_limited"
	msg := "call limit exceeded"
	err = q.FinishSyncRun(ctx, FinishSyncRunParams{ID: failedID, Status: "FAILED", ErrorCode: &code, Error: &msg, Rejected: []byte("{}")})
	if err != nil {
		t.Fatalf("finish failed run: %v", err)
	}
	failed := getRun(failedID)
	if failed.Status != "FAILED" {
		t.Errorf("status = %q, want FAILED", failed.Status)
	}
	if failed.ErrorCode == nil || *failed.ErrorCode != code {
		t.Errorf("error_code is not %q", code)
	}
	if failed.Error == nil || *failed.Error != msg {
		t.Errorf("error is not %q", msg)
	}

	// The first run must not have changed.
	if getRun(id).Status != "COMPLETED" {
		t.Error("finishing the second run changed the first")
	}
}
