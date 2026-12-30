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

package esoscommon

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ragflow/internal/entity"
)

// ChunkResults projects the shared search hit format of Elasticsearch and OpenSearch.
type ChunkResults struct{}

// GetFields returns the requested stored fields keyed by chunk ID.
func (ChunkResults) GetFields(chunks []map[string]any, fields []string) map[string]map[string]any {
	result := make(map[string]map[string]any)
	if len(fields) == 0 {
		return result
	}
	for _, chunk := range chunks {
		id, ok := chunkID(chunk)
		if !ok {
			continue
		}
		if current, _ := chunk["id"].(string); current == "" {
			chunk["id"] = id
		}
		row := make(map[string]any)
		for _, key := range fields {
			if value := chunk[key]; value != nil {
				row[key] = projectField(key, value)
			}
		}
		if len(row) > 0 {
			result[id] = row
		}
	}
	return result
}

func projectField(key string, value any) any {
	switch v := value.(type) {
	case map[string]any:
		if entity.IsChunkObject(key) {
			return v
		}
		// Rank features are consumed as JSON by the reranker.
		if data, err := json.Marshal(v); err == nil {
			return string(data)
		}
	case []any:
		if len(v) != 1 {
			return v
		}
		if _, nested := v[0].([]any); nested {
			return v
		}
		value = v[0]
	}
	switch value.(type) {
	case string:
		return value
	case int, float64:
		if key == "available_int" {
			return value
		}
	}
	return fmt.Sprint(value)
}

func countChunkTags(counts map[string]int, field string, value any) {
	switch v := value.(type) {
	case string:
		separator := ","
		if field == "tag_kwd" && strings.Contains(v, "###") {
			separator = "###"
		}
		for tag := range strings.SplitSeq(v, separator) {
			countAggregationTag(counts, tag)
		}
	case []any:
		for _, item := range v {
			if tag, ok := item.(string); ok {
				countAggregationTag(counts, tag)
			}
		}
	}
}

// GetAggregation aggregates chunk values by field name
// Input: [{"docnm_kwd": "docA"}, {"docnm_kwd": "docA"}, {"docnm_kwd": "docB"}]
// Returns: [{"key": "docA", "count": 2}, {"key": "docB", "count": 1}]
func (ChunkResults) GetAggregation(chunks []map[string]interface{}, fieldName string) []map[string]interface{} {
	if len(chunks) == 0 || fieldName == "" {
		return []map[string]interface{}{}
	}

	tagCounts := make(map[string]int)
	for _, chunk := range chunks {
		countChunkTags(tagCounts, fieldName, chunk[fieldName])
	}

	if len(tagCounts) == 0 {
		return []map[string]interface{}{}
	}

	tags := make([]string, 0, len(tagCounts))
	for tag := range tagCounts {
		tags = append(tags, tag)
	}
	slices.SortFunc(tags, func(a, b string) int {
		if byCount := cmp.Compare(tagCounts[b], tagCounts[a]); byCount != 0 {
			return byCount
		}
		return cmp.Compare(a, b)
	})

	result := make([]map[string]interface{}, len(tags))
	for i, tag := range tags {
		result[i] = map[string]interface{}{"key": tag, "count": tagCounts[tag]}
	}

	return result
}

// GetChunkIDs returns the logical ID of each hit.
func (ChunkResults) GetChunkIDs(chunks []map[string]interface{}) []string {
	ids := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		if id, ok := chunkID(chunk); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// GetHighlight returns highlighted text for matching keywords
func (ChunkResults) GetHighlight(chunks []map[string]interface{}, keywords []string, fieldName string) map[string]string {
	result := make(map[string]string)
	pattern := compileHighlightPattern(keywords)

	for _, chunk := range chunks {
		docID, ok := chunkID(chunk)
		if !ok {
			continue
		}

		txt, ok := chunk[fieldName].(string)
		if !ok {
			continue
		}
		if pattern != nil {
			txt = pattern.ReplaceAllString(txt, "<em>$0</em>")
		}
		result[docID] = txt
	}
	return result
}
