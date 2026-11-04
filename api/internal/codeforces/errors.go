package codeforces

import (
	"errors"
	"strconv"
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
	// return a message containing both fields
	return "codeforces: API error: status code " + strconv.Itoa(e.StatusCode) + ", comment: " + e.Comment
}
