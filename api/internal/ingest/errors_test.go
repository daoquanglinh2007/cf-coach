package ingest

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/daoquanglinh2007/cf-coach/api/internal/codeforces"
)

func TestErrorCode(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		wantCode  string
		wantRetry bool
	}{
		{
			name:      "handle not found",
			err:       fmt.Errorf("fetch user info: %w", codeforces.ErrHandleNotFound),
			wantCode:  "handle_not_found",
			wantRetry: false,
		},
		{
			name:      "rate limited",
			err:       fmt.Errorf("fetch user submissions: %w", codeforces.ErrRateLimited),
			wantCode:  "rate_limited",
			wantRetry: true,
		},
		{
			name:      "codeforces unavailable",
			err:       fmt.Errorf("fetch user rating changes: %w", codeforces.ErrUnavailable),
			wantCode:  "codeforces_unavailable",
			wantRetry: true,
		},
		{
			name:      "invalid response",
			err:       fmt.Errorf("%w: user.info returned no users", codeforces.ErrInvalidResponse),
			wantCode:  "invalid_response",
			wantRetry: false,
		},
		{
			name:      "api error",
			err:       fmt.Errorf("fetch user info: %w", &codeforces.APIError{StatusCode: 400, Comment: "bad request"}),
			wantCode:  "invalid_response",
			wantRetry: false,
		},
		{
			name:      "deadline exceeded",
			err:       fmt.Errorf("begin: %w", context.DeadlineExceeded),
			wantCode:  "abandoned",
			wantRetry: true,
		},
		{
			name:      "canceled",
			err:       fmt.Errorf("insert submissions: %w", context.Canceled),
			wantCode:  "abandoned",
			wantRetry: true,
		},
		{
			// Two sentinels in one error: the earlier case in ErrorCode must win.
			name:      "unavailable beats deadline",
			err:       fmt.Errorf("%w: read body: %w", codeforces.ErrUnavailable, context.DeadlineExceeded),
			wantCode:  "codeforces_unavailable",
			wantRetry: true,
		},
		{
			name:      "anything else is a database error",
			err:       errors.New("mark user synced: column does not exist"),
			wantCode:  "database_error",
			wantRetry: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, retry := ErrorCode(tt.err)
			if code != tt.wantCode || retry != tt.wantRetry {
				t.Errorf("ErrorCode() = (%q, %v), want (%q, %v)", code, retry, tt.wantCode, tt.wantRetry)
			}
		})
	}
}
