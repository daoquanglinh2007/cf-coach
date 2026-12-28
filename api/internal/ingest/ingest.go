package ingest

import (
	"context"
	"fmt"
	"strings"

	"github.com/daoquanglinh2007/cf-coach/api/internal/codeforces"
	"github.com/daoquanglinh2007/cf-coach/api/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	pageSize = 1000
)

type Ingester struct {
	pool *pgxpool.Pool
	q    *store.Queries
	cf   *codeforces.Client
}

type SyncResult struct {
	NewSubmissions int64
	Rejected       map[string]int
}

func New(pool *pgxpool.Pool, client *codeforces.Client) *Ingester {
	return &Ingester{
		pool: pool,
		q:    store.New(pool),
		cf:   client,
	}
}

func (in *Ingester) RefreshProblems(ctx context.Context) error {
	res, err := in.cf.ProblemsetProblems(ctx)
	if err != nil {
		return fmt.Errorf("fetch problemset: %w", err)
	}
	rows := toProblemRows(res)

	tx, err := in.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := store.UpsertProblems(ctx, tx, rows); err != nil {
		return fmt.Errorf("upsert problems: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

func (in *Ingester) SyncUser(ctx context.Context, handle string) (SyncResult, error) {
	handle = strings.ToLower(handle)
	ids, err := in.q.ListProblemIDs(ctx)
	if err != nil {
		return SyncResult{}, fmt.Errorf("list problem ids: %w", err)
	}
	if len(ids) == 0 {
		return SyncResult{}, fmt.Errorf("problems table is empty; run refresh_problems first")
	}

	users, err := in.cf.UserInfo(ctx, []string{handle})
	if err != nil {
		return SyncResult{}, fmt.Errorf("fetch user info: %w", err)
	}
	if len(users) == 0 {
		return SyncResult{}, fmt.Errorf("%w: user.info returned no users", codeforces.ErrInvalidResponse)
	}
	user := users[0]
	ratings, err := in.cf.UserRating(ctx, handle)
	if err != nil {
		return SyncResult{}, fmt.Errorf("fetch user rating changes: %w", err)
	}
	latest, err := in.q.LatestSubmissionsID(ctx, handle)
	if err != nil {
		return SyncResult{}, fmt.Errorf("fetch latest submissions ID: %w", err)
	}
	done := false
	newSubs := []codeforces.Submission{}
	for from := 1; ; from += pageSize {
		subs, err := in.cf.UserStatus(ctx, handle, from, pageSize)
		if err != nil {
			return SyncResult{}, fmt.Errorf("fetch user submissions: %w", err)
		}
		for _, sub := range subs {
			if sub.ID <= latest {
				done = true
				break
			}
			newSubs = append(newSubs, sub)
		}
		if done || len(subs) < pageSize {
			break
		}
	}

	known := make(map[string]bool, len(ids))
	for _, id := range ids {
		known[id] = true
	}
	subRows, rejected := cleanSubmissions(toSubmissionRows(handle, newSubs), known)

	tx, err := in.pool.Begin(ctx)
	if err != nil {
		return SyncResult{}, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx)

	qtx := in.q.WithTx(tx)
	if _, err = qtx.UpsertUser(ctx, toUserParams(user)); err != nil {
		return SyncResult{}, fmt.Errorf("upsert user: %w", err)
	}
	if _, err = store.InsertRatingChanges(ctx, tx, toRatingRows(handle, ratings)); err != nil {
		return SyncResult{}, fmt.Errorf("insert rating changes: %w", err)
	}
	n, err := store.InsertSubmissions(ctx, tx, subRows)
	if err != nil {
		return SyncResult{}, fmt.Errorf("insert submissions: %w", err)
	}
	if err = qtx.RebuildAttempts(ctx, handle); err != nil {
		return SyncResult{}, fmt.Errorf("rebuild attempts: %w", err)
	}
	if err = qtx.MarkUserSynced(ctx, handle); err != nil {
		return SyncResult{}, fmt.Errorf("mark user synced: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return SyncResult{}, fmt.Errorf("commit: %w", err)
	}
	return SyncResult{NewSubmissions: n, Rejected: rejected}, nil
}
