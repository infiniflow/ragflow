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
	"strings"
	"testing"

	"github.com/opensearch-project/opensearch-go/v4"

	"ragflow/internal/server/config"
)

func newTestOpenSearchEngine(t *testing.T, handler http.HandlerFunc, cfg *config.OpenSearchConfig) *Engine {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := opensearch.NewClient(opensearch.Config{
		Addresses:    []string{server.URL},
		DisableRetry: true,
	})
	if err != nil {
		t.Fatalf("new opensearch client: %v", err)
	}
	return &Engine{client: client, config: cfg}
}

// refreshAwareHandler answers /_refresh calls and delegates everything else.
func refreshAwareHandler(refreshed *bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/_refresh") {
			*refreshed = true
			_, _ = w.Write([]byte(`{}`))
			return
		}
		next(w, r)
	}
}
