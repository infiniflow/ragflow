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

package testutil

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"ragflow/internal/common"
)

// UseSoMarkOXR replaces SoMark's OXR Free API with a local server and returns
// its address. The server parses any file into the text "parsed", calls
// onRequest with each path, and fails the test when it gets a credential.
func UseSoMarkOXR(t testing.TB, onRequest func(path string)) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		onRequest(r.URL.Path)
		if r.FormValue("api_key") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("%s got a credential", r.URL.Path)
		}
		if r.URL.Path == "/api/v1/parse/async" {
			_, _ = w.Write([]byte(`{"code":0,"data":{"task_id":"task-oxr"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"status":"SUCCESS","result":{"outputs":{"json":{"pages":[{"page_num":0,"blocks":[{"type":"text","content":"parsed"}]}]}}}}}`))
	}))
	t.Cleanup(server.Close)
	address := server.URL + "/api/v1"
	previous := common.SoMarkOXRBaseURLs
	common.SoMarkOXRBaseURLs = []string{address}
	t.Cleanup(func() { common.SoMarkOXRBaseURLs = previous })
	return address
}
