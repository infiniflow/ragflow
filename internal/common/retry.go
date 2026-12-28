//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

// Package common — generic retry utility with exponential backoff.
//
// RetryWithBackoff calls fn up to maxRetries+1 times (one initial
// attempt + maxRetries retries), sleeping delay*2^attempt between
// failures (capped at 1 minute). The sleep honours ctx cancellation.
//
// maxRetries <= 0 yields a single attempt (no retries).
// initialDelay <= 0 results in no delay between retries.
//
// Usage:
//
//	err := RetryWithBackoff(ctx, 3, 2*time.Second, func() error {
//	    return someFailableOperation()
//	})

package common

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultRetryMax is the default number of retries (3).
	DefaultRetryMax = 3
	// DefaultRetryDelay is the initial backoff delay (2s).
	DefaultRetryDelay = 2 * time.Second
)

// RetryWithBackoff retries fn on error with exponential backoff.
// Returns nil on the first successful attempt. Returns the last
// error wrapped with the retry count when all attempts fail.
//
// An optional shouldRetry predicate lets callers abort on
// non-transient errors: when supplied and it returns false for a
// given error, RetryWithBackoff stops immediately and returns that
// error without further backoff. A nil predicate (or a nil function
// in the slice) retries on every error, preserving the original
// behavior.
func RetryWithBackoff(ctx context.Context, maxRetries int, initialDelay time.Duration, fn func() error, shouldRetry ...func(error) bool) error {
	if maxRetries <= 0 {
		return fn()
	}
	canRetry := func(err error) bool {
		if len(shouldRetry) == 0 || shouldRetry[0] == nil {
			return true
		}
		return shouldRetry[0](err)
	}
	if initialDelay < 0 {
		initialDelay = 0
	}
	delay := initialDelay
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		lastErr = err
		if !canRetry(err) {
			return err
		}
		if attempt == maxRetries {
			break
		}
		wait := delay
		if retryAfter, ok := RetryAfter(err); ok && retryAfter > wait {
			wait = retryAfter
			if wait > maxRetryAfterDelay {
				wait = maxRetryAfterDelay
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		// Recompute the next delay from the normalized initial delay through the
		// shared capped primitive, replacing the previous inline doubling so all
		// retry loops converge on one backoff implementation. The curve matches
		// the prior delay *= 2 clamped at 1 minute.
		delay = ExponentialBackoff(initialDelay, time.Minute, attempt+2)
	}
	return fmt.Errorf("failed after %d retries: %w", maxRetries, lastErr)
}

const maxRetryAfterDelay = 5 * time.Minute

var (
	statusCodePattern      = regexp.MustCompile(`(?i)\b(?:status|http)\s*(?:code)?\s*[:=]?\s*(\d{3})\b`)
	errorCodePattern       = regexp.MustCompile(`(?i)\berror\s*[:=]\s*(\d{3})\b`)
	retryAfterColonPattern = regexp.MustCompile(`(?i)retry[-_ ]?after["']?\s*[:=]\s*["']?(\d+)`)
	retryAfterSpacePattern = regexp.MustCompile(`(?i)retry[-_ ]?after\s+(\d+)\s*(?:s|sec|secs|second|seconds)?\b`)
)

type httpStatusCarrier interface {
	HTTPStatus() int
}

type retryAfterCarrier interface {
	RetryAfterDuration() time.Duration
}

// ErrorHTTPStatus extracts an HTTP status code from a typed provider error or
// from the error text ("status 429", "API error: 429", ...).
func ErrorHTTPStatus(err error) (int, bool) {
	if err == nil {
		return 0, false
	}
	var carrier httpStatusCarrier
	if errors.As(err, &carrier) {
		if status := carrier.HTTPStatus(); status > 0 {
			return status, true
		}
	}
	message := err.Error()
	for _, pattern := range []*regexp.Regexp{statusCodePattern, errorCodePattern} {
		match := pattern.FindStringSubmatch(message)
		if len(match) != 2 {
			continue
		}
		status, convErr := strconv.Atoi(match[1])
		if convErr == nil && status >= 100 && status <= 599 {
			return status, true
		}
	}
	return 0, false
}

// IsRateLimitError reports whether err is a provider rate-limit or overload
// response (429, 529, or a recognizable rate-limit message).
func IsRateLimitError(err error) bool {
	if err == nil {
		return false
	}
	if status, ok := ErrorHTTPStatus(err); ok {
		return status == 429 || status == 529
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{
		"too many requests",
		"rate limit",
		"rate_limited",
		"ratelimit",
		"tpm limit",
		"rpm limit",
		"overloaded",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// RetryAfter extracts a provider Retry-After hint from a typed error or its
// text form (seconds or an HTTP date rendered by a driver).
func RetryAfter(err error) (time.Duration, bool) {
	if err == nil {
		return 0, false
	}
	var carrier retryAfterCarrier
	if errors.As(err, &carrier) {
		if delay := carrier.RetryAfterDuration(); delay > 0 {
			return delay, true
		}
	}
	message := err.Error()
	for _, pattern := range []*regexp.Regexp{retryAfterColonPattern, retryAfterSpacePattern} {
		match := pattern.FindStringSubmatch(message)
		if len(match) != 2 {
			continue
		}
		seconds, convErr := strconv.Atoi(match[1])
		if convErr == nil && seconds > 0 {
			return time.Duration(seconds) * time.Second, true
		}
	}
	return 0, false
}

// IsTransientError reports whether err is a transient provider failure worth
// retrying, as opposed to a permanent configuration/client error. It is the
// shared shouldRetry predicate for provider HTTP calls.
//
// Classification:
//   - context.Canceled: permanent (caller cancelled; do not retry)
//   - context.DeadlineExceeded: transient (a slow provider can succeed on retry)
//   - an embedded HTTP status parsed from the error message: 5xx and 429 are
//     transient (server / rate limit); other 4xx are permanent (auth, unknown
//     model, invalid request)
//   - anything else (network reset, connection refused, timeout): transient
//
// Provider drivers surface HTTP statuses as "API request failed with status
// <code>: <body>" (see BaseModel.doRequest), so parsing that prefix is enough.
func IsTransientError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if status, ok := ErrorHTTPStatus(err); ok {
		if status >= 500 || status == 429 || status == 529 {
			return true
		}
		if status >= 400 {
			return false
		}
	}
	// No recognizable permanent marker: treat as transient (network, timeout).
	return true
}

// ExponentialBackoff returns the capped exponential backoff duration for a
// 1-indexed attempt: base * 2^(attempt-1), clamped to max. It never returns a
// value larger than max, so callers cannot accidentally let the delay grow
// without bound under a high attempt count (the bug previously present in the
// agent tool-invoke retry loop). attempt < 1 is treated as 1 (so the first
// attempt uses base). A base <= 0 or a max of 0 yields 0.
//
// The result is saturated rather than allowed to overflow: doubling a duration
// near the int64 nanosecond ceiling wraps to a negative value, which would also
// defeat the >max check. When that happens (or when base already exceeds max)
// the function returns max instead.
func ExponentialBackoff(base, max time.Duration, attempt int) time.Duration {
	if base <= 0 {
		return 0
	}
	if attempt < 1 {
		attempt = 1
	}
	if base > max {
		return max
	}
	d := base
	for i := 1; i < attempt; i++ {
		d *= 2
		if d < 0 || d > max {
			return max
		}
	}
	if d > max {
		return max
	}
	return d
}
