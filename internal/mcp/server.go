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

// Package mcp exposes native RAGFlow services through the official MCP SDK.
package mcp

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"ragflow/internal/contextapi"
)

// Connector is the service boundary shared by both MCP transports.
type Connector interface {
	ListDatasets(context.Context, int, int) (string, error)
	ListChats(context.Context, int, int, string, bool) (string, error)
	Retrieval(context.Context, RetrievalRequest) (*RetrievalOutput, error)
}

// RetrievalOutput holds the JSON payload returned to retrieval clients.
type RetrievalOutput struct {
	Source     map[string]any   `json:"source,omitempty"`
	Chunks     []map[string]any `json:"chunks"`
	Pagination map[string]any   `json:"pagination"`
	QueryInfo  map[string]any   `json:"query_info"`
}

type RetrievalRequest struct {
	SharedSource           bool     `json:"shared_source"`
	Compact                bool     `json:"compact"`
	MaxChars               int      `json:"max_chars"`
	SearchAll              bool     `json:"search_all"`
	DatasetIDs             []string `json:"dataset_ids"`
	DocumentIDs            []string `json:"document_ids"`
	Question               string   `json:"question"`
	Page                   int      `json:"page"`
	PageSize               int      `json:"page_size"`
	SimilarityThreshold    float64  `json:"similarity_threshold"`
	VectorSimilarityWeight float64  `json:"vector_similarity_weight"`
	TopK                   int      `json:"top_k"`
	RerankID               string   `json:"rerank_id,omitempty"`
	Keyword                bool     `json:"keyword"`
}

//go:embed tools.json
var toolsJSON []byte

func textResult(text string) *sdk.CallToolResult {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}
}

// Use a single JSON text block so text-only clients retain IDs and passages.
func jsonResult(value any, err error) (*sdk.CallToolResult, any, error) {
	if err != nil {
		return nil, nil, err
	}
	b, err := json.Marshal(value)
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(b)), nil, nil
}

func newServer(ctx context.Context, connector Connector, contextRuntime *contextapi.Runtime) *sdk.Server {
	server := sdk.NewServer(&sdk.Implementation{Name: "ragflow-mcp-server", Version: "1.0.0"}, &sdk.ServerOptions{
		SetCacheable:              func(_ context.Context, _ sdk.Request, c *sdk.Cacheable) { c.CacheScope = "private" },
		Capabilities:              &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}},
		SupportedProtocolVersions: []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"},
	})
	var tools []*sdk.Tool
	if err := json.Unmarshal(toolsJSON, &tools); err != nil {
		panic(err)
	}
	sdk.AddTool(server, tools[0], func(ctx context.Context, _ *sdk.CallToolRequest, input RetrievalRequest) (*sdk.CallToolResult, any, error) {
		if input.Compact && input.MaxChars == 0 {
			input.MaxChars = 1600
		}
		return jsonResult(connector.Retrieval(ctx, input))
	})
	type pageInput struct {
		Page     int `json:"page"`
		PageSize int `json:"page_size"`
	}
	sdk.AddTool(server, tools[1], func(ctx context.Context, _ *sdk.CallToolRequest, input pageInput) (*sdk.CallToolResult, any, error) {
		text, err := connector.ListDatasets(ctx, input.Page, input.PageSize)
		return textResult(text), nil, err
	})
	sdk.AddTool(server, tools[2], func(ctx context.Context, _ *sdk.CallToolRequest, input pageInput) (*sdk.CallToolResult, any, error) {
		text, err := connector.ListChats(ctx, input.Page, input.PageSize, "create_time", true)
		return textResult(text), nil, err
	})
	knownTools := make([]string, 0, len(tools))
	for _, t := range tools {
		knownTools = append(knownTools, t.Name)
	}
	if contextRuntime != nil {
		for _, op := range contextRuntime.Operations() {
			op := op
			contextTool := &sdk.Tool{
				Name:        op.MCPName,
				Description: op.Description,
				InputSchema: json.RawMessage(op.InputSchema),
				Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
			}
			sdk.AddTool(server, contextTool, func(ctx context.Context, _ *sdk.CallToolRequest, input map[string]any) (*sdk.CallToolResult, any, error) {
				result, err := contextRuntime.Invoke(ctx, op.ID, input)
				if err != nil {
					text := textResult(err.Error())
					text.IsError = true
					return text, nil, nil
				}
				return textResult(result.Content), nil, nil
			})
			knownTools = append(knownTools, op.MCPName)
		}
	}
	requestContext := ctx
	server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()
			stop := context.AfterFunc(requestContext, cancel)
			defer stop()
			if method == "tools/call" {
				call := req.(*sdk.CallToolRequest)
				if !slices.Contains(knownTools, call.Params.Name) {
					result := textResult(fmt.Sprintf("Tool not found: %s", call.Params.Name))
					result.IsError = true
					return result, nil
				}
			}
			return next(ctx, method, req)
		}
	})
	return server
}
