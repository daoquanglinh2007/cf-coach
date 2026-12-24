package ingest

import (
	"strconv"
	"strings"
	"time"

	"github.com/daoquanglinh2007/cf-coach/api/internal/codeforces"
	"github.com/daoquanglinh2007/cf-coach/api/internal/store"
)

func int32Ptr(p *int) *int32 {
	if p == nil {
		return nil
	}
	result := int32(*p)
	return &result
}

func problemID(contestID int, index string) string {
	return strconv.Itoa(contestID) + index
}

func toUserParams(u codeforces.User) store.UpsertUserParams {
	return store.UpsertUserParams{
		Handle:        strings.ToLower(u.Handle),
		DisplayHandle: u.Handle,
		Rating:        int32Ptr(u.Rating),
		MaxRating:     int32Ptr(u.MaxRating),
	}
}

func toRatingRows(handle string, changes []codeforces.RatingChange) []store.RatingHistory {
	rows := make([]store.RatingHistory, 0, len(changes))
	for _, c := range changes {
		rows = append(rows, store.RatingHistory{
			Handle:    handle,
			ContestID: int32(c.ContestID),
			OldRating: int32(c.OldRating),
			NewRating: int32(c.NewRating),
			ChangedAt: time.Unix(c.RatingUpdateTimeSeconds, 0),
		})
	}
	return rows
}

func toSubmissionRows(handle string, submissions []codeforces.Submission) []store.Submission {
	rows := make([]store.Submission, 0, len(submissions))
	for _, s := range submissions {
		rows = append(rows, store.Submission{
			ID:        s.ID,
			Handle:    handle,
			ProblemID: problemID(s.Problem.ContestID, s.Problem.Index),
			Verdict:   s.Verdict,
			Language:  s.ProgrammingLanguage,
			CreatedAt: time.Unix(s.CreationTimeSeconds, 0),
		})
	}
	return rows
}

func toProblemRows(res codeforces.ProblemsetResult) []store.Problem {
	solved := make(map[string]int32, len(res.ProblemStatistics))
	for _, st := range res.ProblemStatistics {
		solved[problemID(st.ContestID, st.Index)] = int32(st.SolvedCount)
	}

	rows := make([]store.Problem, 0, len(res.Problems))
	for _, p := range res.Problems {
		id := problemID(p.ContestID, p.Index)

		tags := p.Tags
		if tags == nil {
			tags = []string{}
		}

		var solvedCount *int32
		if n, ok := solved[id]; ok {
			solvedCount = &n
		}

		rows = append(rows, store.Problem{
			ID:          id,
			ContestID:   int32(p.ContestID),
			Idx:         p.Index,
			Name:        p.Name,
			Rating:      int32Ptr(p.Rating),
			Tags:        tags,
			SolvedCount: solvedCount,
		})
	}
	return rows
}
