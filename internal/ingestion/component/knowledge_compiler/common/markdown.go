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

package common

import (
	"strings"
)

// DeduplicateMarkdownBlocks removes repeated Markdown blocks while preserving
// their first occurrence and source order. Blank lines inside fenced code are
// kept within their fence so code blocks are treated as one block.
func DeduplicateMarkdownBlocks(markdown string) string {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	blocks := make([]string, 0)
	var current strings.Builder
	var fenceChar byte
	fenceLength := 0
	flush := func() {
		if block := strings.TrimSpace(current.String()); block != "" {
			blocks = append(blocks, block)
		}
		current.Reset()
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if fenceChar == 0 {
			fenceChar, fenceLength = markdownFence(trimmed)
		} else if markdownFenceEnd(trimmed, fenceChar, fenceLength) {
			fenceChar = 0
			fenceLength = 0
		}
		if trimmed == "" && fenceChar == 0 {
			flush()
			continue
		}
		if current.Len() > 0 {
			current.WriteByte('\n')
		}
		current.WriteString(line)
	}
	flush()

	seen := make(map[string]struct{}, len(blocks))
	unique := blocks[:0]
	for _, block := range blocks {
		key := block
		if !strings.Contains(block, "```") && !strings.Contains(block, "~~~") {
			key = strings.Join(strings.Fields(block), " ")
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, block)
	}
	return strings.Join(unique, "\n\n")
}

func markdownFence(line string) (byte, int) {
	if len(line) < 3 || (line[0] != '`' && line[0] != '~') {
		return 0, 0
	}
	length := 1
	for length < len(line) && line[length] == line[0] {
		length++
	}
	if length < 3 {
		return 0, 0
	}
	return line[0], length
}

func markdownFenceEnd(line string, fenceChar byte, fenceLength int) bool {
	length := 0
	for length < len(line) && line[length] == fenceChar {
		length++
	}
	return length >= fenceLength && strings.TrimSpace(line[length:]) == ""
}
