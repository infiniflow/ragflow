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

package contextapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

// OperationInfo is the public catalog entry for one context operation.
type OperationInfo struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	MCPName string `json:"mcp_name"`
}

type registry struct {
	mu   sync.RWMutex
	ops  []Operation
	byID map[string]int
}

func newRegistry(ops ...Operation) (*registry, error) {
	r := &registry{byID: make(map[string]int, len(ops))}
	for _, op := range ops {
		if err := r.register(op); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *registry) register(op Operation) error {
	if err := validateOperation(op); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byID[op.ID]; exists {
		return fmt.Errorf("contextapi: duplicate operation id %q", op.ID)
	}
	for _, existing := range r.ops {
		if existing.Method == op.Method && existing.Path == op.Path {
			return fmt.Errorf("contextapi: duplicate route %s %s", op.Method, op.Path)
		}
		if existing.MCPName == op.MCPName {
			return fmt.Errorf("contextapi: duplicate MCP tool %q", op.MCPName)
		}
	}
	r.byID[op.ID] = len(r.ops)
	r.ops = append(r.ops, op)
	return nil
}

func validateOperation(op Operation) error {
	if strings.TrimSpace(op.ID) == "" {
		return fmt.Errorf("contextapi: operation id is required")
	}
	if op.Method != http.MethodPost && op.Method != http.MethodGet {
		return fmt.Errorf("contextapi: operation %q has unsupported method %q", op.ID, op.Method)
	}
	if !strings.HasPrefix(op.Path, "/api/v1/context/") {
		return fmt.Errorf("contextapi: operation %q path %q must start with /api/v1/context/", op.ID, op.Path)
	}
	if strings.HasSuffix(op.Path, "/") {
		return fmt.Errorf("contextapi: operation %q path %q must not end with /", op.ID, op.Path)
	}
	if op.MCPName != MCPNameFor(op.ID) {
		return fmt.Errorf("contextapi: operation %q MCP name %q must be %q", op.ID, op.MCPName, MCPNameFor(op.ID))
	}
	if op.Invoke == nil {
		return fmt.Errorf("contextapi: operation %q has no invoke handler", op.ID)
	}
	var schema map[string]any
	if err := json.Unmarshal(op.InputSchema, &schema); err != nil {
		return fmt.Errorf("contextapi: operation %q input schema: %w", op.ID, err)
	}
	if schema == nil || schema["type"] != "object" {
		return fmt.Errorf("contextapi: operation %q input schema must be an object schema", op.ID)
	}
	return nil
}

func (r *registry) operations() []Operation {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Operation, len(r.ops))
	copy(out, r.ops)
	return out
}

func (r *registry) catalog() []OperationInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]OperationInfo, 0, len(r.ops))
	for _, op := range r.ops {
		out = append(out, OperationInfo{
			ID:      op.ID,
			Summary: op.Summary,
			Method:  op.Method,
			Path:    op.Path,
			MCPName: op.MCPName,
		})
	}
	return out
}

func (r *registry) lookup(id string) (Operation, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	idx, ok := r.byID[id]
	if !ok {
		return Operation{}, false
	}
	return r.ops[idx], true
}
