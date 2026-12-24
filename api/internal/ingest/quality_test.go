package ingest

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoquanglinh2007/cf-coach/api/internal/store"
)

func strPtr(s string) *string { return &s }

// goodSub returns a submission that passes every rule.
// Each test case changes only the field it is testing.
func goodSub(id int64) store.Submission {
	return store.Submission{
		ID:        id,
		Handle:    "tourist",
		ProblemID: "1A",
		Verdict:   strPtr("OK"),
		Language:  "GNU G++17 7.3.0",
		CreatedAt: time.Unix(1700000000, 0),
	}
}

// with returns a copy of s after applying change to it.
func with(s store.Submission, change func(*store.Submission)) store.Submission {
	change(&s)
	return s
}

func TestCleanSubmissions(t *testing.T) {
	known := map[string]bool{"1A": true}

	tests := []struct {
		name         string
		rows         []store.Submission
		wantKept     []int64
		wantRejected map[string]int
	}{
		{
			name:         "all good",
			rows:         []store.Submission{goodSub(1), goodSub(2), goodSub(3)},
			wantKept:     []int64{1, 2, 3},
			wantRejected: map[string]int{},
		},
		{
			name:         "duplicate id keeps the first",
			rows:         []store.Submission{goodSub(5), goodSub(5), goodSub(6)},
			wantKept:     []int64{5, 6},
			wantRejected: map[string]int{reasonDuplicateID: 1},
		},
		{
			name:         "bad id",
			rows:         []store.Submission{goodSub(0)},
			wantKept:     []int64{},
			wantRejected: map[string]int{reasonBadID: 1},
		},
		{
			name: "unknown problem (gym)",
			rows: []store.Submission{
				with(goodSub(1), func(s *store.Submission) { s.ProblemID = "100001A" }),
			},
			wantKept:     []int64{},
			wantRejected: map[string]int{reasonUnknownProblem: 1},
		},
		{
			name: "bad verdict",
			rows: []store.Submission{
				with(goodSub(1), func(s *store.Submission) { s.Verdict = strPtr("NEW_THING") }),
			},
			wantKept:     []int64{},
			wantRejected: map[string]int{reasonBadVerdict: 1},
		},
		{
			name: "nil verdict is fine",
			rows: []store.Submission{
				with(goodSub(1), func(s *store.Submission) { s.Verdict = nil }),
			},
			wantKept:     []int64{1},
			wantRejected: map[string]int{},
		},
		{
			name: "empty language",
			rows: []store.Submission{
				with(goodSub(1), func(s *store.Submission) { s.Language = "" }),
			},
			wantKept:     []int64{},
			wantRejected: map[string]int{reasonBadLanguage: 1},
		},
		{
			name: "language longer than 64 characters",
			rows: []store.Submission{
				with(goodSub(1), func(s *store.Submission) { s.Language = strings.Repeat("x", 65) }),
			},
			wantKept:     []int64{},
			wantRejected: map[string]int{reasonBadLanguage: 1},
		},
		{
			name: "64 characters is fine",
			rows: []store.Submission{
				with(goodSub(1), func(s *store.Submission) { s.Language = strings.Repeat("x", 64) }),
			},
			wantKept:     []int64{1},
			wantRejected: map[string]int{},
		},
		{
			// 64 characters but 128 bytes: Postgres VARCHAR(64) counts characters.
			name: "64 non-ASCII characters is fine",
			rows: []store.Submission{
				with(goodSub(1), func(s *store.Submission) { s.Language = strings.Repeat("é", 64) }),
			},
			wantKept:     []int64{1},
			wantRejected: map[string]int{},
		},
		{
			name: "bad time",
			rows: []store.Submission{
				with(goodSub(1), func(s *store.Submission) { s.CreatedAt = time.Unix(0, 0) }),
			},
			wantKept:     []int64{},
			wantRejected: map[string]int{reasonBadTime: 1},
		},
		{
			name: "first reason wins",
			rows: []store.Submission{
				with(goodSub(1), func(s *store.Submission) {
					s.ProblemID = "100001A"
					s.Verdict = strPtr("NEW_THING")
				}),
			},
			wantKept:     []int64{},
			wantRejected: map[string]int{reasonUnknownProblem: 1},
		},
		{
			name: "duplicate of a bad row",
			rows: []store.Submission{
				with(goodSub(7), func(s *store.Submission) { s.ProblemID = "100001A" }),
				with(goodSub(7), func(s *store.Submission) { s.ProblemID = "100001A" }),
			},
			wantKept:     []int64{},
			wantRejected: map[string]int{reasonUnknownProblem: 1, reasonDuplicateID: 1},
		},
		{
			name: "good and bad mixed keep their order",
			rows: []store.Submission{
				goodSub(9),
				with(goodSub(8), func(s *store.Submission) { s.Verdict = strPtr("NEW_THING") }),
				goodSub(7),
			},
			wantKept:     []int64{9, 7},
			wantRejected: map[string]int{reasonBadVerdict: 1},
		},
		{
			name:         "no rows",
			rows:         nil,
			wantKept:     []int64{},
			wantRejected: map[string]int{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kept, rejected := cleanSubmissions(tt.rows, known)

			gotKept := make([]int64, 0, len(kept))
			for _, s := range kept {
				gotKept = append(gotKept, s.ID)
			}
			if !slices.Equal(gotKept, tt.wantKept) {
				t.Errorf("kept IDs = %v, want %v", gotKept, tt.wantKept)
			}
			if !maps.Equal(rejected, tt.wantRejected) {
				t.Errorf("rejected = %v, want %v", rejected, tt.wantRejected)
			}
			// Part C marshals this map into a NOT NULL JSONB column: it must never be nil.
			if rejected == nil {
				t.Error("rejected is nil, want an empty map")
			}
		})
	}
}
