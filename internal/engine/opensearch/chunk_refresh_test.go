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

package opensearch

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"ragflow/internal/engine/types"

	"github.com/opensearch-project/opensearch-go/v4"
)

const bulkOKBody = `{"took":1,"errors":false,"items":[{"index":{"_index":"ragflow_tenant","_id":"c1","status":201}}]}`

// newBulkCaptureEngine returns an engine whose bulk requests are answered
// locally, recording the refresh parameter of every request it sees.
func newBulkCaptureEngine(t *testing.T, seen *[]string) *Engine {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.URL.Query().Get("refresh"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(bulkOKBody))
	}))
	t.Cleanup(server.Close)

	client, err := opensearch.NewClient(opensearch.Config{
		Addresses:    []string{server.URL},
		DisableRetry: true,
	})
	if err != nil {
		t.Fatalf("new opensearch client: %v", err)
	}
	return &Engine{client: client}
}

func oneChunk() []map[string]interface{} {
	return []map[string]interface{}{{"id": "c1", "doc_id": "d1", "content_with_weight": "hello"}}
}

// The chunk APIs read chunks straight back after writing them, so the plain
// inserter keeps waiting for a refresh.
func TestInsertChunksWaitsForRefresh(t *testing.T) {
	var refresh []string
	engine := newBulkCaptureEngine(t, &refresh)

	if _, err := engine.InsertChunks(t.Context(), oneChunk(), "ragflow_tenant", "kb-1", ""); err != nil {
		t.Fatalf("InsertChunks: %v", err)
	}
	if len(refresh) != 1 || refresh[0] != "wait_for" {
		t.Fatalf("refresh params = %v, want exactly one wait_for", refresh)
	}
}

// Ingestion must not pay the refresh wait: omitting the parameter leaves the
// decision to the index (refresh_interval=1000ms) and matches Python's
// ingestion, which inserts with refresh=False. Waiting here costs ~0.5s per
// write and buys nothing - the chunks are published on the index's own cycle.
func TestInsertChunksNoRefreshOmitsRefreshParam(t *testing.T) {
	var refresh []string
	engine := newBulkCaptureEngine(t, &refresh)

	if _, err := engine.InsertChunksNoRefresh(t.Context(), oneChunk(), "ragflow_tenant", "kb-1", ""); err != nil {
		t.Fatalf("InsertChunksNoRefresh: %v", err)
	}
	if len(refresh) != 1 {
		t.Fatalf("bulk requests = %d, want 1", len(refresh))
	}
	if refresh[0] != "" {
		t.Fatalf("refresh param = %q, want it omitted so the index decides", refresh[0])
	}
}

// An insert whose response is lost or unreadable may still have been applied by
// the cluster. The adapter must mark that outcome unknown, so the caller keeps
// the state it reserved for the write instead of treating the row as absent.
func TestInsertChunksMarksAnUnknownOutcome(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
		close   bool
	}{
		{
			name: "unreadable_response",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"took":`))
			},
		},
		{
			name:    "transport_failure",
			handler: func(w http.ResponseWriter, r *http.Request) {},
			close:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(tc.handler)
			address := server.URL
			if tc.close {
				server.Close()
			} else {
				t.Cleanup(server.Close)
			}
			client, err := opensearch.NewClient(opensearch.Config{
				Addresses:    []string{address},
				DisableRetry: true,
			})
			if err != nil {
				t.Fatalf("new opensearch client: %v", err)
			}
			engine := &Engine{client: client}
			if _, err := engine.InsertChunksNoRefresh(t.Context(), oneChunk(), "ragflow_tenant", "kb-1", ""); !errors.Is(err, types.ErrInsertOutcomeUnknown) {
				t.Fatalf("InsertChunksNoRefresh error = %v, want ErrInsertOutcomeUnknown", err)
			}
		})
	}
}

// A retried bulk request can answer HTTP 200 while reporting item-level
// rejections (for example a 429): the first attempt may already have stored the
// rows, so the write is not known to be absent. A first-attempt item rejection
// is definite, and a retried response without item errors is a success.
func TestInsertChunksBulkItemErrorAfterRetry(t *testing.T) {
	const itemErrorBody = `{"took":1,"errors":true,"items":[{"index":{"_index":"ragflow_tenant","_id":"c1","status":429,"error":{"type":"es_rejected_execution_exception","reason":"rejected"}}}]}`
	cases := []struct {
		name        string
		abortFirst  bool
		body        string
		wantErr     bool
		wantUnknown bool
		wantRetried bool
	}{
		{name: "retried_item_error_is_unknown", abortFirst: true, body: itemErrorBody, wantErr: true, wantUnknown: true, wantRetried: true},
		{name: "first_attempt_item_error_is_definite", body: itemErrorBody, wantErr: true, wantUnknown: false, wantRetried: false},
		{name: "retried_success_is_ok", abortFirst: true, body: bulkOKBody, wantErr: false, wantUnknown: false, wantRetried: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 && tc.abortFirst {
					panic(http.ErrAbortHandler)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)

			client, err := opensearch.NewClient(opensearch.Config{
				Addresses: []string{server.URL},
				Transport: &attemptCountingTransport{next: http.DefaultTransport},
			})
			if err != nil {
				t.Fatalf("new opensearch client: %v", err)
			}
			engine := &Engine{client: client}
			_, err = engine.InsertChunksNoRefresh(t.Context(), oneChunk(), "ragflow_tenant", "kb-1", "")
			if gotErr := err != nil; gotErr != tc.wantErr {
				t.Fatalf("InsertChunksNoRefresh error = %v, want error %v", err, tc.wantErr)
			}
			if got := errors.Is(err, types.ErrInsertOutcomeUnknown); got != tc.wantUnknown {
				t.Fatalf("errors.Is(err, ErrInsertOutcomeUnknown) = %v, want %v (err = %v)", got, tc.wantUnknown, err)
			}
			if got := requests.Load() > 1; got != tc.wantRetried {
				t.Fatalf("transport retried = %v after %d request(s), want %v", got, requests.Load(), tc.wantRetried)
			}
		})
	}
}

// The default OpenSearch transport retries a bulk request on 502/503/504 and
// on dropped connections, so a final retried status can follow an earlier
// attempt that was applied. The adapter must report that outcome as unknown;
// a status the transport does not retry comes from a single attempt and stays
// a confirmed rejection.
func TestInsertChunksBulkStatusOutcome(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		abortFirst  bool
		wantUnknown bool
		wantRetried bool
	}{
		{name: "service_unavailable_is_retried", status: http.StatusServiceUnavailable, wantUnknown: true, wantRetried: true},
		{name: "bad_request_is_a_rejection", status: http.StatusBadRequest, wantUnknown: false, wantRetried: false},
		// The transport also retries network failures: a first attempt applied
		// on the server whose connection then dropped can be followed by a
		// retry answered with 429, which is not itself a retried status.
		{name: "aborted_attempt_then_throttled_is_unknown", status: http.StatusTooManyRequests, abortFirst: true, wantUnknown: true, wantRetried: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 && tc.abortFirst {
					panic(http.ErrAbortHandler)
				}
				http.Error(w, "bulk failed", tc.status)
			}))
			t.Cleanup(server.Close)

			// Mirror the production client: retry defaults on, transport
			// wrapped so doBulk can count attempts.
			client, err := opensearch.NewClient(opensearch.Config{
				Addresses: []string{server.URL},
				Transport: &attemptCountingTransport{next: http.DefaultTransport},
			})
			if err != nil {
				t.Fatalf("new opensearch client: %v", err)
			}
			engine := &Engine{client: client}
			_, err = engine.InsertChunksNoRefresh(t.Context(), oneChunk(), "ragflow_tenant", "kb-1", "")
			if err == nil {
				t.Fatalf("InsertChunksNoRefresh error = nil, want a bulk failure")
			}
			if got := errors.Is(err, types.ErrInsertOutcomeUnknown); got != tc.wantUnknown {
				t.Fatalf("errors.Is(err, ErrInsertOutcomeUnknown) = %v, want %v (err = %v)", got, tc.wantUnknown, err)
			}
			if got := requests.Load() > 1; got != tc.wantRetried {
				t.Fatalf("transport retried = %v after %d request(s), want %v", got, requests.Load(), tc.wantRetried)
			}
		})
	}
}
