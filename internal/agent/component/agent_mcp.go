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

package component

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	einotool "github.com/cloudwego/eino/components/tool"
	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	agenttool "ragflow/internal/agent/tool"
	"ragflow/internal/dao"
	mcpclient "ragflow/internal/mcp/client"
	"ragflow/internal/permission"
	servercfg "ragflow/internal/server"
)

var invalidMCPFunctionChar = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// buildAgentMCPTools binds the saved tool selection to servers the canvas can use.
// Keep the canvas allowlist, but refresh the retrieval contract before model use.
func buildAgentMCPTools(ctx context.Context, db *gorm.DB, raw any, timeout time.Duration) ([]einotool.BaseTool, error) {
	if raw == nil {
		return nil, nil
	}
	var selections []struct {
		ID    string                    `json:"mcp_id"`
		Tools map[string]mcpclient.Tool `json:"tools"`
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("encode Agent MCP configuration: %w", err)
	}
	if err := json.Unmarshal(data, &selections); err != nil {
		return nil, fmt.Errorf("decode Agent MCP configuration: %w", err)
	}
	var tools []einotool.BaseTool
	for _, selection := range selections {
		if len(selection.Tools) == 0 {
			continue
		}
		state, err := runtime.GetStateFromContext(ctx)
		if err != nil || state == nil || db == nil {
			return nil, fmt.Errorf("MCP server %q: missing runtime tenant or database", selection.ID)
		}
		userID, _ := state.GetSysString("user_id")
		canvasID, _ := state.GetSysString("canvas_id")
		if strings.TrimSpace(userID) == "" || strings.TrimSpace(canvasID) == "" {
			return nil, fmt.Errorf("MCP server %q: missing runtime user or canvas", selection.ID)
		}
		tenantID, _ := state.GetSysString("tenant_id")
		tenantID = strings.TrimSpace(tenantID)
		contextUserID := permission.UserIDFromContext(ctx)
		contextTenantID := permission.TenantIDFromContext(ctx)
		if contextUserID != "" && contextUserID != userID {
			return nil, permission.ErrIdentityMismatch
		}
		if contextTenantID != "" && tenantID != "" && contextTenantID != tenantID {
			return nil, permission.ErrIdentityMismatch
		}
		if contextUserID == "" || contextTenantID == "" {
			ctx = permission.WithIdentity(ctx, userID, tenantID)
		}
		checker := permission.NewDatabaseChecker(db)
		err = checker.CheckDependencies(
			ctx,
			permission.ResourceRef{Kind: permission.ResourceKindCanvas, ID: canvasID},
			[]permission.ResourceRef{{Kind: permission.ResourceKindMCPServer, ID: selection.ID}},
			permission.OperationRun,
			permission.OperationUse,
		)
		if err != nil {
			return nil, fmt.Errorf("MCP server %q: authorize canvas dependency: %w", selection.ID, err)
		}
		server, err := dao.NewMCPServerDAO().GetByID(ctx, db, selection.ID)
		if err != nil {
			return nil, fmt.Errorf("load MCP server %q: %w", selection.ID, err)
		}
		if server == nil {
			return nil, fmt.Errorf("load MCP server %q: %w", selection.ID, permission.ErrResourceNotFound)
		}
		headers := make(map[string]string, len(server.Headers))
		for key, value := range server.Headers {
			s, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("MCP server %q: header %q must be a string", selection.ID, key)
			}
			headers[key] = s
		}
		variables := make(map[string]string, len(server.Variables))
		for key, value := range server.Variables {
			variables[key] = fmt.Sprint(value)
		}
		allowPrivateHosts := servercfg.MCPAllowPrivateHosts()

		// Saved prompts may still tell the model to omit dataset IDs and
		// assume every passage is returned in full.
		if _, selected := selection.Tools[retrievalToolName]; selected {
			current, err := fetchRetrievalTool(ctx, mcpclient.FetchOptions{
				URL: server.URL, ServerType: server.ServerType, Headers: headers, Variables: variables,
				Timeout: timeout, AllowPrivateHosts: allowPrivateHosts,
			})
			if err != nil {
				return nil, fmt.Errorf("MCP server %q: refresh %s: %w", selection.ID, retrievalToolName, err)
			}
			// Some model APIs reject root oneOf. Keep the scope instructions and
			// both parameters here; the MCP server still enforces exclusivity.
			current.InputSchema = maps.Clone(current.InputSchema)
			delete(current.InputSchema, "oneOf")
			selection.Tools[retrievalToolName] = current
		}
		for _, name := range slices.Sorted(maps.Keys(selection.Tools)) {
			descriptor := selection.Tools[name]
			descriptor.Name = name
			adapter := agenttool.NewMCPToolAdapterWithOptions(descriptor, mcpclient.CallOptions{
				URL: server.URL, ServerType: server.ServerType, Headers: headers, Variables: variables, Timeout: timeout,
				AllowPrivateHosts: allowPrivateHosts,
			})
			// Keep the full index within OpenAI's 64-character limit so tools
			// remain distinct even when their normalized prefixes match.
			suffix := fmt.Sprintf("_%d", len(tools))
			base := invalidMCPFunctionChar.ReplaceAllString(name, "_")
			adapter.SetVisibleName(base[:min(len(base), 64-len(suffix))] + suffix)
			tools = append(tools, adapter)
		}
	}
	return tools, nil
}

const retrievalToolName = "ragflow_retrieval"

func fetchRetrievalTool(ctx context.Context, opts mcpclient.FetchOptions) (mcpclient.Tool, error) {
	// Match CallTool's transport default and protection for configured headers.
	if opts.ServerType == "" {
		opts.ServerType = mcpclient.TransportStreamableHTTP
	}
	if len(opts.Headers) > 0 && !strings.HasPrefix(strings.ToLower(opts.URL), "https://") {
		return mcpclient.Tool{}, fmt.Errorf("MCP refuses to send credential headers over cleartext http")
	}
	tools, err := mcpclient.FetchTools(ctx, opts)
	if err != nil {
		return mcpclient.Tool{}, err
	}
	for _, tool := range tools {
		if tool.Name == retrievalToolName && tool.InputSchema["type"] == "object" {
			return tool, nil
		}
	}
	return mcpclient.Tool{}, fmt.Errorf("tools/list did not return a retrieval tool with an object input schema")
}
