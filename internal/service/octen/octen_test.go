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

package octen

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"strings"
	"testing"
)

func TestSearchSendsRequest(t *testing.T) {
	wantHeaders := map[string]string{
		"Accept":        "application/json",
		"Authorization": "Bearer octen-test",
		"Content-Type":  "application/json",
		"User-Agent":    "ragflow-web-search",
	}
	for name, tc := range map[string]struct {
		query, timeRange string
		wantBody         string
	}{
		"no time limit": {query: "ragflow", wantBody: `{"query":"ragflow","count":6,"highlight":{"enable":true}}`},
		"time range":    {query: "ragflow", timeRange: "month", wantBody: `{"query":"ragflow","count":6,"highlight":{"enable":true},"time_range":"month"}`},
		// The limit counts characters, not bytes, so a multibyte query keeps 1000 whole runes.
		"query at the limit":   {query: strings.Repeat("€", 1000), wantBody: `{"query":"` + strings.Repeat("€", 1000) + `","count":6,"highlight":{"enable":true}}`},
		"query over the limit": {query: strings.Repeat("€", 1001), wantBody: `{"query":"` + strings.Repeat("€", 1000) + `","count":6,"highlight":{"enable":true}}`},
	} {
		t.Run(name, func(t *testing.T) {
			var gotEndpoint, gotBody string
			var gotHeaders map[string]string
			fetch := func(_ context.Context, endpoint string, headers map[string]string, body []byte) ([]byte, error) {
				gotEndpoint, gotHeaders, gotBody = endpoint, headers, string(body)
				return []byte(`{"code":0,"data":{"results":[]}}`), nil
			}
			req := Request{Endpoint: SearchEndpoint, APIKey: "octen-test", Query: tc.query, Count: 6, TimeRange: tc.timeRange}
			if _, err := Search(t.Context(), fetch, req); err != nil {
				t.Fatalf("Search: %v", err)
			}
			if gotEndpoint != "https://api.octen.ai/search" || !maps.Equal(gotHeaders, wantHeaders) {
				t.Errorf("endpoint = %q, headers = %v", gotEndpoint, gotHeaders)
			}
			if gotBody != tc.wantBody {
				t.Errorf("body = %s, want %s", gotBody, tc.wantBody)
			}
		})
	}
}

// Errors are compared in full: the chat pipeline logs them and the Agent tool
// hands them to the model, so no upstream text (msg, malformed values) may
// reach them. The bodies follow the shapes the live /search endpoint returns.
func TestSearchReadsResponse(t *testing.T) {
	const badCode = "octen: response field code must be an integer"
	const badData = "octen: response field data must be an object"
	const badResults = "octen: response field data.results must be an array of results"
	for _, tc := range []struct {
		name, body string
		want       []Result
		wantErr    string
	}{
		{
			name: "results",
			body: `{"code":0,"msg":"success","data":{"query":"q","results":[
				{"title":"RAGFlow","url":"https://ragflow.io","highlight":"RAG engine","authors":"RAGFlow","time_published":"2026-11-30T08:00:00Z"},
				{"title":"No date","url":"https://example.com","highlight":"text"}
			]},"meta":{"latency":108}}`,
			want: []Result{
				{Title: "RAGFlow", URL: "https://ragflow.io", Highlight: "RAG engine", TimePublished: "2026-11-30T08:00:00Z"},
				{Title: "No date", URL: "https://example.com", Highlight: "text"},
			},
		},
		{name: "no results", body: `{"code":0,"data":{"results":[]}}`, want: []Result{}},
		{name: "missing results", body: `{"code":0,"data":{"query":"q"}}`, want: []Result{}},
		{name: "null results", body: `{"code":0,"data":{"results":null}}`, wantErr: badResults},
		{name: "string results", body: `{"code":0,"data":{"results":"upstream-text"}}`, wantErr: badResults},
		{name: "null result", body: `{"code":0,"data":{"results":[{"title":"RAGFlow"},null]}}`, wantErr: badResults},
		{name: "missing data", body: `{"code":0,"msg":"upstream-text"}`, wantErr: badData},
		{name: "null data", body: `{"code":0,"data":null}`, wantErr: badData},
		{name: "string data", body: `{"code":0,"data":"upstream-text"}`, wantErr: badData},
		{name: "failure code", body: `{"code":4031,"msg":"upstream-text"}`, wantErr: "octen: search failed (code 4031)"},
		{name: "failure code with string data", body: `{"code":4031,"data":"upstream-text"}`, wantErr: "octen: search failed (code 4031)"},
		// The API reference marks only request_id as required.
		{name: "missing code", body: `{"data":{"results":[{"title":"RAGFlow"}]}}`, want: []Result{{Title: "RAGFlow"}}},
		{name: "null code", body: `{"code":null,"data":{"results":[]}}`, wantErr: badCode},
		{name: "string code", body: `{"code":"upstream-text","data":{"results":[]}}`, wantErr: badCode},
		{name: "overflowing code", body: `{"code":98765432109876543210987,"data":{"results":[]}}`, wantErr: badCode},
		{name: "null response", body: `null`, wantErr: "octen: response must be an object"},
		{name: "invalid JSON", body: `<html>upstream-text</html>`, wantErr: "octen: response is not valid JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fetch := func(context.Context, string, map[string]string, []byte) ([]byte, error) {
				return []byte(tc.body), nil
			}
			got, err := Search(t.Context(), fetch, Request{Query: "q", Count: 6})
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if gotErr != tc.wantErr || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("results = %#v, error = %q; want %#v, %q", got, gotErr, tc.want, tc.wantErr)
			}
		})
	}
}

func TestSearchReturnsFetchErrorUnchanged(t *testing.T) {
	fetchErr := errors.New("octen: HTTP status 401")
	fetch := func(context.Context, string, map[string]string, []byte) ([]byte, error) { return nil, fetchErr }
	if _, err := Search(t.Context(), fetch, Request{Query: "q", Count: 6}); err != fetchErr {
		t.Fatalf("error = %v, want the caller's error unchanged", err)
	}
}
