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

package component

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestScoringFailoverCanRetry(t *testing.T) {
	requestErr := func(status int) error {
		return &scoringRequestError{err: errors.New("boom"), status: status}
	}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"param error", &ParamError{Field: "query", Reason: "required"}, false},
		{"plain parse error", errors.New("parse failed"), false},
		{"transport error", requestErr(0), true},
		{"unauthorized", requestErr(http.StatusUnauthorized), true},
		{"payment required", requestErr(http.StatusPaymentRequired), true},
		{"forbidden", requestErr(http.StatusForbidden), true},
		{"bad request", requestErr(http.StatusBadRequest), false},
		{"payload too large", requestErr(http.StatusRequestEntityTooLarge), false},
		{"unprocessable entity", requestErr(http.StatusUnprocessableEntity), false},
		{"not found", requestErr(http.StatusNotFound), true},
		{"rate limited", requestErr(http.StatusTooManyRequests), true},
		{"internal server error", requestErr(http.StatusInternalServerError), true},
		{"bad gateway", requestErr(http.StatusBadGateway), true},
		{"wrapped request error", fmt.Errorf("outer: %w", requestErr(http.StatusUnauthorized)), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scoringFailoverCanRetry(tc.err); got != tc.want {
				t.Fatalf("scoringFailoverCanRetry(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// statusErrPoster reproduces httpScoringPoster.Post's partial result: a
// non-2xx status alongside a body-read error.
type statusErrPoster struct {
	status int
	err    error
}

func (p statusErrPoster) Post(context.Context, scoringCall) ([]byte, int, error) {
	return nil, p.status, p.err
}

func TestPostScoringCallKeepsStatusWhenBodyReadFails(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		wantRetry bool
	}{
		{"rejected payload with broken body", http.StatusBadRequest, false},
		{"payload too large with broken body", http.StatusRequestEntityTooLarge, false},
		{"unprocessable entity with broken body", http.StatusUnprocessableEntity, false},
		{"unauthorized with broken body", http.StatusUnauthorized, true},
		{"server error with broken body", http.StatusInternalServerError, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &ScoredSwitchComponent{poster: statusErrPoster{status: tc.status, err: errors.New("body read failed")}}
			_, err := c.postScoringCall(context.Background(), scoringCall{}, "")
			if err == nil {
				t.Fatal("expected wrapped request error")
			}
			var reqErr *scoringRequestError
			if !errors.As(err, &reqErr) {
				t.Fatalf("error type = %T, want *scoringRequestError", err)
			}
			if reqErr.status != tc.status {
				t.Fatalf("status = %d, want %d", reqErr.status, tc.status)
			}
			if got := scoringFailoverCanRetry(err); got != tc.wantRetry {
				t.Fatalf("scoringFailoverCanRetry = %v, want %v", got, tc.wantRetry)
			}
		})
	}
}

func TestScoredSwitchNonGroupDoesNotRetry(t *testing.T) {
	poster := &scriptPoster{status: http.StatusUnauthorized, body: []byte(`{"error":"unauthorized"}`)}
	c := newTestSwitch(scoredSwitchParam{ModelID: "plain-scoring-model"}, poster)

	_, err := c.Invoke(context.Background(), nil, nil)
	if err == nil {
		t.Fatal("expected error from unauthorized model")
	}
	if poster.calls != 1 {
		t.Fatalf("poster calls = %d, want 1 (plain model reference must not retry)", poster.calls)
	}
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("error should keep the status code, got %q", err.Error())
	}
}
