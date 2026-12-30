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

	"ragflow/internal/server/config"
)

// indexSettings returns the configured per-type overrides, or none for an
// engine built without a config.
func (e *Engine) indexSettings() config.OpenSearchIndexSettingsByType {
	if e.config == nil {
		return config.OpenSearchIndexSettingsByType{}
	}
	return e.config.IndexSettings
}

// applyIndexSettings writes the configured shard and replica counts into an
// index-create or template mapping. OpenSearch treats settings.<name>,
// settings["index.<name>"] and settings.index.<name> as the same setting, so
// an override removes the other spellings and is written once under
// settings.index. Settings that are not configured are left untouched.
func applyIndexSettings(mapping map[string]interface{}, overrides config.OpenSearchIndexSettings) error {
	for _, override := range []struct {
		name  string
		value *int
	}{
		{"number_of_shards", overrides.NumberOfShards},
		{"number_of_replicas", overrides.NumberOfReplicas},
	} {
		if override.value == nil {
			continue
		}
		settings, err := childObject(mapping, "settings")
		if err != nil {
			return err
		}
		index, err := childObject(settings, "index")
		if err != nil {
			return err
		}
		delete(settings, override.name)
		delete(settings, "index."+override.name)
		index[override.name] = *override.value
	}
	return nil
}

// childObject returns parent[key] as an object, creating it when absent.
func childObject(parent map[string]interface{}, key string) (map[string]interface{}, error) {
	raw, ok := parent[key]
	if !ok || raw == nil {
		child := make(map[string]interface{})
		parent[key] = child
		return child, nil
	}
	child, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("index mapping %q must be an object, got %T", key, raw)
	}
	return child, nil
}
