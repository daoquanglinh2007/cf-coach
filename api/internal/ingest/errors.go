package ingest

import (
	"context"
	"errors"

	"github.com/daoquanglinh2007/cf-coach/api/internal/codeforces"
)

func ErrorCode(err error) (string, bool) {
	var apiErr *codeforces.APIError

	if errors.Is(err, codeforces.ErrHandleNotFound) {
		return "handle_not_found", false
	}
	if errors.Is(err, codeforces.ErrRateLimited) {
		return "rate_limited", true
	}
	if errors.Is(err, codeforces.ErrUnavailable) {
		return "codeforces_unavailable", true
	}
	if errors.Is(err, codeforces.ErrInvalidResponse) || errors.As(err, &apiErr) {
		return "invalid_response", false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "abandoned", true
	}
	return "database_error", true
}
