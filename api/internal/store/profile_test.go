package store

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

// seedProfile makes a small world for the profile queries:
//
//	1A {dp, greedy}  test_user: WA then OK   → solved
//	1B {dp}          test_user: WA           → not solved
//	                 other_user: OK          → must not leak into test_user
//	1C {}            test_user: OK           → solved, but has no tags
func seedProfile(t *testing.T, tx pgx.Tx) {
	t.Helper()
	ctx := context.Background()

	q := New(tx)
	for _, u := range []UpsertUserParams{
		{Handle: testHandle, DisplayHandle: "Test_User"},
		{Handle: otherHandle, DisplayHandle: "Other_User"},
	} {
		if _, err := q.UpsertUser(ctx, u); err != nil {
			t.Fatalf("seed user %s: %v", u.Handle, err)
		}
	}

	problems := []Problem{
		{ID: "1A", ContestID: 1, Idx: "A", Name: "Problem A", Tags: []string{"dp", "greedy"}},
		{ID: "1B", ContestID: 1, Idx: "B", Name: "Problem B", Tags: []string{"dp"}},
		{ID: "1C", ContestID: 1, Idx: "C", Name: "Problem C", Tags: []string{}},
	}
	if err := UpsertProblems(ctx, tx, problems); err != nil {
		t.Fatalf("seed problems: %v", err)
	}

	ok := "OK"
	wa := "WRONG_ANSWER"
	subs := []Submission{
		{ID: 1, Handle: testHandle, ProblemID: "1A", Verdict: &wa, Language: "C++20", CreatedAt: at(1000)},
		{ID: 2, Handle: testHandle, ProblemID: "1A", Verdict: &ok, Language: "C++20", CreatedAt: at(2000)},
		{ID: 3, Handle: testHandle, ProblemID: "1B", Verdict: &wa, Language: "C++20", CreatedAt: at(3000)},
		{ID: 4, Handle: testHandle, ProblemID: "1C", Verdict: &ok, Language: "C++20", CreatedAt: at(4000)},
		{ID: 5, Handle: otherHandle, ProblemID: "1B", Verdict: &ok, Language: "C++20", CreatedAt: at(5000)},
	}
	if _, err := InsertSubmissions(ctx, tx, subs); err != nil {
		t.Fatalf("seed submissions: %v", err)
	}
	for _, h := range []string{testHandle, otherHandle} {
		if err := q.RebuildAttempts(ctx, h); err != nil {
			t.Fatalf("rebuild attempts for %s: %v", h, err)
		}
	}
}

func TestGetUser(t *testing.T) {
	ctx := context.Background()
	tx := newTestTx(t)
	seedProfile(t, tx)
	q := New(tx)

	u, err := q.GetUser(ctx, testHandle)
	if err != nil {
		t.Fatalf("GetUser(%q): %v", testHandle, err)
	}
	if u.DisplayHandle != "Test_User" {
		t.Errorf("display_handle = %q, want %q", u.DisplayHandle, "Test_User")
	}

	// The handler turns exactly this error into a 404.
	_, err = q.GetUser(ctx, "nobody")
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetUser(unknown) err = %v, want pgx.ErrNoRows", err)
	}
}

func TestGetAttemptTotals(t *testing.T) {
	ctx := context.Background()
	tx := newTestTx(t)
	seedProfile(t, tx)
	q := New(tx)

	tests := []struct {
		handle        string
		wantAttempted int64
		wantSolved    int64
	}{
		// 3 problems, not 4: summing the per-tag rows would count 1A twice
		// (dp and greedy) and miss 1C (no tags).
		{testHandle, 3, 2},
		{otherHandle, 1, 1},
		// No attempts at all: the aggregate still returns one row of zeros.
		{"nobody", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.handle, func(t *testing.T) {
			got, err := q.GetAttemptTotals(ctx, tt.handle)
			if err != nil {
				t.Fatalf("GetAttemptTotals: %v", err)
			}
			if got.Attempted != tt.wantAttempted || got.Solved != tt.wantSolved {
				t.Errorf("got attempted=%d solved=%d, want attempted=%d solved=%d",
					got.Attempted, got.Solved, tt.wantAttempted, tt.wantSolved)
			}
		})
	}
}

func TestListTagStats(t *testing.T) {
	ctx := context.Background()
	tx := newTestTx(t)
	seedProfile(t, tx)
	q := New(tx)

	got, err := q.ListTagStats(ctx, testHandle)
	if err != nil {
		t.Fatalf("ListTagStats: %v", err)
	}

	// Sorted by attempted DESC, then tag. 1C has no tags, so it adds no row.
	// other_user's solve of 1B must not show up here.
	want := []ListTagStatsRow{
		{Tag: "dp", Attempted: 2, Solved: 1},
		{Tag: "greedy", Attempted: 1, Solved: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d rows %+v, want %d rows %+v", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	none, err := q.ListTagStats(ctx, "nobody")
	if err != nil {
		t.Fatalf("ListTagStats(nobody): %v", err)
	}
	if len(none) != 0 {
		t.Errorf("ListTagStats(nobody) = %+v, want no rows", none)
	}
}
