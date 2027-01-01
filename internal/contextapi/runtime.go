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
	"context"
	"fmt"

	"ragflow/internal/permission"
)

// Runtime owns the operation registry and is the single entry point for
// invoking a context operation from REST and MCP.
type Runtime struct {
	registry *registry
}

// NewRuntime builds the runtime with the built-in read-only knowledge
// operations. Registration errors are programming mistakes and panic at boot.
func NewRuntime() *Runtime {
	reg, err := newRegistry(knowledgeOperations()...)
	if err != nil {
		panic(fmt.Sprintf("contextapi: initialize registry: %v", err))
	}
	return &Runtime{registry: reg}
}

// Operations returns the registered operations in catalog order.
func (r *Runtime) Operations() []Operation {
	if r == nil || r.registry == nil {
		return nil
	}
	return r.registry.operations()
}

// Catalog returns the public operation listing.
func (r *Runtime) Catalog() []OperationInfo {
	if r == nil || r.registry == nil {
		return nil
	}
	return r.registry.catalog()
}

// Invoke runs one operation for the authenticated caller carried by ctx.
func (r *Runtime) Invoke(ctx context.Context, id string, args map[string]any) (Result, error) {
	if r == nil || r.registry == nil {
		return Result{}, serverError("context runtime is not initialized")
	}
	op, ok := r.registry.lookup(id)
	if !ok {
		return Result{}, notFound(fmt.Sprintf("unknown context operation %q", id))
	}
	userID := permission.UserIDFromContext(ctx)
	if userID == "" {
		return Result{}, unauthorized()
	}
	if args == nil {
		args = map[string]any{}
	}
	return op.Invoke(ctx, Input{
		Arguments: args,
		UserID:    userID,
		TenantID:  permission.TenantIDFromContext(ctx),
	})
}
