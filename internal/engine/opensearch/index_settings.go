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

package opensearch

import (
	"fmt"
	"path/filepath"
	"strings"

	"ragflow/internal/server/config"
)

const (
	indexTypeChunk   = "chunk"
	indexTypeDocMeta = "doc_meta"
	indexTypeSkill   = "skill"
	indexTypeMemory  = "memory"
)

var openSearchIndexTypeOrder = []string{
	indexTypeChunk,
	indexTypeDocMeta,
	indexTypeSkill,
	indexTypeMemory,
}

func validateOpenSearchIndexSettings(settings map[string]config.OpenSearchIndexSettings) error {
	for _, indexType := range openSearchIndexTypeOrder {
		entry, ok := settings[indexType]
		if !ok {
			continue
		}
		if err := validateOpenSearchIndexSetting(indexType, entry); err != nil {
			return err
		}
	}
	for indexType, entry := range settings {
		if !isOpenSearchIndexType(indexType) {
			if err := validateOpenSearchIndexSetting(indexType, entry); err != nil {
				return err
			}
		}
	}
	return nil
}

func isOpenSearchIndexType(indexType string) bool {
	switch indexType {
	case indexTypeChunk, indexTypeDocMeta, indexTypeSkill, indexTypeMemory:
		return true
	default:
		return false
	}
}

func validateOpenSearchIndexSetting(indexType string, settings config.OpenSearchIndexSettings) error {
	if settings.NumberOfShards != nil && *settings.NumberOfShards < 1 {
		return fmt.Errorf("os.index_settings.%s.number_of_shards must be at least 1, got %d", indexType, *settings.NumberOfShards)
	}
	if settings.NumberOfReplicas != nil && *settings.NumberOfReplicas < 0 {
		return fmt.Errorf("os.index_settings.%s.number_of_replicas must be non-negative, got %d", indexType, *settings.NumberOfReplicas)
	}
	return nil
}

func indexTypeForTemplate(templateName, indexPattern, mappingFileName string) string {
	base := filepath.Base(mappingFileName)
	switch base {
	case "os_mapping.json", "mapping.json":
		return indexTypeChunk
	case "doc_meta_es_mapping.json", "doc_meta_infinity_mapping.json":
		return indexTypeDocMeta
	case "skill_os_mapping.json", "skill_es_mapping.json":
		return indexTypeSkill
	}

	combined := strings.ToLower(templateName + " " + indexPattern)
	switch {
	case strings.Contains(combined, "doc_meta"):
		return indexTypeDocMeta
	case strings.Contains(combined, "skill"):
		return indexTypeSkill
	case strings.Contains(combined, "memory"):
		return indexTypeMemory
	default:
		return indexTypeChunk
	}
}

func (e *Engine) applyIndexSettings(indexType string, mapping map[string]interface{}) error {
	if e == nil || e.config == nil {
		return nil
	}
	settings, ok := e.config.IndexSettings[indexType]
	if !ok {
		return nil
	}
	if err := validateOpenSearchIndexSetting(indexType, settings); err != nil {
		return err
	}
	return applyOpenSearchIndexSettings(mapping, settings)
}

func applyOpenSearchIndexSettings(mapping map[string]interface{}, settings config.OpenSearchIndexSettings) error {
	if settings.NumberOfShards == nil && settings.NumberOfReplicas == nil {
		return nil
	}
	if mapping == nil {
		return nil
	}

	indexSettings, ok := mapping["settings"].(map[string]interface{})
	if !ok || indexSettings == nil {
		indexSettings = make(map[string]interface{})
		mapping["settings"] = indexSettings
	}

	nestedIndex, hasNested := indexSettings["index"].(map[string]interface{})
	useNested := false
	if hasNested && nestedIndex != nil {
		_, hasShards := nestedIndex["number_of_shards"]
		_, hasReplicas := nestedIndex["number_of_replicas"]
		useNested = hasShards || hasReplicas
	}
	if !useNested {
		_, flatShards := indexSettings["number_of_shards"]
		_, flatReplicas := indexSettings["number_of_replicas"]
		if !flatShards && !flatReplicas && hasNested && nestedIndex != nil {
			useNested = true
		}
	}

	if useNested {
		if !hasNested || nestedIndex == nil {
			nestedIndex = make(map[string]interface{})
			indexSettings["index"] = nestedIndex
		}
		if settings.NumberOfShards != nil {
			nestedIndex["number_of_shards"] = *settings.NumberOfShards
		}
		if settings.NumberOfReplicas != nil {
			nestedIndex["number_of_replicas"] = *settings.NumberOfReplicas
		}
		delete(indexSettings, "number_of_shards")
		delete(indexSettings, "number_of_replicas")
		return nil
	}

	if settings.NumberOfShards != nil {
		indexSettings["number_of_shards"] = *settings.NumberOfShards
	}
	if settings.NumberOfReplicas != nil {
		indexSettings["number_of_replicas"] = *settings.NumberOfReplicas
	}
	if hasNested && nestedIndex != nil {
		delete(nestedIndex, "number_of_shards")
		delete(nestedIndex, "number_of_replicas")
	}
	return nil
}
