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
	"net/http"
	"net/http/httptest"
	"testing"

	"ragflow/internal/engine/types"

	"github.com/opensearch-project/opensearch-go/v4"
)

// A search that timed out or lost a shard still answers 200 with the hits it has,
// so the caller has to be told that some can be missing.
func TestSearchMetadataReportsAnIncompleteResult(t *testing.T) {
	const hits = `"hits":{"total":{"value":1},"hits":[{"_id":"doc-1","_source":{"id":"doc-1","kb_id":"kb-1"}}]}`
	for name, tc := range map[string]struct {
		body string
		want bool
	}{
		"complete":     {`{"timed_out":false,"_shards":{"total":2,"failed":0},` + hits + `}`, false},
		"timed out":    {`{"timed_out":true,"_shards":{"total":2,"failed":0},` + hits + `}`, true},
		"failed shard": {`{"timed_out":false,"_shards":{"total":2,"failed":1},` + hits + `}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)
			client, err := opensearch.NewClient(opensearch.Config{Addresses: []string{server.URL}, DisableRetry: true})
			if err != nil {
				t.Fatal(err)
			}
			engine := &Engine{client: client}
			result, err := engine.SearchMetadata(t.Context(), &types.SearchMetadataRequest{TenantID: "t1", Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			if result.Incomplete != tc.want || len(result.MetadataRecords) != 1 {
				t.Fatalf("incomplete = %v with %d records, want %v with 1", result.Incomplete, len(result.MetadataRecords), tc.want)
			}
		})
	}
}
