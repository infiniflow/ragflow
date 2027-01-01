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

package elasticsearch

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCreateMetadataStoreConcurrent(t *testing.T) {
	const tenant = "concurrent"
	const index = "ragflow_doc_meta_" + tenant
	var heads, creates atomic.Int32
	bothMissing := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if r.URL.Path != "/"+index {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.Method {
		case http.MethodHead:
			if heads.Add(1) == 2 {
				close(bothMissing)
			}
			select {
			case <-bothMissing:
			case <-r.Context().Done():
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case http.MethodPut:
			w.Header().Set("Content-Type", "application/json")
			if creates.Add(1) == 1 {
				fmt.Fprint(w, `{"acknowledged":true}`)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"error":{"type":"resource_already_exists_exception","reason":"index already exists","index":%q},"status":400}`, index)
		default:
			t.Errorf("unexpected method %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()
	engines := []*Engine{newTestEngine(t, srv.URL), newTestEngine(t, srv.URL)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	results := make(chan error, 2)
	for _, e := range engines {
		go func() { results <- e.CreateMetadataStore(ctx, tenant) }()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Errorf("concurrent creation: %v", err)
		}
	}
	if heads.Load() != 2 || creates.Load() != 2 {
		t.Fatalf("requests: HEAD=%d PUT=%d", heads.Load(), creates.Load())
	}
}

func TestCreateMetadataStoreResponse(t *testing.T) {
	const index = "ragflow_doc_meta_response"
	for _, tc := range []struct {
		name   string
		short  bool
		head   int
		status int
		body   string
		want   string
	}{
		{name: "existing", head: 200},
		{name: "created", head: 404, status: 200, body: `{"acknowledged":true}`},
		{name: "short read", head: 404, status: 400, short: true, body: `{"error":{"type":"resource_already_exists_exception","index":"ragflow_doc_meta_response"}}`, want: "400"},
		{name: "wrong index", head: 404, status: 400, body: `{"error":{"type":"resource_already_exists_exception","index":"other"}}`, want: "other"},
		{name: "missing index", head: 404, status: 400, body: `{"error":{"type":"resource_already_exists_exception"}}`, want: "resource_already_exists_exception"},
		{name: "mapping failure", head: 404, status: 400, body: `{"error":{"type":"mapper_parsing_exception","index":"ragflow_doc_meta_response","reason":"resource_already_exists_exception is not the error type"}}`, want: "mapper_parsing_exception"},
		{name: "forbidden", head: 404, status: 403, body: `{"error":{"type":"security_exception","reason":"permission denied"}}`, want: "permission denied"},
		{name: "wrong status", head: 404, status: 409, body: `{"error":{"type":"resource_already_exists_exception","index":"ragflow_doc_meta_response"}}`, want: "409"},
		{name: "nested type only", head: 404, status: 400, body: `{"error":{"type":"mapper_parsing_exception","index":"ragflow_doc_meta_response","root_cause":[{"type":"resource_already_exists_exception"}]}}`, want: "mapper_parsing_exception"},
		{name: "malformed error", head: 404, status: 400, body: `not JSON`, want: "not JSON"},
		{name: "unacknowledged", head: 404, status: 200, body: `{"acknowledged":false}`, want: "not acknowledged"},
		{name: "malformed success", head: 404, status: 200, body: `not JSON`, want: "failed to parse response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var puts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Elastic-Product", "Elasticsearch")
				if r.URL.Path != "/"+index {
					t.Errorf("unexpected path %s", r.URL.Path)
					w.WriteHeader(404)
					return
				}
				if r.Method == http.MethodHead {
					w.WriteHeader(tc.head)
					return
				}
				if r.Method != http.MethodPut {
					t.Errorf("unexpected method %s", r.Method)
					w.WriteHeader(405)
					return
				}
				puts.Add(1)
				if tc.short {
					w.Header().Set("Content-Length", fmt.Sprint(len(tc.body)+1))
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			err := newTestEngine(t, srv.URL).CreateMetadataStore(context.Background(), "response")
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v, want %q", err, tc.want)
			}
			wantPuts := int32(1)
			if tc.head == 200 {
				wantPuts = 0
			}
			if puts.Load() != wantPuts {
				t.Fatalf("PUT requests=%d, want %d", puts.Load(), wantPuts)
			}
		})
	}
}
