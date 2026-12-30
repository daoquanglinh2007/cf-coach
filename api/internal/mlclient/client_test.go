package mlclient

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	coachv1 "github.com/daoquanglinh2007/cf-coach/api/internal/gen/coach/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// fakeCoach is the server side of the tests. It waits delay, then returns err
// or a fixed answer. It saves what it received.
type fakeCoach struct {
	coachv1.UnimplementedCoachServiceServer
	delay time.Duration
	err   error

	got      *coachv1.RecommendRequest
	timeLeft time.Duration // time until the deadline, as the server saw it
}

func (f *fakeCoach) Recommend(ctx context.Context, req *coachv1.RecommendRequest) (*coachv1.RecommendResponse, error) {
	f.got = req
	if deadline, ok := ctx.Deadline(); ok {
		f.timeLeft = time.Until(deadline)
	}
	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if f.err != nil {
		return nil, f.err
	}
	return &coachv1.RecommendResponse{
		Items: []*coachv1.Recommendation{
			{ProblemId: "2129B", PSolve: 0.95, Reason: "Weak tag: data structures (89% solve rate)"},
			{ProblemId: "704A", PSolve: 0.94, Reason: "Rated 2100, +31 from your 2069"},
		},
		ModelVersion: "dc3231b57cd6",
	}, nil
}

func (f *fakeCoach) PredictSolve(ctx context.Context, req *coachv1.PredictSolveRequest) (*coachv1.PredictSolveResponse, error) {
	return &coachv1.PredictSolveResponse{PSolve: map[string]float32{"1A": 0.97}}, nil
}

// startFake runs fake on an in-memory listener and returns a Client for it.
func startFake(t *testing.T, fake *fakeCoach) *Client {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	coachv1.RegisterCoachServiceServer(srv, fake)
	go srv.Serve(lis)
	t.Cleanup(srv.Stop)

	dial := func(ctx context.Context, _ string) (net.Conn, error) {
		return lis.DialContext(ctx)
	}
	c, err := New("passthrough:///bufnet", grpc.WithContextDialer(dial))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestRecommendSuccess(t *testing.T) {
	fake := &fakeCoach{}
	c := startFake(t, fake)

	got, err := c.Recommend(context.Background(), "veshh", 2, []string{"dp"})
	if err != nil {
		t.Fatalf("Recommend: %v", err)
	}
	if len(got.Items) != 2 || got.Items[0].ProblemID != "2129B" || got.Items[1].PSolve != 0.94 {
		t.Errorf("items = %+v", got.Items)
	}
	if got.ModelVersion != "dc3231b57cd6" {
		t.Errorf("model version = %q", got.ModelVersion)
	}
	if fake.got.GetHandle() != "veshh" || fake.got.GetCount() != 2 || len(fake.got.GetTags()) != 1 {
		t.Errorf("server got %v", fake.got)
	}
	if fake.timeLeft <= 700*time.Millisecond || fake.timeLeft > DefaultTimeout {
		t.Errorf("server saw %v until the deadline, want about 800ms", fake.timeLeft)
	}
}

func TestRecommendTimeout(t *testing.T) {
	c := startFake(t, &fakeCoach{delay: 2 * time.Second})
	c.timeout = 50 * time.Millisecond

	start := time.Now()
	_, err := c.Recommend(context.Background(), "veshh", 10, nil)
	elapsed := time.Since(start)

	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v, want ErrUnavailable", err)
	}
	if status.Code(err) != codes.DeadlineExceeded {
		t.Errorf("code = %v, want DeadlineExceeded", status.Code(err))
	}
	if elapsed > time.Second {
		t.Errorf("took %v, the deadline did not stop the call", elapsed)
	}
}

func TestRecommendErrors(t *testing.T) {
	tests := []struct {
		code codes.Code
		want error
	}{
		{codes.InvalidArgument, ErrInvalidArgument},
		{codes.NotFound, ErrNotFound},
		{codes.FailedPrecondition, ErrNoRating},
		{codes.Unavailable, ErrUnavailable},
		{codes.Internal, nil},
	}
	for _, tt := range tests {
		t.Run(tt.code.String(), func(t *testing.T) {
			c := startFake(t, &fakeCoach{err: status.Error(tt.code, "from the fake")})

			_, err := c.Recommend(context.Background(), "veshh", 10, nil)
			if err == nil {
				t.Fatal("err = nil")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if status.Code(err) != tt.code {
				t.Errorf("code = %v, want %v", status.Code(err), tt.code)
			}
		})
	}
}

func TestServerNotRunning(t *testing.T) {
	c, err := New("localhost:1") // nothing listens on port 1
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { c.Close() })

	_, err = c.Recommend(context.Background(), "veshh", 10, nil)
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v, want ErrUnavailable", err)
	}
}

func TestPredictSolve(t *testing.T) {
	c := startFake(t, &fakeCoach{})

	got, err := c.PredictSolve(context.Background(), "veshh", []string{"1A", "999999Z"})
	if err != nil {
		t.Fatalf("PredictSolve: %v", err)
	}
	if len(got) != 1 || got["1A"] != 0.97 {
		t.Errorf("got %v, want map[1A:0.97]", got)
	}
}

// TestLiveServer calls the real Python server. Run it with:
// make ml (in another terminal), then ML_LIVE=1 go test -run Live -v ./internal/mlclient
func TestLiveServer(t *testing.T) {
	if os.Getenv("ML_LIVE") == "" {
		t.Skip("set ML_LIVE=1 and start make ml to run this")
	}
	addr := os.Getenv("ML_ADDR")
	if addr == "" {
		addr = "localhost:50051"
	}
	c, err := New(addr)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { c.Close() })

	start := time.Now()
	got, err := c.Recommend(context.Background(), "veshh", 3, nil)
	if err != nil {
		t.Fatalf("Recommend: %v", err)
	}
	t.Logf("%d items in %v, model %s", len(got.Items), time.Since(start), got.ModelVersion)
	for _, it := range got.Items {
		t.Logf("%-6s %.3f  %s", it.ProblemID, it.PSolve, it.Reason)
	}

	_, err = c.Recommend(context.Background(), "no_such_user_xyz", 3, nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown handle: err = %v, want ErrNotFound", err)
	}
}
