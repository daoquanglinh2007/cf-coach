package httpapi

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/daoquanglinh2007/cf-coach/api/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

const (
	defaultK = 5
	// The HNSW scan returns at most hnsw.ef_search (40) rows, and one of
	// them is the problem itself, so k must stay well under 39.
	maxK = 20
)

// The same rule as the CHECK on problems.id.
var problemIDRe = regexp.MustCompile(`^[1-9][0-9]{0,5}[A-Z][0-9]?$`)

type SimilarProblem struct {
	ProblemID  string   `json:"problem_id"`
	Name       string   `json:"name"`
	Rating     *int32   `json:"rating"`
	Tags       []string `json:"tags"`
	URL        string   `json:"url"`
	Similarity float64  `json:"similarity"`
}

type SimilarResponse struct {
	ProblemID string           `json:"problem_id"`
	Items     []SimilarProblem `json:"items"`
}

// parseK reads ?k=. Empty means the default.
func parseK(raw string) (int, bool) {
	if raw == "" {
		return defaultK, true
	}
	k, err := strconv.Atoi(raw)
	if err != nil || k < 1 || k > maxK {
		return 0, false
	}
	return k, true
}

func (s *Server) handleSimilar(w http.ResponseWriter, r *http.Request) {
	id := strings.ToUpper(strings.TrimSpace(chi.URLParam(r, "id")))
	if !problemIDRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid problem id")
		return
	}
	k, ok := parseK(r.URL.Query().Get("k"))
	if !ok {
		writeError(w, http.StatusBadRequest, "k must be 1..20")
		return
	}

	ctx := r.Context()
	embedding, err := s.q.GetProblemEmbedding(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "problem not found")
		return
	} else if err != nil {
		s.logger.Error("get problem embedding", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if embedding == nil {
		// A new problem from refresh_problems, before the embedding job ran.
		writeError(w, http.StatusUnprocessableEntity, "problem has no embedding yet")
		return
	}

	rows, err := s.q.ListSimilarProblems(ctx, store.ListSimilarProblemsParams{
		Embedding: *embedding,
		ID:        id,
		K:         int32(k),
	})
	if err != nil {
		s.logger.Error("list similar problems", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	items := make([]SimilarProblem, 0, len(rows))
	for _, row := range rows {
		items = append(items, SimilarProblem{
			ProblemID:  row.ID,
			Name:       row.Name,
			Rating:     row.Rating,
			Tags:       row.Tags,
			URL:        problemURL(row.ContestID, row.Idx),
			Similarity: 1 - row.Distance, // <=> is cosine distance
		})
	}
	writeJSON(w, http.StatusOK, SimilarResponse{ProblemID: id, Items: items})
}
