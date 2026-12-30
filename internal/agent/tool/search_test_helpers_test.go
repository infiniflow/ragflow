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

package tool

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"
)

type decodedToolSchemaProp struct {
	Type string   `json:"type"`
	Enum []string `json:"enum"`
}

func mockSearchServer(t *testing.T, status int, body string) (*HTTPHelper, *http.Request, *atomic.Int32) {
	t.Helper()
	var captured http.Request
	hits := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		captured = *r.Clone(r.Context())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return NewHTTPHelper().WithClient(&http.Client{Transport: rewriteHostTransport(srv.URL)}), &captured, hits
}

func decodeSearchJSONEnvelope(t *testing.T, raw string) searchJSONEnvelope {
	t.Helper()
	var env searchJSONEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("unmarshal search envelope %q: %v", raw, err)
	}
	return env
}

func toolJSONSchema(t *testing.T, info *schema.ToolInfo) *jsonschema.Schema {
	t.Helper()
	jsonSchema, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatalf("ToJSONSchema: %v", err)
	}
	return jsonSchema
}

func marshalToolSchemaJSON(t *testing.T, info *schema.ToolInfo) []byte {
	t.Helper()
	raw, err := json.Marshal(toolJSONSchema(t, info))
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	return raw
}

func assertSearchToolSchema(t *testing.T, info *schema.ToolInfo, wantName string, wantProps, wantRequired []string) map[string]decodedToolSchemaProp {
	t.Helper()
	if info.Name != wantName {
		t.Errorf("Name = %q, want %q", info.Name, wantName)
	}
	raw := marshalToolSchemaJSON(t, info)
	var parsed struct {
		Properties map[string]decodedToolSchemaProp `json:"properties"`
		Required   []string                         `json:"required"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	if got := slices.Sorted(maps.Keys(parsed.Properties)); !slices.Equal(got, wantProps) {
		t.Errorf("schema properties = %v, want %v", got, wantProps)
	}
	if !slices.Equal(parsed.Required, wantRequired) {
		t.Errorf("schema required = %v, want %v", parsed.Required, wantRequired)
	}
	return parsed.Properties
}

func assertBuildByNameRejects(t *testing.T, toolName string, invalidCases []map[string]any) {
	t.Helper()
	for _, bad := range invalidCases {
		if _, err := BuildByName(toolName, bad); err == nil {
			t.Errorf("BuildByName(%q, %v) succeeded, want error", toolName, bad)
		}
	}
}
