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

package mcp

import (
	"context"
	"net/http/httptest"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"ragflow/internal/contextapi"
)

func TestContextOperationsAreProjectedAsMCPTools(t *testing.T) {
	runtime := contextapi.NewRuntime()
	h := NewHandler(func(context.Context, string) (string, error) { return "alice", nil }, func() Connector {
		return NewServiceConnector(nil, nil, nil)
	}, runtime, Options{StreamableHTTP: true, JSONResponse: true})
	server := httptest.NewServer(h)
	defer server.Close()
	defer h.Close()

	session := clientSession(t, server.URL, "stream", "alice")
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	if want := 3 + len(runtime.Operations()); len(tools.Tools) != want {
		t.Fatalf("tools = %d, want %d", len(tools.Tools), want)
	}
	byName := make(map[string]*sdk.Tool, len(tools.Tools))
	for _, tool := range tools.Tools {
		byName[tool.Name] = tool
	}
	search, ok := byName["ragflow_context_knowledge_search"]
	if !ok {
		t.Fatal("ragflow_context_knowledge_search is not registered")
	}
	if search.Annotations == nil || !search.Annotations.ReadOnlyHint {
		t.Fatalf("context tool annotations = %+v, want read-only", search.Annotations)
	}
	schema, ok := search.InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("input schema type = %T, want object", search.InputSchema)
	}
	required, _ := schema["required"].([]any)
	hasDatasetIDs := false
	for _, item := range required {
		if item == "dataset_ids" {
			hasDatasetIDs = true
		}
	}
	if !hasDatasetIDs {
		t.Fatal("context search tool schema must require dataset_ids")
	}
}
