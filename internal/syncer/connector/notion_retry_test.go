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

package connector

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// newNotionRetryConnector answers the first failures requests with status and
// records every request body.
func newNotionRetryConnector(t *testing.T, failures, status int, retryAfter string) (*NotionConnector, *[]string) {
	t.Helper()
	connector := newTestNotionConnector(t)
	var bodies []string
	connector.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		bodies = append(bodies, string(body))
		if len(bodies) <= failures {
			return &http.Response{
				StatusCode: status,
				Header:     http.Header{"Retry-After": {retryAfter}},
				Body:       io.NopCloser(strings.NewReader(`{"code":"rate_limited"}`)),
			}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"results":[{"id":"page-1"}]}`))}, nil
	})}
	return connector, &bodies
}

func TestNotionRetriesThrottledRequests(t *testing.T) {
	for _, tc := range []struct {
		name, header     string
		failures, status int
		wantRequests     int
		wantElapsed      time.Duration
		wantErr          string
	}{
		{name: "retry after", header: "60", failures: 1, status: 429, wantRequests: 2, wantElapsed: time.Minute},
		{name: "overloaded", header: "2", failures: 1, status: 529, wantRequests: 2, wantElapsed: 2 * time.Second},
		{name: "no header", failures: 2, status: 503, wantRequests: 3, wantElapsed: 3 * notionRetryBaseDelay},
		{name: "invalid header", header: "-1", failures: 1, status: 429, wantRequests: 2, wantElapsed: notionRetryBaseDelay},
		{name: "wait over the limit", header: "61", failures: 1, status: 429, wantRequests: 1, wantErr: "429"},
		{name: "still throttled", header: "1", failures: 99, status: 429, wantRequests: notionRetryCount, wantElapsed: (notionRetryCount - 1) * time.Second, wantErr: "429"},
		{name: "not retryable", header: "1", failures: 1, status: 403, wantRequests: 1, wantErr: "403"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				connector, bodies := newNotionRetryConnector(t, tc.failures, tc.status, tc.header)
				started := time.Now()
				response, err := connector.search(t.Context(), notionSearchRequest{PageSize: 7})
				if tc.wantErr == "" {
					if err != nil || len(response.Results) != 1 {
						t.Fatalf("search() = %+v, %v", response, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("search() error = %v, want status %s", err, tc.wantErr)
				}
				if len(*bodies) != tc.wantRequests || time.Since(started) != tc.wantElapsed {
					t.Fatalf("requests = %d after %v, want %d after %v", len(*bodies), time.Since(started), tc.wantRequests, tc.wantElapsed)
				}
				for _, body := range *bodies {
					if !strings.Contains(body, `"page_size":7`) {
						t.Fatalf("request body = %q, want the search request on every attempt", body)
					}
				}
			})
		})
	}
}

func TestNotionRetryStopsWithContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		connector, bodies := newNotionRetryConnector(t, 1, http.StatusTooManyRequests, "60")
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := connector.search(ctx, notionSearchRequest{})
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "429") || len(*bodies) != 1 {
			t.Fatalf("error = %v after %d requests", err, len(*bodies))
		}
	})
}
