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
	"encoding/json"
	"fmt"
	"strings"
)

// ServiceCallbacks supplies the in-process service implementations behind
// ServiceConnector so this package stays decoupled from the service layer.
type ServiceCallbacks struct {
	ListDatasets       func(ctx context.Context, page, pageSize int) ([]map[string]interface{}, int64, error)
	ListChats          func(ctx context.Context, page, pageSize int, orderby string, desc bool) ([]map[string]interface{}, int64, error)
	Retrieval          func(ctx context.Context, req RetrievalRequest) (*RetrievalOutput, error)
	ListDocuments      func(ctx context.Context, req ListDocumentsRequest) (*ListDocumentsOutput, error)
	ListDocumentChunks func(ctx context.Context, req ListDocumentChunksRequest) (*DocumentChunksOutput, error)
}

// ServiceConnector implements the Connector interface using in-process
// service layer calls, avoiding HTTP round-trips to self.
type ServiceConnector struct {
	callbacks ServiceCallbacks
}

// NewServiceConnector creates a ServiceConnector from service callbacks.
func NewServiceConnector(callbacks ServiceCallbacks) *ServiceConnector {
	return &ServiceConnector{callbacks: callbacks}
}

func (c *ServiceConnector) ListDatasets(ctx context.Context, page, pageSize int) (string, error) {
	if c.callbacks.ListDatasets == nil {
		return "", fmt.Errorf("list datasets service is not configured")
	}
	data, _, err := c.callbacks.ListDatasets(ctx, page, min(pageSize, 100))
	if err != nil {
		return "", err
	}
	return listText(data, false)
}

func (c *ServiceConnector) ListChats(ctx context.Context, page, pageSize int, orderby string, desc bool) (string, error) {
	if c.callbacks.ListChats == nil {
		return "", fmt.Errorf("list chats service is not configured")
	}
	data, _, err := c.callbacks.ListChats(ctx, page, pageSize, orderby, desc)
	if err != nil {
		return "", err
	}
	return listText(data, true)
}

func listText(data []map[string]any, chats bool) (string, error) {
	lines := make([]string, 0, len(data))
	for _, d := range data {
		description, ok := d["description"]
		if chats && !ok {
			description = ""
		}
		item := map[string]any{"id": d["id"], "name": d["name"], "description": description}
		b, err := json.Marshal(item)
		if err != nil {
			return "", err
		}
		lines = append(lines, string(b))
	}
	return strings.Join(lines, "\n"), nil
}

func (c *ServiceConnector) Retrieval(ctx context.Context, req RetrievalRequest) (*RetrievalOutput, error) {
	if c.callbacks.Retrieval == nil {
		return nil, fmt.Errorf("retrieval service is not configured")
	}
	return c.callbacks.Retrieval(ctx, req)
}

func (c *ServiceConnector) ListDocuments(ctx context.Context, req ListDocumentsRequest) (*ListDocumentsOutput, error) {
	if c.callbacks.ListDocuments == nil {
		return nil, fmt.Errorf("list documents service is not configured")
	}
	return c.callbacks.ListDocuments(ctx, req)
}

func (c *ServiceConnector) ListDocumentChunks(ctx context.Context, req ListDocumentChunksRequest) (*DocumentChunksOutput, error) {
	if c.callbacks.ListDocumentChunks == nil {
		return nil, fmt.Errorf("list document chunks service is not configured")
	}
	return c.callbacks.ListDocumentChunks(ctx, req)
}
