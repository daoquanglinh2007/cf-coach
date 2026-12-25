package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

type TagStat struct {
	Tag       string  `json:"tag"`
	Attempted int64   `json:"attempted"`
	Solved    int64   `json:"solved"`
	SolveRate float64 `json:"solve_rate"`
}

type ProfileResponse struct {
	Handle        string     `json:"handle"`
	DisplayHandle string     `json:"display_handle"`
	Rating        *int32     `json:"rating"`
	MaxRating     *int32     `json:"max_rating"`
	LastSyncedAt  *time.Time `json:"last_synced_at,omitempty"`
	Attempted     int64      `json:"attempted"`
	Solved        int64      `json:"solved"`
	Tags          []TagStat  `json:"tags"`
}

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	handle, ok := normalizeHandle(chi.URLParam(r, "handle"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid handle")
		return
	}

	ctx := r.Context()
	user, err := s.q.GetUser(ctx, handle)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "user not found")
		return
	} else if err != nil {
		s.logger.Error("get user", "handle", handle, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	totals, err := s.q.GetAttemptTotals(ctx, handle)
	if err != nil {
		s.logger.Error("get attempt totals", "handle", handle, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	rows, err := s.q.ListTagStats(ctx, handle)
	if err != nil {
		s.logger.Error("list tag stats", "handle", handle, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	tags := make([]TagStat, 0, len(rows))
	for _, row := range rows {
		tags = append(tags, TagStat{
			Tag:       row.Tag,
			Attempted: row.Attempted,
			Solved:    row.Solved,
			SolveRate: float64(row.Solved) / float64(row.Attempted), // Attempted ≥ 1 for every row
		})
	}

	writeJSON(w, http.StatusOK, ProfileResponse{
		Handle:        user.Handle,
		DisplayHandle: user.DisplayHandle,
		Rating:        user.Rating,
		MaxRating:     user.MaxRating,
		LastSyncedAt:  user.LastSyncedAt,
		Attempted:     totals.Attempted,
		Solved:        totals.Solved,
		Tags:          tags,
	})
}
