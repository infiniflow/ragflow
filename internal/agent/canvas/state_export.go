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

// Package canvas — public re-export of runtime.WithState.
//
// WithState attaches *CanvasState to ctx so GetStateFromContext can retrieve
// it. Used by cross-package callers (such as internal/ingestion/pipeline) and
// cross-package component tests.
package canvas

import (
	"context"

	"ragflow/internal/agent/runtime"
)

// WithState attaches *CanvasState to ctx for retrieval by
// GetStateFromContext. Delegates to runtime.WithState.
func WithState(ctx context.Context, s *CanvasState) context.Context {
	return runtime.WithState(ctx, s)
}
