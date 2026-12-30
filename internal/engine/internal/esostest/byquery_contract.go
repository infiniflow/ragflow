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

package esostest

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// MetadataByQueryEngine is the shared write-acknowledgement surface implemented
// by both the Elasticsearch and OpenSearch engines.
type MetadataByQueryEngine interface {
	InsertMetadata(ctx context.Context, docs []map[string]any, tenantID string) ([]string, error)
	UpdateMetadata(ctx context.Context, docID, datasetID string, metaFields map[string]any, tenantID string) error
	UpdateChunks(ctx context.Context, condition, updateFields map[string]any, indexName, datasetID string) error
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header: http.Header{
			"Content-Type":      []string{"application/json"},
			"X-Elastic-Product": []string{"Elasticsearch"},
		},
		Body: io.NopCloser(strings.NewReader(body)),
	}
}

// RunMetadataByQueryContracts exercises the shared HTTP 200 bulk and by-query
// acknowledgement failure contracts against either engine implementation.
func RunMetadataByQueryContracts(t *testing.T, newEngine func(*testing.T, http.RoundTripper) MetadataByQueryEngine) {
	t.Helper()
	t.Run("UpdateMetadataRejectsIncomplete", func(t *testing.T) {
		assertUpdateMetadataRejectsIncomplete(t, newEngine)
	})
	t.Run("UpdateChunksRejectsIncomplete", func(t *testing.T) {
		AssertIncompleteByQueryRejected(t, func(t *testing.T, ubqBody string) error {
			eng := newEngine(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodHead {
					return jsonResponse(http.StatusOK, ""), nil
				}
				if strings.HasSuffix(r.URL.Path, "/_update_by_query") {
					return jsonResponse(http.StatusOK, ubqBody), nil
				}
				t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
				return nil, nil
			}))
			return eng.UpdateChunks(t.Context(), map[string]any{"doc_id": "doc-1"}, map[string]any{"available_int": 0}, "ragflow_t1", "kb-1")
		})
	})
	t.Run("InsertMetadataRejectsIncompleteBulk", func(t *testing.T) {
		assertIncompleteBulkMetadataRejected(t, newEngine)
	})
	t.Run("InsertMetadataCountsOnlyEncodedDocs", func(t *testing.T) {
		eng := newEngine(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"took":1,"errors":false,"items":[{"index":{"_id":"doc-1","status":201}}]}`), nil
		}))
		docs := []map[string]any{
			{"id": "doc-1", "kb_id": "kb-1", "meta_fields": map[string]any{"author": "a"}},
			{},
		}
		if _, err := eng.InsertMetadata(t.Context(), docs, "t1"); err != nil {
			t.Fatalf("InsertMetadata failed for mixed batch with 1 encoded doc and 1 ack: %v", err)
		}
	})
}

// AssertIncompleteByQueryRejected runs the standard incomplete HTTP 200
// _update_by_query cases (timed_out, version_conflicts, failures) against run
// and verifies each returns an error naming the failure detail.
func AssertIncompleteByQueryRejected(t *testing.T, run func(t *testing.T, ubqBody string) error) {
	t.Helper()
	cases := []struct {
		name    string
		ubqBody string
		want    string
	}{
		{"timed_out", `{"timed_out":true,"failures":[]}`, "timed out"},
		{"version_conflicts", `{"timed_out":false,"version_conflicts":2,"failures":[]}`, "2 version conflicts"},
		{"failures", `{"timed_out":false,"failures":[{"id":"doc-1","status":429,"cause":{"reason":"queue full"}}]}`, "queue full"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := run(t, tc.ubqBody)
			if err == nil {
				t.Fatalf("expected error for incomplete HTTP 200 body: %s", tc.ubqBody)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err.Error(), tc.want)
			}
		})
	}
}

func assertUpdateMetadataRejectsIncomplete(t *testing.T, newEngine func(*testing.T, http.RoundTripper) MetadataByQueryEngine) {
	t.Helper()
	cases := []struct {
		name         string
		ubqBody      string
		wantContains []string
	}{
		{
			name:         "timed_out with total zero does not fall back to insert",
			ubqBody:      `{"took":1,"total":0,"updated":0,"timed_out":true,"version_conflicts":0,"failures":[]}`,
			wantContains: []string{"timed out", "ragflow_doc_meta_t1"},
		},
		{
			name:         "version_conflicts with total zero does not fall back to insert",
			ubqBody:      `{"took":1,"total":0,"updated":0,"timed_out":false,"version_conflicts":2,"failures":[]}`,
			wantContains: []string{"2 version conflicts", "ragflow_doc_meta_t1"},
		},
		{
			name:         "missing total does not silently report success",
			ubqBody:      `{}`,
			wantContains: []string{"missing total", "ragflow_doc_meta_t1"},
		},
		{
			name:         "failures with total zero does not fall back to insert",
			ubqBody:      `{"took":1,"total":0,"updated":0,"timed_out":false,"version_conflicts":0,"failures":[{"index":"ragflow_doc_meta_t1","id":"doc-1","status":400,"cause":{"type":"document_parsing_exception","reason":"failed to parse field [meta_fields.release_date]"}}]}`,
			wantContains: []string{"1 failures", "ragflow_doc_meta_t1", "id=doc-1", "status=400", "failed to parse field"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bulkCalled := false
			eng := newEngine(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/_update_by_query") {
					return jsonResponse(http.StatusOK, tc.ubqBody), nil
				}
				bulkCalled = true
				return jsonResponse(http.StatusOK, `{"errors":false,"items":[]}`), nil
			}))
			err := eng.UpdateMetadata(t.Context(), "doc-1", "kb-1", map[string]any{"release_date": "unknown"}, "t1")
			if err == nil {
				t.Fatalf("UpdateMetadata returned nil for incomplete HTTP 200 response: %s", tc.ubqBody)
			}
			if bulkCalled {
				t.Fatal("UpdateMetadata fell back to InsertMetadata despite incomplete _update_by_query response")
			}
			assertErrorContainsAll(t, err, tc.wantContains)
		})
	}
}

func assertIncompleteBulkMetadataRejected(t *testing.T, newEngine func(*testing.T, http.RoundTripper) MetadataByQueryEngine) {
	t.Helper()
	one := []map[string]any{{"id": "doc-1", "kb_id": "kb-1", "meta_fields": map[string]any{"author": "a"}}}
	two := []map[string]any{
		{"id": "doc-1", "kb_id": "kb-1", "meta_fields": map[string]any{"author": "a"}},
		{"id": "doc-2", "kb_id": "kb-1", "meta_fields": map[string]any{"author": "b"}},
	}
	cases := []struct {
		name         string
		docs         []map[string]any
		bulkBody     string
		wantContains []string
	}{
		{
			name:         "missing errors key",
			docs:         one,
			bulkBody:     `{"took":1,"items":[{"index":{"_id":"doc-1","status":201}}]}`,
			wantContains: []string{"missing boolean errors field", "ragflow_doc_meta_t1"},
		},
		{
			name:         "short items array",
			docs:         two,
			bulkBody:     `{"took":1,"errors":false,"items":[{"index":{"_id":"doc-1","status":201}}]}`,
			wantContains: []string{"expected 2 items, got 1", "ragflow_doc_meta_t1"},
		},
		{
			name:         "per-item 429 with no error object",
			docs:         one,
			bulkBody:     `{"took":1,"errors":false,"items":[{"index":{"_id":"doc-1","status":429}}]}`,
			wantContains: []string{"1 item errors", "ragflow_doc_meta_t1", "doc-1: status=429"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := newEngine(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
				return jsonResponse(http.StatusOK, tc.bulkBody), nil
			}))
			_, err := eng.InsertMetadata(t.Context(), tc.docs, "t1")
			if err == nil {
				t.Fatalf("InsertMetadata returned nil for %s", tc.bulkBody)
			}
			assertErrorContainsAll(t, err, tc.wantContains)
		})
	}
}

func assertErrorContainsAll(t *testing.T, err error, wants []string) {
	t.Helper()
	for _, sub := range wants {
		if !strings.Contains(err.Error(), sub) {
			t.Fatalf("error %q does not mention %q", err.Error(), sub)
		}
	}
}
