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

package config

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/viper"
)

const openSearchIndexSettingsKey = "os.index_settings"

// OpenSearchIndexSettings overrides the shard layout of newly created
// OpenSearch indices of one type. A nil field keeps the mapping's own value,
// which keeps an omitted setting distinct from an explicit zero.
type OpenSearchIndexSettings struct {
	NumberOfShards   *int `mapstructure:"number_of_shards"`
	NumberOfReplicas *int `mapstructure:"number_of_replicas"`
}

// OpenSearchIndexSettingsByType holds independent overrides for each index
// type. Nothing is inherited or shared between types.
type OpenSearchIndexSettingsByType struct {
	Chunk   OpenSearchIndexSettings `mapstructure:"chunk"`
	DocMeta OpenSearchIndexSettings `mapstructure:"doc_meta"`
	Skill   OpenSearchIndexSettings `mapstructure:"skill"`
	Memory  OpenSearchIndexSettings `mapstructure:"memory"`
}

// openSearchIndexSetting ties one configurable value to its key and minimum.
type openSearchIndexSetting struct {
	indexType string
	name      string
	minimum   int
	target    **int
}

func (s *OpenSearchIndexSettingsByType) fields() []openSearchIndexSetting {
	var fields []openSearchIndexSetting
	for _, t := range []struct {
		name     string
		settings *OpenSearchIndexSettings
	}{
		{"chunk", &s.Chunk},
		{"doc_meta", &s.DocMeta},
		{"skill", &s.Skill},
		{"memory", &s.Memory},
	} {
		fields = append(fields,
			openSearchIndexSetting{t.name, "number_of_shards", 1, &t.settings.NumberOfShards},
			openSearchIndexSetting{t.name, "number_of_replicas", 0, &t.settings.NumberOfReplicas},
		)
	}
	return fields
}

// ParseOpenSearchIndexSettings loads os.index_settings when OpenSearch is the
// document engine. Call it after GetEnvironments, because DOC_ENGINE can select
// the engine: an invalid value must not stop a server that uses another one.
func (c *Config) ParseOpenSearchIndexSettings(v *viper.Viper) error {
	if c.DocEngineType() != "opensearch" {
		return nil
	}
	settings, err := parseOpenSearchIndexSettings(v)
	if err != nil {
		return err
	}
	c.docEngine.OpenSearch.IndexSettings = settings
	return nil
}

// parseOpenSearchIndexSettings reads os.index_settings. viper's typed getters
// coerce "2", 1.5 and true to integers, so the raw values are checked instead.
func parseOpenSearchIndexSettings(v *viper.Viper) (OpenSearchIndexSettingsByType, error) {
	var parsed OpenSearchIndexSettingsByType
	fields := parsed.fields()

	known := make(map[string]map[string]bool)
	for _, f := range fields {
		if known[f.indexType] == nil {
			known[f.indexType] = make(map[string]bool)
		}
		known[f.indexType][f.name] = true
	}

	section, err := configMapping(openSearchIndexSettingsKey, v.Get(openSearchIndexSettingsKey))
	if err != nil {
		return parsed, err
	}
	if err := rejectUnknownKeys(openSearchIndexSettingsKey, section, known); err != nil {
		return parsed, err
	}

	values := make(map[string]map[string]interface{}, len(section))
	for indexType, names := range known {
		key := openSearchIndexSettingsKey + "." + indexType
		values[indexType], err = configMapping(key, section[indexType])
		if err != nil {
			return parsed, err
		}
		if err := rejectUnknownKeys(key, values[indexType], names); err != nil {
			return parsed, err
		}
	}

	for _, f := range fields {
		key := openSearchIndexSettingsKey + "." + f.indexType + "." + f.name
		raw, present := values[f.indexType][f.name]
		if present {
			if _, ok := raw.(int); !ok {
				return parsed, fmt.Errorf("%s must be an integer, got %v (%T)", key, raw, raw)
			}
		}
		// Every other os.* key accepts a RAGFLOW_OS_* environment override.
		// Those are always strings, and the file value was checked above, so a
		// string here can only come from the environment.
		effective := v.Get(key)
		if effective == nil {
			continue
		}
		n, err := coerceIndexSettingValue(key, f.minimum, effective)
		if err != nil {
			return parsed, err
		}
		*f.target = &n
	}
	return parsed, nil
}

// coerceIndexSettingValue converts an effective value and enforces its minimum.
// Environment overrides arrive as strings; file values were type-checked above.
func coerceIndexSettingValue(key string, minimum int, effective interface{}) (int, error) {
	var n int
	switch value := effective.(type) {
	case int:
		n = value
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return 0, fmt.Errorf("%s must be an integer, got %q from the environment", key, value)
		}
		n = parsed
	default:
		return 0, fmt.Errorf("%s must be an integer, got %v (%T)", key, effective, effective)
	}
	if n < minimum {
		return 0, fmt.Errorf("%s must be at least %d, got %d", key, minimum, n)
	}
	return n, nil
}

// configMapping returns raw as a mapping. An absent or empty section is nil.
func configMapping(key string, raw interface{}) (map[string]interface{}, error) {
	if raw == nil {
		return nil, nil
	}
	mapping, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("%s must be a mapping, got %v (%T)", key, raw, raw)
	}
	return mapping, nil
}

func rejectUnknownKeys[V any](key string, section map[string]interface{}, known map[string]V) error {
	var unknown []string
	for name := range section {
		if _, ok := known[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	supported := make([]string, 0, len(known))
	for name := range known {
		supported = append(supported, name)
	}
	sort.Strings(supported)
	return fmt.Errorf("%s has unknown keys: %s (supported: %s)", key,
		strings.Join(unknown, ", "), strings.Join(supported, ", "))
}

// exportConfigs returns only the settings that were configured.
func (s OpenSearchIndexSettingsByType) exportConfigs() map[string]interface{} {
	exported := make(map[string]interface{})
	for _, f := range s.fields() {
		if *f.target == nil {
			continue
		}
		settings, ok := exported[f.indexType].(map[string]interface{})
		if !ok {
			settings = make(map[string]interface{})
			exported[f.indexType] = settings
		}
		settings[f.name] = **f.target
	}
	return exported
}
