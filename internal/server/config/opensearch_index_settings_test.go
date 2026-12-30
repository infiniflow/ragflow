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
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func parseOpenSearchYAML(t *testing.T, content string) (OpenSearchConfig, error) {
	t.Helper()
	v := viper.New()
	v.SetEnvPrefix("RAGFLOW")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(content)); err != nil {
		t.Fatalf("read config: %v", err)
	}
	c := &Config{}
	c.general.DocEngine = "opensearch"
	if err := c.ParseDocEngineConfig(v); err != nil {
		t.Fatalf("parse doc engine config: %v", err)
	}
	err := c.ParseOpenSearchIndexSettings(v)
	return c.GetOpenSearchConfig(), err
}

func TestParseOpenSearchIndexSettings(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		want OpenSearchIndexSettingsByType
	}{
		{name: "omitted", yaml: "os:\n  hosts: 'http://os:9200'\n"},
		{name: "empty section", yaml: "os:\n  index_settings:\n"},
		{name: "empty index type", yaml: "os:\n  index_settings:\n    chunk:\n"},
		{
			name: "all index types",
			yaml: `
os:
  index_settings:
    chunk: {number_of_shards: 3, number_of_replicas: 1}
    doc_meta: {number_of_shards: 4, number_of_replicas: 2}
    skill: {number_of_shards: 5, number_of_replicas: 3}
    memory: {number_of_shards: 6, number_of_replicas: 4}
`,
			want: OpenSearchIndexSettingsByType{
				Chunk:   OpenSearchIndexSettings{intPtr(3), intPtr(1)},
				DocMeta: OpenSearchIndexSettings{intPtr(4), intPtr(2)},
				Skill:   OpenSearchIndexSettings{intPtr(5), intPtr(3)},
				Memory:  OpenSearchIndexSettings{intPtr(6), intPtr(4)},
			},
		},
		{
			name: "partial overrides do not leak between types",
			yaml: `
os:
  index_settings:
    chunk: {number_of_shards: 3}
    memory: {number_of_replicas: 2}
`,
			want: OpenSearchIndexSettingsByType{
				Chunk:  OpenSearchIndexSettings{NumberOfShards: intPtr(3)},
				Memory: OpenSearchIndexSettings{NumberOfReplicas: intPtr(2)},
			},
		},
		{
			name: "explicit zero replicas",
			yaml: "os:\n  index_settings:\n    skill: {number_of_replicas: 0}\n",
			want: OpenSearchIndexSettingsByType{
				Skill: OpenSearchIndexSettings{NumberOfReplicas: intPtr(0)},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseOpenSearchYAML(t, tc.yaml)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.IndexSettings, tc.want) {
				t.Fatalf("index settings = %v, want %v",
					got.IndexSettings.exportConfigs(), tc.want.exportConfigs())
			}
		})
	}
}

func TestParseOpenSearchIndexSettingsRejectsInvalidValues(t *testing.T) {
	for _, indexType := range []string{"chunk", "doc_meta", "skill", "memory"} {
		for _, tc := range []struct{ field, value, want string }{
			{"number_of_shards", "1.5", "must be an integer"},
			{"number_of_shards", "2.0", "must be an integer"},
			{"number_of_shards", `"2"`, "must be an integer"},
			{"number_of_shards", "true", "must be an integer"},
			{"number_of_shards", "[2]", "must be an integer"},
			{"number_of_shards", "", "must be an integer"},
			{"number_of_shards", "99999999999999999999", "must be an integer"},
			{"number_of_shards", "0", "must be at least 1"},
			{"number_of_shards", "-1", "must be at least 1"},
			{"number_of_replicas", "0.5", "must be an integer"},
			{"number_of_replicas", `"0"`, "must be an integer"},
			{"number_of_replicas", "false", "must be an integer"},
			{"number_of_replicas", "", "must be an integer"},
			{"number_of_replicas", "-1", "must be at least 0"},
		} {
			t.Run(indexType+"/"+tc.field+"="+tc.value, func(t *testing.T) {
				_, err := parseOpenSearchYAML(t,
					"os:\n  index_settings:\n    "+indexType+":\n      "+tc.field+": "+tc.value+"\n")
				if err == nil {
					t.Fatal("expected an error")
				}
				key := "os.index_settings." + indexType + "." + tc.field
				if !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("error %q does not contain %q and %q", err, key, tc.want)
				}
			})
		}
	}
}

func TestParseOpenSearchIndexSettingsRejectsInvalidStructure(t *testing.T) {
	for _, tc := range []struct{ name, yaml, want string }{
		{"unknown index type", "{chunks: {number_of_shards: 2}}", "os.index_settings has unknown keys: chunks"},
		{"unknown setting", "{chunk: {shards: 2}}", "os.index_settings.chunk has unknown keys: shards"},
		{"scalar section", "2", "os.index_settings must be a mapping"},
		{"scalar index type", "{chunk: 2}", "os.index_settings.chunk must be a mapping"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseOpenSearchYAML(t, "os:\n  index_settings: "+tc.yaml+"\n")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestParseOpenSearchIndexSettingsEnvironment keeps index settings consistent
// with the other os.* keys, which accept RAGFLOW_OS_* overrides.
func TestParseOpenSearchIndexSettingsEnvironment(t *testing.T) {
	const replicas = "RAGFLOW_OS_INDEX_SETTINGS_CHUNK_NUMBER_OF_REPLICAS"

	t.Run("without a config section", func(t *testing.T) {
		t.Setenv(replicas, "2")
		got, err := parseOpenSearchYAML(t, "")
		if err != nil {
			t.Fatal(err)
		}
		want := OpenSearchIndexSettingsByType{Chunk: OpenSearchIndexSettings{NumberOfReplicas: intPtr(2)}}
		if !reflect.DeepEqual(got.IndexSettings, want) {
			t.Fatalf("index settings = %v", got.IndexSettings.exportConfigs())
		}
	})
	t.Run("overrides the file", func(t *testing.T) {
		t.Setenv(replicas, "0")
		got, err := parseOpenSearchYAML(t,
			"os:\n  index_settings:\n    chunk: {number_of_shards: 3, number_of_replicas: 1}\n")
		if err != nil {
			t.Fatal(err)
		}
		want := OpenSearchIndexSettingsByType{Chunk: OpenSearchIndexSettings{intPtr(3), intPtr(0)}}
		if !reflect.DeepEqual(got.IndexSettings, want) {
			t.Fatalf("index settings = %v", got.IndexSettings.exportConfigs())
		}
	})
	for _, value := range []string{"1.5", "-1", "two"} {
		t.Run("rejects "+value, func(t *testing.T) {
			t.Setenv(replicas, value)
			if _, err := parseOpenSearchYAML(t, ""); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestOpenSearchExportIndexSettings(t *testing.T) {
	if _, present := (OpenSearchConfig{}).ExportConfigs()["index_settings"]; present {
		t.Fatal("unset index settings must not be exported")
	}
	got := OpenSearchConfig{IndexSettings: OpenSearchIndexSettingsByType{
		Chunk: OpenSearchIndexSettings{NumberOfReplicas: intPtr(0)},
	}}.ExportConfigs()["index_settings"]
	want := map[string]interface{}{"chunk": map[string]interface{}{"number_of_replicas": 0}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("exported index settings = %#v, want %#v", got, want)
	}
}
