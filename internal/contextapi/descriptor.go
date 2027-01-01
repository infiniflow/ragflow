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

// Package contextapi defines RAGFlow's read-only Context API. One operation
// descriptor drives every surface: the REST routes under /api/v1/context, the
// ragflow_context_* MCP tools and the capability listing CLI clients read.
package contextapi

import (
	"context"
	"encoding/json"
	"strings"
)

// Operation is one read-only context capability.
type Operation struct {
	ID          string
	Summary     string
	Description string
	Method      string
	Path        string
	MCPName     string
	InputSchema json.RawMessage
	Invoke      func(context.Context, Input) (Result, error)
}

// Input is the call state handed to an operation's Invoke function.
type Input struct {
	Arguments map[string]any
	UserID    string
	TenantID  string
}

// Result is the text content an operation returns. ContentType names the
// encoding of Content ("text/xml" for the tool documents, "application/json"
// for metadata results).
type Result struct {
	ContentType string
	Content     string
}

// MCPNameFor derives the MCP tool name from an operation ID: dots become
// underscores under the ragflow_context_ prefix.
func MCPNameFor(id string) string {
	return "ragflow_context_" + strings.ReplaceAll(id, ".", "_")
}
