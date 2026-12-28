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

//go:build integration

package api

import (
	"fmt"
	"net/http"
	"testing"
)

// requireRouteNotFound asserts the HandleNoRoute JSON contract for a request
// whose path (relative to the API base) is path. The query string must not
// appear in the message.
func requireRouteNotFound(t *testing.T, r restResult, path string) {
	t.Helper()

	restCode(t, r, http.StatusNotFound, 404)
	if r.JSON["error"] != "Not Found" {
		t.Fatalf("expected error %q, got %v, payload: %v", "Not Found", r.JSON["error"], r.JSON)
	}
	want := fmt.Sprintf("Not Found: /api/%s%s", TestConfig.APIVersion, path)
	if r.JSON["message"] != want {
		t.Fatalf("expected message %q, got %v, payload: %v", want, r.JSON["message"], r.JSON)
	}
	if data, exists := r.JSON["data"]; exists {
		t.Fatalf("data must be omitted, got %v, payload: %v", data, r.JSON)
	}
}

func TestRouteNotFoundReturnsJSON(t *testing.T) {
	anonymous := *TestConfig
	anonymous.APIKey = ""
	requireRouteNotFound(t, restCall(t, &anonymous, http.MethodGet, "/__missing_route__", nil, nil), "/__missing_route__")
}
