package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/daoquanglinh2007/cf-coach/api/internal/mlclient"
	"github.com/daoquanglinh2007/cf-coach/api/internal/reccache"
	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"
)

const (
	defaultCount = 10
	maxCount     = 50
	maxTags      = 10
)

// Codeforces tags: lowercase letters, digits, spaces, "-" and "*special".
// No comma, so the joined tags in the cache key can't mean two things.
var tagRe = regexp.MustCompile(`^[a-z0-9 *-]{1,32}$`)

// Recommender is the part of *mlclient.Client the handler needs. Tests use a fake.
type Recommender interface {
	Recommend(ctx context.Context, handle string, count int, tags []string) (mlclient.Recommendations, error)
}

type RecommendedProblem struct {
	ProblemID string   `json:"problem_id"`
	Name      string   `json:"name"`
	Rating    *int32   `json:"rating"`
	Tags      []string `json:"tags"`
	URL       string   `json:"url"`
	PSolve    float32  `json:"p_solve"`
	Reason    string   `json:"reason"`
}

type RecommendationsResponse struct {
	Handle       string               `json:"handle"`
	Items        []RecommendedProblem `json:"items"`
	ModelVersion string               `json:"model_version"`
}

// parseCount reads ?count=. Empty means the default.
func parseCount(raw string) (int, bool) {
	if raw == "" {
		return defaultCount, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxCount {
		return 0, false
	}
	return n, true
}

// parseTags reads every ?tag=: lowercase, trimmed, empty ones dropped,
// sorted and unique.
func parseTags(raw []string) ([]string, bool) {
	tags := make([]string, 0, len(raw))
	for _, t := range raw {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" {
			continue
		}
		if !tagRe.MatchString(t) {
			return nil, false
		}
		tags = append(tags, t)
	}
	slices.Sort(tags)
	tags = slices.Compact(tags)
	if len(tags) > maxTags {
		return nil, false
	}
	return tags, true
}

func (s *Server) handleRecommendations(w http.ResponseWriter, r *http.Request) {
	handle, ok := normalizeHandle(chi.URLParam(r, "handle"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid handle")
		return
	}
	query := r.URL.Query()
	count, ok := parseCount(query.Get("count"))
	if !ok {
		writeError(w, http.StatusBadRequest, "count must be 1..50")
		return
	}
	tags, ok := parseTags(query["tag"])
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid tag")
		return
	}

	ctx := r.Context()
	key := reccache.Key(handle, count, tags)
	if resp, ok := s.cachedRecommendations(ctx, key); ok {
		s.logger.Info("recommendations cache hit", "key", key)
		w.Header().Set("X-Cache", "HIT")
		writeJSON(w, http.StatusOK, resp)
		return
	}
	s.logger.Info("recommendations cache miss", "key", key)

	recs, err := s.ml.Recommend(ctx, handle, count, tags)
	if err != nil {
		s.writeMLError(w, handle, err)
		return
	}

	resp, err := s.addProblemDetails(ctx, handle, recs)
	if err != nil {
		s.logger.Error("get problems", "handle", handle, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	s.cacheRecommendations(ctx, key, resp)
	w.Header().Set("X-Cache", "MISS")
	writeJSON(w, http.StatusOK, resp)
}

// cachedRecommendations returns the cached answer, or false on a miss. A
// Redis error or a broken value counts as a miss: the cache is only a speed-up.
func (s *Server) cachedRecommendations(ctx context.Context, key string) (RecommendationsResponse, bool) {
	var resp RecommendationsResponse
	data, err := s.rdb.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return resp, false
	} else if err != nil {
		s.logger.Warn("read recommendations cache", "key", key, "err", err)
		return resp, false
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		s.logger.Warn("decode recommendations cache", "key", key, "err", err)
		return resp, false
	}
	return resp, true
}

func (s *Server) cacheRecommendations(ctx context.Context, key string, resp RecommendationsResponse) {
	data, err := json.Marshal(resp)
	if err != nil {
		s.logger.Error("encode recommendations", "key", key, "err", err)
		return
	}
	if err := s.rdb.Set(ctx, key, data, reccache.TTL).Err(); err != nil {
		s.logger.Warn("write recommendations cache", "key", key, "err", err)
	}
}

// addProblemDetails adds name, rating, tags and link from PostgreSQL, and
// keeps the model's order.
func (s *Server) addProblemDetails(ctx context.Context, handle string, recs mlclient.Recommendations) (RecommendationsResponse, error) {
	ids := make([]string, 0, len(recs.Items))
	for _, it := range recs.Items {
		ids = append(ids, it.ProblemID)
	}
	rows, err := s.q.GetProblemsByIDs(ctx, ids)
	if err != nil {
		return RecommendationsResponse{}, err
	}
	byID := make(map[string]int, len(rows))
	for i, row := range rows {
		byID[row.ID] = i
	}

	items := make([]RecommendedProblem, 0, len(recs.Items))
	for _, it := range recs.Items {
		i, ok := byID[it.ProblemID]
		if !ok {
			return RecommendationsResponse{}, fmt.Errorf("problem %s is not in the problems table", it.ProblemID)
		}
		p := rows[i]
		items = append(items, RecommendedProblem{
			ProblemID: p.ID,
			Name:      p.Name,
			Rating:    p.Rating,
			Tags:      p.Tags,
			URL:       problemURL(p.ContestID, p.Idx),
			PSolve:    it.PSolve,
			Reason:    it.Reason,
		})
	}
	return RecommendationsResponse{Handle: handle, Items: items, ModelVersion: recs.ModelVersion}, nil
}

func problemURL(contestID int32, idx string) string {
	return fmt.Sprintf("https://codeforces.com/contest/%d/problem/%s", contestID, idx)
}

func (s *Server) writeMLError(w http.ResponseWriter, handle string, err error) {
	switch {
	case errors.Is(err, mlclient.ErrInvalidArgument):
		writeError(w, http.StatusBadRequest, "invalid request")
	case errors.Is(err, mlclient.ErrNotFound):
		writeError(w, http.StatusNotFound, "user not found")
	case errors.Is(err, mlclient.ErrNoRating):
		writeError(w, http.StatusUnprocessableEntity, "user has no rated contest yet")
	case errors.Is(err, mlclient.ErrUnavailable):
		s.logger.Warn("ml unavailable", "handle", handle, "err", err)
		writeError(w, http.StatusServiceUnavailable, "recommendations unavailable")
	default:
		s.logger.Error("recommend", "handle", handle, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}
