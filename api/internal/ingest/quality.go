package ingest

import (
	"time"
	"unicode/utf8"

	"github.com/daoquanglinh2007/cf-coach/api/internal/store"
)

var validVerdicts = map[string]bool{
	"FAILED":                    true,
	"OK":                        true,
	"PARTIAL":                   true,
	"COMPILATION_ERROR":         true,
	"RUNTIME_ERROR":             true,
	"WRONG_ANSWER":              true,
	"PRESENTATION_ERROR":        true,
	"TIME_LIMIT_EXCEEDED":       true,
	"MEMORY_LIMIT_EXCEEDED":     true,
	"IDLENESS_LIMIT_EXCEEDED":   true,
	"SECURITY_VIOLATED":         true,
	"CRASHED":                   true,
	"INPUT_PREPARATION_CRASHED": true,
	"CHALLENGED":                true,
	"SKIPPED":                   true,
	"TESTING":                   true,
	"REJECTED":                  true,
	"SUBMITTED":                 true,
}

var minCreatedAt = time.Date(2010, 1, 1, 0, 0, 0, 0, time.UTC)

const (
	reasonDuplicateID    = "duplicate_id"
	reasonBadID          = "bad_id"
	reasonUnknownProblem = "unknown_problem"
	reasonBadVerdict     = "bad_verdict"
	reasonBadLanguage    = "bad_language"
	reasonBadTime        = "bad_time"
)

func cleanSubmissions(rows []store.Submission, known map[string]bool) ([]store.Submission, map[string]int) {
	kept := make([]store.Submission, 0, len(rows))
	rejected := make(map[string]int)
	seen := make(map[int64]bool, len(rows))

	for _, r := range rows {
		if seen[r.ID] {
			rejected[reasonDuplicateID]++
			continue
		}
		seen[r.ID] = true
		if r.ID <= 0 {
			rejected[reasonBadID]++
			continue
		}
		if !known[r.ProblemID] {
			rejected[reasonUnknownProblem]++
			continue
		}
		if r.Verdict != nil && !validVerdicts[*r.Verdict] {
			rejected[reasonBadVerdict]++
			continue
		}
		if r.Language == "" || utf8.RuneCountInString(r.Language) > 64 {
			rejected[reasonBadLanguage]++
			continue
		}
		if r.CreatedAt.Before(minCreatedAt) {
			rejected[reasonBadTime]++
			continue
		}

		kept = append(kept, r)
	}

	return kept, rejected
}
