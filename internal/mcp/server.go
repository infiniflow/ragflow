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
)

// Connector is the service boundary shared by both MCP transports.
type Connector interface {
	ListDatasets(context.Context, int, int) (string, error)
	ListChats(context.Context, int, int, string, bool) (string, error)
	Retrieval(context.Context, RetrievalRequest) (*RetrievalOutput, error)
	ListDocuments(context.Context, ListDocumentsRequest) (*ListDocumentsOutput, error)
	ListDocumentChunks(context.Context, ListDocumentChunksRequest) (*DocumentChunksOutput, error)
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

// ListDocumentsRequest holds parameters for listing documents in a dataset.
type ListDocumentsRequest struct {
	DatasetID string `json:"dataset_id"`
	Keywords  string `json:"keywords,omitempty"`
	Name      string `json:"name,omitempty"`
	Page      int    `json:"page"`
	PageSize  int    `json:"page_size"`
}

// ListDocumentsOutput holds the JSON payload returned to document-discovery clients.
type ListDocumentsOutput struct {
	DatasetID  string           `json:"dataset_id"`
	Documents  []map[string]any `json:"documents"`
	Pagination map[string]any   `json:"pagination"`
}

// ListDocumentChunksRequest holds parameters for listing chunks of a document.
type ListDocumentChunksRequest struct {
	DatasetID       string `json:"dataset_id"`
	DocumentID      string `json:"document_id"`
	Keywords        string `json:"keywords,omitempty"`
	Page            int    `json:"page"`
	PageSize        int    `json:"page_size"`
	IncludeDisabled bool   `json:"include_disabled"`
	MaxChars        int    `json:"max_chars"`
}

// DocumentChunksOutput holds the JSON payload returned to document-reading clients.
type DocumentChunksOutput struct {
	Document   map[string]any   `json:"document"`
	Chunks     []map[string]any `json:"chunks"`
	Pagination map[string]any   `json:"pagination"`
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

func mustFindTool(tools []*sdk.Tool, name string) *sdk.Tool {
	for _, tool := range tools {
		if tool.Name == name {
			return tool
		}
	}
	panic(fmt.Sprintf("embedded MCP tool schema missing %q", name))
}

func newServer(ctx context.Context, connector Connector) *sdk.Server {
	server := sdk.NewServer(&sdk.Implementation{Name: "ragflow-mcp-server", Version: "1.0.0"}, &sdk.ServerOptions{
		SetCacheable:              func(_ context.Context, _ sdk.Request, c *sdk.Cacheable) { c.CacheScope = "private" },
		Capabilities:              &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}},
		SupportedProtocolVersions: []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"},
	})
	var tools []*sdk.Tool
	if err := json.Unmarshal(toolsJSON, &tools); err != nil {
		panic(err)
	}
	sdk.AddTool(server, mustFindTool(tools, "ragflow_retrieval"), func(ctx context.Context, _ *sdk.CallToolRequest, input RetrievalRequest) (*sdk.CallToolResult, any, error) {
		if input.Compact && input.MaxChars == 0 {
			input.MaxChars = 1600
		}
		return jsonResult(connector.Retrieval(ctx, input))
	})
	type pageInput struct {
		Page     int `json:"page"`
		PageSize int `json:"page_size"`
	}
	sdk.AddTool(server, mustFindTool(tools, "ragflow_list_datasets"), func(ctx context.Context, _ *sdk.CallToolRequest, input pageInput) (*sdk.CallToolResult, any, error) {
		text, err := connector.ListDatasets(ctx, input.Page, input.PageSize)
		return textResult(text), nil, err
	})
	sdk.AddTool(server, mustFindTool(tools, "ragflow_list_chats"), func(ctx context.Context, _ *sdk.CallToolRequest, input pageInput) (*sdk.CallToolResult, any, error) {
		text, err := connector.ListChats(ctx, input.Page, input.PageSize, "create_time", true)
		return textResult(text), nil, err
	})
	sdk.AddTool(server, mustFindTool(tools, "ragflow_list_documents"), func(ctx context.Context, _ *sdk.CallToolRequest, input ListDocumentsRequest) (*sdk.CallToolResult, any, error) {
		return jsonResult(connector.ListDocuments(ctx, input))
	})
	sdk.AddTool(server, mustFindTool(tools, "ragflow_list_document_chunks"), func(ctx context.Context, _ *sdk.CallToolRequest, input ListDocumentChunksRequest) (*sdk.CallToolResult, any, error) {
		return jsonResult(connector.ListDocumentChunks(ctx, input))
	})
	requestContext := ctx
	server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()
			stop := context.AfterFunc(requestContext, cancel)
			defer stop()
			if method == "tools/call" {
				call := req.(*sdk.CallToolRequest)
				if !slices.ContainsFunc(tools, func(t *sdk.Tool) bool { return t.Name == call.Params.Name }) {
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
