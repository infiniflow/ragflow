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

package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

const (
	memoryAnswerMaxSourceLookups = 8
	memoryAnswerMaxSnippetRunes  = 600
)

func (s *MemoryService) memoryAnswerSnippetLookup(ctx context.Context, memory *entity.Memory, scope map[string]interface{}, validity memoryValidityFilter) func(MemoryAnswerReference) string {
	indexName := MemoryIndexName(memory.TenantID)
	datasets := []string{memory.ID} // The engine resolves the per-memory table when needed.
	rawContent := make(map[int64]string, memoryAnswerMaxSourceLookups)
	loadRaw := func(rawID string) string {
		id, err := strconv.ParseInt(strings.TrimSpace(rawID), 10, 64)
		if err != nil || id <= 0 {
			return ""
		}
		if content, lookedUp := rawContent[id]; lookedUp {
			return content
		}
		if len(rawContent) >= memoryAnswerMaxSourceLookups {
			return ""
		}
		rawContent[id] = "" // Cache missing and ineligible rows as well.
		docID := fmt.Sprintf("%s_%d", memory.ID, id)
		result, err := s.docEngine.GetChunk(ctx, indexName, docID, datasets)
		if err != nil {
			common.Warn(fmt.Sprintf("memory: could not read raw source %s: %v", docID, err))
			return ""
		}
		row, ok := result.(map[string]interface{})
		if !ok || row["message_type"] != "raw" || strings.TrimSpace(memoryStringParam(row["forget_at"])) != "" {
			return ""
		}
		if status := memoryStringParam(row["status"]); status == "0" || status == "false" {
			return ""
		}
		if memoryID := memoryStringParam(row["memory_id"]); memoryID != "" && memoryID != memory.ID {
			return ""
		}
		for _, key := range []string{"agent_id", "session_id", "user_id"} {
			if want := memoryStringParam(scope[key]); want != "" && memoryStringParam(row[key]) != want {
				return ""
			}
		}
		if !validity.matches(row) {
			return ""
		}
		content := memoryStringParam(row["content"])
		rawContent[id] = content
		return content
	}

	return func(reference MemoryAnswerReference) string {
		for _, source := range reference.Sources {
			if evidence := memoryAnswerBoundedSnippet(source.Evidence); evidence != "" {
				return evidence
			}
		}
		hasSourceLocation := false
		for _, source := range reference.Sources {
			rawID := source.RawMessageID
			if rawID != "" {
				hasSourceLocation = true
			}
			if source.StartByte < 0 || source.EndByte <= source.StartByte {
				continue
			}
			hasSourceLocation = true
			if rawID == "" {
				rawID = reference.SourceID
			}
			content := loadRaw(rawID)
			if snippet := memoryAnswerSliceSnippet(content, source.StartByte, source.EndByte); snippet != "" {
				return snippet
			}
		}
		if !hasSourceLocation {
			return memoryAnswerBoundedSnippet(loadRaw(reference.SourceID))
		}
		return ""
	}
}

func memoryAnswerSliceSnippet(content string, start, end int) string {
	end = min(end, len(content))
	// Drop any partial runes at the edges of the stored byte range.
	for start < end && !utf8.RuneStart(content[start]) {
		start++
	}
	for end > start && end < len(content) && !utf8.RuneStart(content[end]) {
		end--
	}
	if start >= end {
		return ""
	}
	return memoryAnswerBoundedSnippet(content[start:end])
}

func memoryAnswerBoundedSnippet(text string) string {
	text = strings.TrimSpace(text)
	count := 0
	for index := range text {
		if count == memoryAnswerMaxSnippetRunes {
			text = strings.TrimRightFunc(text[:index], unicode.IsSpace)
			break
		}
		count++
	}
	if !utf8.ValidString(text) {
		return ""
	}
	return text
}
