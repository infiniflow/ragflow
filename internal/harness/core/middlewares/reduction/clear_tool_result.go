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

package reduction

import (
	"context"
	"strings"

	"ragflow/internal/harness/core"
	"ragflow/internal/harness/core/schema"
)

// ClearConfig configures the clear functionality.
type ClearConfig struct {
	// ExcludeTools lists tool names whose results should NOT be cleared.
	ExcludeTools []string
}

// ClearOldToolResults removes old tool call messages from state before model rewrite.
// This prevents the context window from being filled with stale tool results.
func ClearOldToolResults[M core.MessageType](ctx context.Context, state *core.TypedReActAgentState[M], exclude []string) *core.TypedReActAgentState[M] {
	if state == nil || len(state.Messages) == 0 {
		return state
	}
	cleaned := make([]M, 0, len(state.Messages))
	keepCount := 0
	for _, msg := range state.Messages {
		switch v := any(msg).(type) {
		case *schema.Message:
			if v.Role == schema.RoleTool && !isExcluded(v.Name, exclude) {
				if keepToolCall(cleaned, v) {
					cleaned = append(cleaned, msg)
				}
				continue
			}
		}
		cleaned = append(cleaned, msg)
		keepCount++
	}
	state.Messages = cleaned
	return state
}

func isExcluded(name string, exclude []string) bool {
	if name == "" {
		return false
	}
	for _, e := range exclude {
		if strings.EqualFold(name, e) {
			return true
		}
	}
	return false
}

// keepToolCall returns true if this tool result should be kept (most recent tool result per name).
func keepToolCall[M core.MessageType](existing []M, newMsg *schema.Message) bool {
	for i := len(existing) - 1; i >= 0; i-- {
		switch v := any(existing[i]).(type) {
		case *schema.Message:
			if v.Role == schema.RoleTool && v.Name == newMsg.Name {
				return false
			}
		}
	}
	return true
}
