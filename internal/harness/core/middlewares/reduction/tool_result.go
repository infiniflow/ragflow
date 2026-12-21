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
	"fmt"
	"unicode/utf8"

	"ragflow/internal/harness/core/schema"
	"ragflow/internal/utility"
)

// TruncateToolResult truncates a tool result to the given max length.
// The truncation is applied at a rune boundary to avoid splitting UTF-8.
func TruncateToolResult(result string, maxLen int) string {
	if maxLen <= 0 || len(result) <= maxLen {
		return result
	}
	// Truncate at a rune boundary ([:maxLen] may split multi-byte chars).
	if maxLen > utf8.RuneCountInString(result) {
		return result
	}
	truncated := utility.TruncateRunes(result, maxLen)
	return fmt.Sprintf("%s\n...(truncated %d bytes)", truncated, len(result)-len(truncated))
}

// LastToolResult finds the last tool result message for a given tool name.
func LastToolResult(msgs []*schema.Message, toolName string) *schema.Message {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == schema.RoleTool && msgs[i].Name == toolName {
			return msgs[i]
		}
	}
	return nil
}
