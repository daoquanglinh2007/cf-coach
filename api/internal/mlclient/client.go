// Package mlclient calls the Python model server (ml/, cfcoach_ml.serve)
// over gRPC.
package mlclient

import (
	"context"
	"errors"
	"fmt"
	"time"

	coachv1 "github.com/daoquanglinh2007/cf-coach/api/internal/gen/coach/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// DefaultTimeout is the deadline of every call.
const DefaultTimeout = 800 * time.Millisecond

var (
	ErrInvalidArgument = errors.New("mlclient: invalid argument")
	ErrNotFound        = errors.New("mlclient: handle not found")
	ErrNoRating        = errors.New("mlclient: no rated contest yet")
	ErrUnavailable     = errors.New("mlclient: model server unavailable")
)

type Recommendation struct {
	ProblemID string  `json:"problem_id"`
	PSolve    float32 `json:"p_solve"`
	Reason    string  `json:"reason"`
}

type Recommendations struct {
	Items        []Recommendation `json:"items"`
	ModelVersion string           `json:"model_version"`
}

type Client struct {
	conn    *grpc.ClientConn
	rpc     coachv1.CoachServiceClient
	timeout time.Duration
}

// New does not connect: the first call does. Extra options are for tests.
func New(addr string, opts ...grpc.DialOption) (*Client, error) {
	opts = append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	}, opts...)
	conn, err := grpc.NewClient(addr, opts...)
	if err != nil {
		return nil, fmt.Errorf("mlclient: new client for %q: %w", addr, err)
	}
	return &Client{
		conn:    conn,
		rpc:     coachv1.NewCoachServiceClient(conn),
		timeout: DefaultTimeout,
	}, nil
}

func (c *Client) Close() error {
	return c.conn.Close()
}

// Recommend asks for count problems (0 means the server's default, 10).
// tags may be nil.
func (c *Client) Recommend(ctx context.Context, handle string, count int, tags []string) (Recommendations, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	resp, err := c.rpc.Recommend(ctx, &coachv1.RecommendRequest{
		Handle: handle,
		Count:  int32(count),
		Tags:   tags,
	})
	if err != nil {
		return Recommendations{}, convert(err)
	}

	items := make([]Recommendation, 0, len(resp.GetItems()))
	for _, it := range resp.GetItems() {
		items = append(items, Recommendation{
			ProblemID: it.GetProblemId(),
			PSolve:    it.GetPSolve(),
			Reason:    it.GetReason(),
		})
	}
	return Recommendations{Items: items, ModelVersion: resp.GetModelVersion()}, nil
}

// PredictSolve returns p(solve) per problem id. Unknown and unrated ids are
// not in the map.
func (c *Client) PredictSolve(ctx context.Context, handle string, problemIDs []string) (map[string]float32, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	resp, err := c.rpc.PredictSolve(ctx, &coachv1.PredictSolveRequest{
		Handle:     handle,
		ProblemIds: problemIDs,
	})
	if err != nil {
		return nil, convert(err)
	}
	return resp.GetPSolve(), nil
}

// convert turns a gRPC status into one of our errors and keeps the original
// inside, so status.Code(err) still works.
func convert(err error) error {
	switch status.Code(err) {
	case codes.InvalidArgument:
		return fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	case codes.NotFound:
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case codes.FailedPrecondition:
		return fmt.Errorf("%w: %w", ErrNoRating, err)
	case codes.Unavailable, codes.DeadlineExceeded:
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return fmt.Errorf("mlclient: %w", err)
}
