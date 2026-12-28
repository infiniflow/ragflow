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

package handler

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"ragflow/internal/dao"
	"ragflow/internal/mcp"
	memorypkg "ragflow/internal/memory"
	"ragflow/internal/permission"
	"ragflow/internal/server/config"
	"ragflow/internal/service"
	dataset "ragflow/internal/service/dataset"
)

// MCPServerHandler handles MCP protocol requests (JSON-RPC over HTTP).
// It exposes RAGFlow capabilities as MCP tools to external AI clients.
type MCPServerHandler struct {
	listDatasetsFunc func(ctx context.Context, page, pageSize int) ([]map[string]interface{}, int64, error)
	listChatsFunc    func(ctx context.Context, page, pageSize int, orderby string, desc bool) ([]map[string]interface{}, int64, error)
	retrievalFunc    func(ctx context.Context, req mcp.RetrievalRequest) (*mcp.RetrievalOutput, error)
	memoryService    mcp.MemoryConnector
}

// SetMemoryService attaches the in-process read-only memory connector used by
// the dedicated Memory MCP endpoint.
func (h *MCPServerHandler) SetMemoryService(connector mcp.MemoryConnector) {
	if h != nil {
		h.memoryService = connector
	}
}

// NewMCPServerHandler shares the service callbacks between API and standalone transports.
func NewMCPServerHandler(ds *dataset.DatasetService, chats *service.ChatService) *MCPServerHandler {
	return &MCPServerHandler{
		listDatasetsFunc: func(ctx context.Context, page, pageSize int) ([]map[string]interface{}, int64, error) {
			return mcpListDatasets(ctx, ds, page, pageSize)
		},
		listChatsFunc: func(ctx context.Context, page, pageSize int, orderby string, desc bool) ([]map[string]interface{}, int64, error) {
			return mcpListChats(ctx, chats, page, pageSize, orderby, desc)
		},
		retrievalFunc: func(ctx context.Context, req mcp.RetrievalRequest) (*mcp.RetrievalOutput, error) {
			return mcpRetrieval(ctx, ds, req)
		},
	}
}

func (h *MCPServerHandler) newTransport(resolveUser func(context.Context, string) (string, error), opts mcp.Options) *mcp.Handler {
	return mcp.NewHandler(resolveUser, func() mcp.Connector {
		return mcp.NewServiceConnector(h.listDatasetsFunc, h.listChatsFunc, h.retrievalFunc)
	}, opts)
}

func (h *MCPServerHandler) newMemoryTransport(resolveUser func(context.Context, string) (string, error), memoryID string, opts mcp.Options) *mcp.Handler {
	return mcp.NewMemoryHandler(resolveUser, h.memoryService, memoryID, opts)
}

// NewStandalone validates the configured identity before creating transport sessions.
// Self-host mode intentionally gives trusted clients the configured user's identity;
// host mode resolves each request's credentials independently.
func (h *MCPServerHandler) NewStandalone(ctx context.Context, auth *AuthHandler, cfg config.MCPConfig) (*mcp.Handler, error) {
	resolveUser := func(ctx context.Context, authorization string) (string, error) {
		if cfg.LaunchMode == "self-host" {
			authorization = cfg.HostAPIKey
		}
		user, err := auth.ResolveMCPUser(ctx, authorization)
		if err != nil {
			return "", err
		}
		return user.ID, nil
	}
	if cfg.LaunchMode == "self-host" {
		authCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		_, err := resolveUser(authCtx, "")
		cancel()
		if err != nil {
			return nil, errors.New("invalid configured MCP API key")
		}
	}
	return h.newTransport(resolveUser, mcp.Options{SSE: cfg.SSE, StreamableHTTP: cfg.StreamableHTTP, JSONResponse: cfg.JSONResponse}), nil
}

// HandleMCP is the Gin handler for the MCP endpoint. It reads the JSON-RPC
// request body, creates a connector for the authenticated user, and returns
// the JSON-RPC response. The endpoint is placed behind AuthMiddleware so the
// user is already resolved from a user token or API key.
//
// @Summary MCP Endpoint (JSON-RPC over HTTP)
// @Tags mcp
// @Accept json
// @Produce json
// @Router /api/v1/mcp [post]
func (h *MCPServerHandler) HandleMCP(c *gin.Context) {
	hdl := h.newTransport(func(ctx context.Context, _ string) (string, error) {
		userID := permission.UserIDFromContext(ctx)
		if userID == "" {
			return "", permission.ErrUnauthenticated
		}
		return userID, nil
	}, mcp.Options{StreamableHTTP: true, JSONResponse: true})
	defer hdl.Close()
	request := c.Request.Clone(c.Request.Context())
	request.URL.Path = "/mcp"
	// Preserve the legacy REST contract: callers historically sent ordinary
	// JSON without Streamable HTTP's dual Accept header.
	if accept := request.Header.Get("Accept"); accept == "" || accept == "application/json" {
		request.Header.Set("Accept", "application/json, text/event-stream")
	}
	hdl.ServeHTTP(c.Writer, request)
}

// HandleMemoryMCP serves the standalone read-only Memory MCP tool group at
// POST /api/v1/mcp/memory. The target memory comes from the trusted
// X-RAGFlow-Memory request header; tools only expose the three fixed-scope
// read-only tools and never accept a memory ID argument.
func (h *MCPServerHandler) HandleMemoryMCP(c *gin.Context) {
	target := strings.TrimSpace(c.GetHeader(memorypkg.MemoryIDHeader))
	hdl := h.newMemoryTransport(func(ctx context.Context, _ string) (string, error) {
		userID := permission.UserIDFromContext(ctx)
		if userID == "" {
			return "", permission.ErrUnauthenticated
		}
		return userID, nil
	}, target, mcp.Options{StreamableHTTP: true, JSONResponse: true})
	defer hdl.Close()
	request := c.Request.Clone(c.Request.Context())
	request.URL.Path = "/mcp"
	if accept := request.Header.Get("Accept"); accept == "" || accept == "application/json" {
		request.Header.Set("Accept", "application/json, text/event-stream")
	}
	hdl.ServeHTTP(c.Writer, request)
}

// mcpListDatasets wraps DatasetService.ListDatasets for the MCP tool handler,
// filling in default values for parameters that the MCP tool does not expose.
func mcpListDatasets(ctx context.Context, ds *dataset.DatasetService, page, pageSize int) ([]map[string]interface{}, int64, error) {
	if permission.UserIDFromContext(ctx) == "" {
		return nil, 0, permission.ErrUnauthenticated
	}
	data, total, _, err := ds.ListDatasets(ctx,
		"", "", page, pageSize, []dao.OrderTerm{{Column: "create_time", Desc: true}},
		"", nil, "", "", nil, 0,
	)
	return data, total, err
}

// mcpListChats wraps ChatService.ListChats for the MCP tool handler,
// converting the typed response into a generic []map[string]interface{}.
func mcpListChats(ctx context.Context, chatService *service.ChatService, page, pageSize int, orderby string, desc bool) ([]map[string]interface{}, int64, error) {
	if permission.UserIDFromContext(ctx) == "" {
		return nil, 0, permission.ErrUnauthenticated
	}
	resp, err := chatService.ListChats(ctx, "1", "", "", "", page, pageSize, []dao.OrderTerm{{Column: orderby, Desc: desc}}, nil, 0)
	if err != nil {
		return nil, 0, err
	}
	var chatList []map[string]interface{}
	for _, chat := range resp.Chats {
		chatList = append(chatList, map[string]interface{}{
			"id":          chat.ID,
			"name":        chat.Name,
			"description": chat.Description,
		})
	}
	return chatList, resp.Total, nil
}
