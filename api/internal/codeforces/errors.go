package codeforces

import (
	"errors"
	"fmt"
)

var (
	ErrHandleNotFound  = errors.New("codeforces: handle not found")
	ErrRateLimited     = errors.New("codeforces: rate limited")
	ErrUnavailable     = errors.New("codeforces: service unavailable")
	ErrInvalidResponse = errors.New("codeforces: invalid response")
)

type APIError struct {
	StatusCode int
	Comment    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("codeforces: API error: status code %d, comment: %s", e.StatusCode, e.Comment)
}
