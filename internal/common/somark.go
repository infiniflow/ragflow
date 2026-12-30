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

package common

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	mathrand "math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.uber.org/zap"
)

// The SoMark request handling shared by the DeepDoc parser path and the SoMark
// model driver: task submission with retries, and the meaning of a refusal.

const (
	// SoMarkSubmitBudget bounds one submission, its uploads and retries together.
	// SoMark takes files up to 200 MB, so it leaves time to upload one.
	SoMarkSubmitBudget = 10 * time.Minute
	// maxSoMarkSubmitFailures caps consecutive failures that are not rate
	// limits, so that a broken endpoint does not use up the whole budget.
	maxSoMarkSubmitFailures = 5
	maxSoMarkRetryDelay     = 10 * time.Second
	maxSoMarkErrorMessage   = 1024
)

// SoMarkRetryDelay is the wait before the first retry; it doubles up to 10s.
// It is a variable only so tests can shorten it.
var SoMarkRetryDelay = time.Second

// SoMarkOXRBaseURLs are the addresses of the OXR Free API, SoMark's service
// without an account for small files: in mainland China and outside it. It is a
// variable only so tests can use a server of their own.
var SoMarkOXRBaseURLs = []string{"https://free-oxr.somark.cn/api/v1", "https://free-oxr.somark.ai/api/v1"}

// SoMarkOXRBaseURL returns the OXR Free API that address is on the host of, or "".
func SoMarkOXRBaseURL(address string) string {
	configured, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return ""
	}
	for _, baseURL := range SoMarkOXRBaseURLs {
		if oxr, err := url.Parse(baseURL); err == nil && strings.EqualFold(configured.Hostname(), oxr.Hostname()) {
			return baseURL
		}
	}
	return ""
}

// SoMarkIsOXR reports whether address is on the host of the OXR Free API.
func SoMarkIsOXR(address string) bool { return SoMarkOXRBaseURL(address) != "" }

// SoMarkEndpoint returns the address and credential to send requests with. The
// OXR Free API takes no credential, so one configured with it is dropped.
func SoMarkEndpoint(baseURL, credential string) (string, string) {
	if oxr := SoMarkOXRBaseURL(baseURL); oxr != "" {
		return oxr, ""
	}
	return baseURL, credential
}

// SoMarkError is a request SoMark answered with a refusal or a failure.
type SoMarkError struct {
	Status int    // HTTP status
	Code   int    // business code, 0 when the answer carries none
	Reason string // data.reason, the stable cause of a 401 or 403
	// Message is the server's own text. It is localized, so Error leaves it
	// out; callers that want it add it themselves.
	Message string
}

func (e *SoMarkError) Error() string {
	var details []string
	if e.Status != 0 && e.Status != http.StatusOK {
		details = append(details, fmt.Sprintf("HTTP %d", e.Status))
	}
	if e.Code != 0 {
		details = append(details, fmt.Sprintf("provider error code=%d", e.Code))
	}
	if e.Reason != "" {
		details = append(details, "reason="+e.Reason)
	}
	verb := "rejected"
	if e.Status >= http.StatusInternalServerError {
		verb = "failed"
	}
	text := fmt.Sprintf("API request %s (%s)", verb, strings.Join(details, ", "))
	if hint := SoMarkHint(e.Status, e.Code, e.Reason); hint != "" {
		text += ": " + hint
	}
	return text
}

// RateLimited reports whether SoMark is only busy: the request may be repeated
// for as long as the caller can wait.
func (e *SoMarkError) RateLimited() bool {
	return e.Status == http.StatusTooManyRequests || e.Code == 1101 || e.Code == 1124
}

// What the user can do about a refusal, by its reason, its business code and
// its HTTP status.
var (
	soMarkReasonHints = map[string]string{
		"key_without_project":  "the API key is not bound to a project; choose one for it in the SoMark workbench",
		"project_unavailable":  "the project of the API key is no longer available; use another API key",
		"multiple_credentials": "a request can carry only one credential",
		"invalid_token":        "the credential was rejected; check the SoMark API key, or sign in to SoMark again",
	}
	soMarkCodeHints = map[int]string{
		1101: "SoMark is busy (rate limit); retry later",
		1124: "SoMark is busy (concurrency limit); retry later",
		1102: "parsing timed out on the server",
		1104: "unsupported file type",
		1105: "invalid parameter or unknown task",
		1106: "invalid parameter or unknown task",
		1133: "invalid parameter or unknown task",
		1107: "invalid or missing API key; check the SoMark API key",
		1108: "insufficient page balance; top up in the SoMark workbench",
		1123: "insufficient page balance; top up in the SoMark workbench",
		1118: "file too large",
		1132: "file too large",
		1137: "parsing failed",
	}
	soMarkStatusHints = map[int]string{
		http.StatusUnauthorized:    "the credential was rejected; check the SoMark API key",
		http.StatusForbidden:       "the credential was rejected; check the SoMark API key",
		http.StatusTooManyRequests: "SoMark is busy (rate limit); retry later",
	}
)

// SoMarkHint says what the user can do about a refusal, or "" when there is
// nothing to add. The reason is more precise than the code, so it wins.
func SoMarkHint(status, code int, reason string) string {
	if hint := soMarkReasonHints[reason]; hint != "" {
		return hint
	}
	if hint := soMarkCodeHints[code]; hint != "" {
		return hint
	}
	return soMarkStatusHints[status]
}

// NewSoMarkError reads a refusal from a response. A body that is not JSON is
// kept as the message.
func NewSoMarkError(status int, body []byte) *SoMarkError {
	e := &SoMarkError{Status: status}
	var payload struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Reason  string          `json:"reason"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		e.Message = strings.TrimSpace(string(body))
		if len(e.Message) > maxSoMarkErrorMessage {
			e.Message = e.Message[:maxSoMarkErrorMessage] + "..."
		}
		return e
	}
	e.Code, e.Message, e.Reason = payload.Code, payload.Message, payload.Reason
	var data struct {
		Reason string `json:"reason"`
	}
	if json.Unmarshal(payload.Data, &data) == nil && data.Reason != "" {
		e.Reason = data.Reason
	}
	return e
}

// SoMarkSubmitTask posts a parse submission and returns the task id. Rate
// limits, HTTP 429/5xx and transport failures are retried. budget bounds all of
// it, a running upload included; a zero budget sends the submission once, for as
// long as ctx allows. Every attempt carries the same Idempotency-Key, so a retry
// never creates a second task or charges twice.
// credential is the instance's API key or sign-in session; an API key must
// already be in body.
func SoMarkSubmitTask(ctx context.Context, client *http.Client, submitURL, contentType string, body []byte, budget time.Duration, credential string) (string, error) {
	// The client refuses a blocked address on every attempt: find out once.
	if _, _, err := AssertURLSafe(submitURL); err != nil {
		return "", err
	}
	key, err := soMarkIdempotencyKey()
	if err != nil {
		return "", err
	}
	if budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, budget,
			fmt.Errorf("SoMark did not take the file within %s: %w", budget, context.DeadlineExceeded))
		defer cancel()
	}
	delay := SoMarkRetryDelay
	failures := 0
	for attempt := 1; ; attempt++ {
		taskID, retry, err := soMarkSubmitOnce(ctx, client, submitURL, contentType, key, credential, body)
		if err == nil {
			return taskID, nil
		}
		if retry == soMarkRetryRateLimit {
			failures = 0
		} else {
			failures++
		}
		if budget <= 0 || retry == soMarkNoRetry || failures >= maxSoMarkSubmitFailures {
			return "", err
		}
		// Jitter keeps concurrent ingestion tasks from retrying in step.
		wait := delay + time.Duration(mathrand.Int64N(int64(delay)/2+1))
		if err := soMarkWaitToRetry(ctx, attempt, wait, err); err != nil {
			return "", err
		}
		delay = min(delay*2, maxSoMarkRetryDelay)
	}
}

// soMarkWaitToRetry waits before another attempt after failure. It returns an
// error when ctx is over, or would be over by then.
func soMarkWaitToRetry(ctx context.Context, attempt int, wait time.Duration, failure error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%w (last attempt: %w)", context.Cause(ctx), failure)
	}
	if deadline, ok := ctx.Deadline(); ok && time.Now().Add(wait).After(deadline) {
		return failure
	}
	Warn("somark submit: retrying", zap.Int("attempt", attempt), zap.Duration("wait", wait), zap.Error(failure))
	select {
	case <-ctx.Done():
		return fmt.Errorf("%w (last attempt: %w)", context.Cause(ctx), failure)
	case <-time.After(wait):
		return nil
	}
}

type soMarkRetry int

const (
	soMarkNoRetry soMarkRetry = iota
	soMarkRetryFailure
	soMarkRetryRateLimit
)

func soMarkSubmitOnce(ctx context.Context, client *http.Client, submitURL, contentType, key, credential string, body []byte) (string, soMarkRetry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, submitURL, bytes.NewReader(body))
	if err != nil {
		return "", soMarkNoRetry, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Idempotency-Key", key)
	if err := SoMarkAuthorize(ctx, req, credential); err != nil {
		if errors.Is(err, ErrSoMarkSignInAgain) {
			return "", soMarkNoRetry, err
		}
		return "", soMarkRetryFailure, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", soMarkRetryFailure, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", soMarkRetryFailure, fmt.Errorf("read response: %w", err)
	}
	if refusal := soMarkRefusal(resp.StatusCode, raw); refusal != nil {
		return "", refusal.retry(), refusal
	}
	taskID, err := soMarkTaskID(raw)
	return taskID, soMarkNoRetry, err
}

// soMarkRefusal returns the refusal or failure an answer holds, nil for none.
func soMarkRefusal(status int, body []byte) *SoMarkError {
	answer := NewSoMarkError(status, body)
	if status >= http.StatusOK && status < http.StatusMultipleChoices && answer.Code == 0 {
		return nil
	}
	return answer
}

func (e *SoMarkError) retry() soMarkRetry {
	switch {
	case e.RateLimited():
		return soMarkRetryRateLimit
	case e.Status >= http.StatusInternalServerError:
		return soMarkRetryFailure
	}
	return soMarkNoRetry
}

// soMarkTaskID reads the task id of an accepted submission: data.task_id, or
// data itself.
func soMarkTaskID(body []byte) (string, error) {
	var payload struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("decode response: %w", err)
	}
	var data struct {
		TaskID string `json:"task_id"`
	}
	taskID := ""
	if json.Unmarshal(payload.Data, &data) == nil && data.TaskID != "" {
		taskID = data.TaskID
	} else {
		_ = json.Unmarshal(payload.Data, &taskID)
	}
	if taskID = strings.TrimSpace(taskID); taskID == "" {
		return "", fmt.Errorf("no task_id in the response")
	}
	return taskID, nil
}

// soMarkIdempotencyKey returns 32 characters of [0-9a-f], within the 16-64
// [A-Za-z0-9_-] the API accepts.
func soMarkIdempotencyKey() (string, error) {
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", fmt.Errorf("idempotency key: %w", err)
	}
	return hex.EncodeToString(key[:]), nil
}
