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
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	memorypkg "ragflow/internal/memory"
)

// MemoryConnector is the read-only memory surface exposed through MCP. There
// is intentionally no write method: agent-initiated memory writes are not part
// of this tool group.
type MemoryConnector interface {
	SearchMemoryRecords(ctx context.Context, memoryID string, req *memorypkg.SearchRequest) (*memorypkg.SearchResponse, *memorypkg.Error)
	GetMemoryRecord(ctx context.Context, memoryID, rawMessageID string) (*memorypkg.Record, *memorypkg.Error)
}

//go:embed memory_tools.json
var memoryToolsJSON []byte

func loadMemoryTools() []*sdk.Tool {
	var tools []*sdk.Tool
	if err := json.Unmarshal(memoryToolsJSON, &tools); err != nil {
		panic(err)
	}
	return tools
}

func newMemoryServer(ctx context.Context, connector MemoryConnector, memoryID string, enabledTools map[string]bool) *sdk.Server {
	server := sdk.NewServer(&sdk.Implementation{Name: "ragflow-memory-mcp-server", Version: "1.0.0"}, &sdk.ServerOptions{
		SetCacheable:              func(_ context.Context, _ sdk.Request, c *sdk.Cacheable) { c.CacheScope = "private" },
		Capabilities:              &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}},
		SupportedProtocolVersions: []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"},
	})
	target := strings.TrimSpace(memoryID)
	for _, tool := range loadMemoryTools() {
		t := tool
		if enabledTools != nil && !enabledTools[t.Name] {
			continue
		}
		switch t.Name {
		case "memory_search_facts", "memory_search_messages":
			types := []string{memorypkg.MessageTypeFacts, memorypkg.MessageTypeObservation}
			if t.Name == "memory_search_messages" {
				types = []string{memorypkg.MessageTypeRaw}
			}
			server.AddTool(t, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
				if target == "" {
					return memoryToolErrorResult(memorypkg.ScopeUnavailable()), nil
				}
				args := normalizeMemoryArgs(req.Params.Arguments)
				searchReq, argErr := decodeMCPMemorySearchArguments(args, types)
				if argErr != nil {
					return memoryToolErrorResult(argErr), nil
				}
				if connector == nil {
					return memoryToolErrorResult(memorypkg.NewError(memorypkg.ErrUnavailable, "memory service is not initialized", true)), nil
				}
				resp, svcErr := connector.SearchMemoryRecords(ctx, target, searchReq)
				if svcErr != nil {
					return memoryToolErrorResult(svcErr), nil
				}
				return memoryToolSuccessResult(resp), nil
			})
		case "memory_read_record":
			server.AddTool(t, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
				if target == "" {
					return memoryToolErrorResult(memorypkg.ScopeUnavailable()), nil
				}
				id, argErr := decodeMemoryGetArguments(normalizeMemoryArgs(req.Params.Arguments))
				if argErr != nil {
					return memoryToolErrorResult(argErr), nil
				}
				if connector == nil {
					return memoryToolErrorResult(memorypkg.NewError(memorypkg.ErrUnavailable, "memory service is not initialized", true)), nil
				}
				record, svcErr := connector.GetMemoryRecord(ctx, target, id)
				if svcErr != nil {
					return memoryToolErrorResult(svcErr), nil
				}
				return memoryToolSuccessResult(record), nil
			})
		}
	}
	return server
}

func normalizeMemoryArgs(raw json.RawMessage) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []byte("{}")
	}
	return trimmed
}

func decodeMCPMemorySearchArguments(body []byte, types []string) (*memorypkg.SearchRequest, *memorypkg.Error) {
	if len(types) == 0 {
		return nil, memorypkg.InvalidArgument("fixed search types are invalid")
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(body)))
	tok, err := dec.Token()
	if err != nil {
		return nil, memorypkg.InvalidArgument("arguments must be a JSON object")
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, memorypkg.InvalidArgument("arguments must be a JSON object")
	}
	req := &memorypkg.SearchRequest{
		Types: append([]string(nil), types...), Limit: memorypkg.DefaultLimit, PreviewChars: memorypkg.DefaultPreviewChars,
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, memorypkg.InvalidArgument("invalid argument key")
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, memorypkg.InvalidArgument("invalid argument key")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, memorypkg.InvalidArgument("invalid value for argument " + key)
		}
		switch key {
		case "query", "host", "agent_id", "session_id", "user_id":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, memorypkg.InvalidArgument("invalid string value for argument " + key)
			}
			switch key {
			case "query":
				req.Query = value
			case "host":
				if strings.TrimSpace(value) != "" {
					host, hostErr := memorypkg.NormalizeHost(value)
					if hostErr != nil {
						return nil, hostErr
					}
					value = host
				}
				req.Host = value
			case "agent_id":
				req.AgentID = strings.TrimSpace(value)
			case "session_id":
				req.SessionID = strings.TrimSpace(value)
			case "user_id":
				req.UserID = strings.TrimSpace(value)
			}
		case "limit":
			var value int
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, memorypkg.InvalidArgument("limit must be an integer")
			}
			req.Limit = value
		case "preview_chars":
			var value int
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, memorypkg.InvalidArgument("preview_chars must be an integer")
			}
			req.PreviewChars = value
		default:
			return nil, memorypkg.InvalidArgument("unknown field: " + key)
		}
	}
	if _, err := dec.Token(); err != nil {
		return nil, memorypkg.InvalidArgument("invalid JSON arguments")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, memorypkg.InvalidArgument("unexpected trailing JSON data")
	}
	if argErr := memorypkg.ValidateSearchRequest(req); argErr != nil {
		return nil, argErr
	}
	return req, nil
}

func decodeMemoryGetArguments(body []byte) (string, *memorypkg.Error) {
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(body)))
	tok, err := dec.Token()
	if err != nil {
		return "", memorypkg.InvalidArgument("arguments must be a JSON object")
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return "", memorypkg.InvalidArgument("arguments must be a JSON object")
	}
	var id string
	hasID := false
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return "", memorypkg.InvalidArgument("invalid argument key")
		}
		key, ok := keyTok.(string)
		if !ok {
			return "", memorypkg.InvalidArgument("invalid argument key")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return "", memorypkg.InvalidArgument(fmt.Sprintf("invalid value for argument %s", key))
		}
		if key != "id" {
			return "", memorypkg.InvalidArgument("unknown field: " + key)
		}
		trimmed := bytes.TrimSpace(val)
		if len(trimmed) == 0 || trimmed[0] != '"' {
			return "", memorypkg.InvalidArgument("id must be a string")
		}
		if err := json.Unmarshal(trimmed, &id); err != nil {
			return "", memorypkg.InvalidArgument("id must be a string")
		}
		hasID = true
	}
	if _, err := dec.Token(); err != nil {
		return "", memorypkg.InvalidArgument("invalid JSON arguments")
	}
	if _, err := dec.Token(); err != io.EOF {
		return "", memorypkg.InvalidArgument("unexpected trailing JSON data")
	}
	if !hasID {
		return "", memorypkg.InvalidArgument("id is required")
	}
	if strings.TrimSpace(id) == "" {
		return "", memorypkg.InvalidArgument("id must not be empty or whitespace")
	}
	return id, nil
}

func memoryToolSuccessResult(payload any) *sdk.CallToolResult {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return memoryToolErrorResult(memorypkg.NewError(memorypkg.ErrUnavailable, "failed to encode response", true))
	}
	if sizeErr := memorypkg.CheckResponseSize(encoded, 0); sizeErr != nil {
		return memoryToolErrorResult(sizeErr)
	}
	return &sdk.CallToolResult{
		IsError:           false,
		StructuredContent: json.RawMessage(encoded),
		Content:           []sdk.Content{&sdk.TextContent{Text: string(encoded)}},
	}
}

func memoryToolErrorResult(agentErr *memorypkg.Error) *sdk.CallToolResult {
	if agentErr == nil {
		agentErr = memorypkg.NewError(memorypkg.ErrUnavailable, "internal server error", true)
	}
	encoded, err := json.Marshal(memorypkg.Envelope{Error: *agentErr})
	if err != nil {
		encoded = []byte(`{"error":{"code":"UNAVAILABLE","message":"internal server error","retryable":true}}`)
	}
	return &sdk.CallToolResult{
		IsError:           true,
		StructuredContent: json.RawMessage(encoded),
		Content:           []sdk.Content{&sdk.TextContent{Text: string(encoded)}},
	}
}
