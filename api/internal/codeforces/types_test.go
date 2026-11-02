package codeforces

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func decodeFixture[T any](t *testing.T, name string) Envelope[T] {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}

	var env Envelope[T]
	if err := json.Unmarshal(data, &env); err != nil {
		t.Fatalf("decode fixture %s: %v", name, err)
	}
	return env
}

func TestDecodeRatingChanges(t *testing.T) {
	env := decodeFixture[[]RatingChange](t, "user_rating.json")

	if env.Status != "OK" {
		t.Errorf("Status = %q, want %q", env.Status, "OK")
	}

	if len(env.Result) != 20 {
		t.Fatalf("got %d rows, want 20", len(env.Result))
	}

	first := env.Result[0]
	if first.Handle != "daoquanglinh2k7" {
		t.Errorf("Handle = %q, want %q", first.Handle, "daoquanglinh2k7")
	}
	if first.NewRating != 517 {
		t.Errorf("NewRating = %d, want 517", first.NewRating)
	}
}

func TestDecodeUsers(t *testing.T) {
	env := decodeFixture[[]User](t, "user_info.json")

	if env.Status != "OK" {
		t.Errorf("Status = %q, want %q", env.Status, "OK")
	}

	if len(env.Result) != 1 {
		t.Fatalf("got %d users, want 1", len(env.Result))
	}

	if env.Result[0].Handle != "daoquanglinh2k7" {
		t.Errorf("Handle = %q, want %q", env.Result[0].Handle, "daoquanglinh2k7")
	}
}

func TestDecodeSubmissions(t *testing.T) {
	env := decodeFixture[[]Submission](t, "user_status.json")

	if env.Status != "OK" {
		t.Errorf("Status = %q, want %q", env.Status, "OK")
	}

	if len(env.Result) != 50 {
		t.Fatalf("got %d submissions, want 50", len(env.Result))
	}

	first := env.Result[0]
	if first.ID != 394646323 {
		t.Errorf("ID = %d, want 394646323", first.ID)
	}

	if first.Verdict == nil {
		t.Fatalf("Verdict is nil")
	}

	if *first.Verdict != "WRONG_ANSWER" {
		t.Errorf("Verdict = %q, want %q", *first.Verdict, "WRONG_ANSWER")
	}

	if first.Author.Members == nil || len(first.Author.Members) == 0 {
		t.Fatalf("Author.Members is nil or empty")
	}

	if first.Author.Members[0].Handle != "daoquanglinh2k7" {
		t.Errorf("Handle = %q, want %q", first.Author.Members[0].Handle, "daoquanglinh2k7")
	}
}

func TestDecodeProblemset(t *testing.T) {
	env := decodeFixture[ProblemsetResult](t, "problemset_problems.json")

	if env.Status != "OK" {
		t.Errorf("Status = %q, want %q", env.Status, "OK")
	}

	if len(env.Result.Problems) != 11488 {
		t.Fatalf("got %d problems, want 11488", len(env.Result.Problems))
	}

	if len(env.Result.ProblemStatistics) != 11488 {
		t.Fatalf("got %d problem statistics, want 11488", len(env.Result.ProblemStatistics))
	}

	unrated := 0
	for _, p := range env.Result.Problems {
		if p.Rating == nil {
			unrated++
		}
	}
	if unrated != 294 {
		t.Errorf("got %d unrated problems, want 294", unrated)
	}
}

func TestDecodeFailedResponse(t *testing.T) {
	env := decodeFixture[[]User](t, "user_info_not_found.json")

	if env.Status != "FAILED" {
		t.Errorf("Status = %q, want %q", env.Status, "FAILED")
	}

	if env.Comment != "handles: User with handle no_such_user_xyz123 not found" {
		t.Errorf("Comment = %q, want %q", env.Comment, "handles: User with handle no_such_user_xyz123 not found")
	}

	if env.Result != nil {
		t.Errorf("Result = %v, want nil", env.Result)
	}
}
