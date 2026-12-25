package codeforces

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Limiter interface {
	Wait(ctx context.Context) error
}

type Client struct {
	baseURL     string
	http        *http.Client
	maxAttempts int
	backoff     time.Duration // wait before the first retry, then double it
	limiter     Limiter
}

func NewClient(baseURL string, limiter Limiter) *Client {
	return &Client{
		baseURL:     baseURL,
		http:        &http.Client{Timeout: 10 * time.Second},
		maxAttempts: 4,
		backoff:     1 * time.Second,
		limiter:     limiter,
	}
}

func classify(statusCode int, comment string) error {
	if strings.Contains(comment, "Call limit exceeded") {
		return ErrRateLimited
	}
	if strings.Contains(comment, "User with handle") && strings.Contains(comment, "not found") {
		return ErrHandleNotFound
	}
	if statusCode >= 500 {
		return fmt.Errorf("%w: status %d: %s", ErrUnavailable, statusCode, comment)
	}
	return &APIError{StatusCode: statusCode, Comment: comment}
}

func get[T any](ctx context.Context, c *Client, method string, params url.Values) (T, error) {
	var zero T
	if err := c.limiter.Wait(ctx); err != nil {
		return zero, err
	}

	reqURL := c.baseURL + "/" + method + "?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return zero, err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return zero, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return zero, fmt.Errorf("%w: read body: %w", ErrUnavailable, err)
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return zero, ErrRateLimited
	}

	var env Envelope[T]
	decodeErr := json.Unmarshal(body, &env)
	if decodeErr == nil && env.Status == "FAILED" {
		return zero, classify(resp.StatusCode, env.Comment)
	}
	if resp.StatusCode >= 500 {
		return zero, fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	}
	if decodeErr != nil {
		return zero, fmt.Errorf("%w: %w", ErrInvalidResponse, decodeErr)
	}
	if env.Status != "OK" {
		return zero, fmt.Errorf("%w: unexpected status %q", ErrInvalidResponse, env.Status)
	}

	return env.Result, nil
}

func getWithRetry[T any](ctx context.Context, c *Client, method string, params url.Values) (T, error) {
	var zero T
	var lastErr error
	wait := c.backoff

	for attempt := 1; attempt <= c.maxAttempts; attempt++ {
		result, err := get[T](ctx, c, method, params)
		if err == nil {
			return result, nil
		}
		lastErr = err
		if !isRetryable(err) {
			return zero, err
		}
		if attempt == c.maxAttempts {
			break
		}

		slog.Warn("codeforces request failed, retrying",
			"method", method, "attempt", attempt, "wait", wait, "error", err)

		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(wait):
		}
		wait *= 2
	}
	return zero, lastErr
}

func isRetryable(err error) bool {
	return errors.Is(err, ErrRateLimited) || errors.Is(err, ErrUnavailable)
}

func (c *Client) UserRating(ctx context.Context, handle string) ([]RatingChange, error) {
	params := url.Values{"handle": {handle}}
	return getWithRetry[[]RatingChange](ctx, c, "user.rating", params)
}

func (c *Client) UserInfo(ctx context.Context, handles []string) ([]User, error) {
	params := url.Values{"handles": {strings.Join(handles, ";")}}
	return getWithRetry[[]User](ctx, c, "user.info", params)
}

func (c *Client) UserStatus(ctx context.Context, handle string, from, count int) ([]Submission, error) {
	params := url.Values{
		"handle": {handle},
		"from":   {strconv.Itoa(from)},
		"count":  {strconv.Itoa(count)},
	}
	return getWithRetry[[]Submission](ctx, c, "user.status", params)
}

func (c *Client) ProblemsetProblems(ctx context.Context) (ProblemsetResult, error) {
	return getWithRetry[ProblemsetResult](ctx, c, "problemset.problems", url.Values{})
}

func (c *Client) UserRatedList(ctx context.Context, activeOnly bool) ([]User, error) {
	params := url.Values{
		"activeOnly":     {strconv.FormatBool(activeOnly)},
		"includeRetired": {"false"},
	}
	return getWithRetry[[]User](ctx, c, "user.ratedList", params)
}

func (c *Client) WithHTTPTimeout(d time.Duration) *Client {
	cp := *c
	cp.http = &http.Client{Timeout: d}
	return &cp
}
