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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/viper"

	"ragflow/internal/server/config"
	"ragflow/internal/utility"
)

type osCapture struct {
	mu        sync.Mutex
	templates map[string]map[string]interface{}
	indices   map[string]map[string]interface{}
}

func chdirToRepoRoot(t *testing.T) {
	t.Helper()
	mappingPath, err := utility.FindConfFileInProject("os_mapping.json")
	if err != nil {
		t.Fatalf("FindConfFileInProject: %v", err)
	}
	t.Chdir(filepath.Dir(filepath.Dir(*mappingPath)))
}

func newOSCapture(t *testing.T) (*httptest.Server, *osCapture) {
	t.Helper()
	chdirToRepoRoot(t)
	capture := &osCapture{
		templates: make(map[string]map[string]interface{}),
		indices:   make(map[string]map[string]interface{}),
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/":
			_, _ = w.Write([]byte(`{"version":{"distribution":"opensearch","number":"2.19.0"}}`))
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_index_template/"):
			name := strings.TrimPrefix(r.URL.Path, "/_index_template/")
			var parsed map[string]interface{}
			if err := json.Unmarshal(body, &parsed); err == nil {
				capture.mu.Lock()
				capture.templates[name] = parsed
				capture.mu.Unlock()
			}
			_, _ = w.Write([]byte(`{"acknowledged":true}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/_cat/indices/"):
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodHead:
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/_mapping"):
			_, _ = w.Write([]byte(`{"acknowledged":true}`))
		case r.Method == http.MethodPut && !strings.HasPrefix(r.URL.Path, "/_"):
			name := strings.TrimPrefix(r.URL.Path, "/")
			var parsed map[string]interface{}
			if err := json.Unmarshal(body, &parsed); err == nil {
				capture.mu.Lock()
				capture.indices[name] = parsed
				capture.mu.Unlock()
			}
			_, _ = w.Write([]byte(`{"acknowledged":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(server.Close)
	return server, capture
}

func parseOSConfig(t *testing.T, yaml string) config.OpenSearchConfig {
	t.Helper()
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(yaml)); err != nil {
		t.Fatalf("ReadConfig: %v", err)
	}
	c := &config.Config{}
	if err := c.ParseDocEngineConfig(v); err != nil {
		t.Fatalf("ParseDocEngineConfig: %v", err)
	}
	return c.GetOpenSearchConfig()
}

func templateSettings(t *testing.T, body map[string]interface{}) map[string]interface{} {
	t.Helper()
	template, ok := body["template"].(map[string]interface{})
	if !ok {
		t.Fatalf("template body missing template object: %#v", body)
	}
	settings, ok := template["settings"].(map[string]interface{})
	if !ok {
		t.Fatalf("template body missing settings: %#v", template)
	}
	return settings
}

func assertNestedIndexSettings(t *testing.T, label string, settings map[string]interface{}, wantShards, wantReplicas float64) {
	t.Helper()
	index, ok := settings["index"].(map[string]interface{})
	if !ok {
		t.Fatalf("%s: settings.index missing: %#v", label, settings)
	}
	if got := index["number_of_shards"]; got != wantShards {
		t.Errorf("%s: number_of_shards = %v, want %v", label, got, wantShards)
	}
	if got := index["number_of_replicas"]; got != wantReplicas {
		t.Errorf("%s: number_of_replicas = %v, want %v", label, got, wantReplicas)
	}
	if _, exists := settings["number_of_shards"]; exists {
		t.Errorf("%s: conflicting flat number_of_shards emitted: %#v", label, settings)
	}
	if _, exists := settings["number_of_replicas"]; exists {
		t.Errorf("%s: conflicting flat number_of_replicas emitted: %#v", label, settings)
	}
}

func assertFlatIndexSettings(t *testing.T, label string, settings map[string]interface{}, wantShards, wantReplicas float64) {
	t.Helper()
	if got := settings["number_of_shards"]; got != wantShards {
		t.Errorf("%s: number_of_shards = %v, want %v", label, got, wantShards)
	}
	if got := settings["number_of_replicas"]; got != wantReplicas {
		t.Errorf("%s: number_of_replicas = %v, want %v", label, got, wantReplicas)
	}
	if index, ok := settings["index"].(map[string]interface{}); ok {
		if _, exists := index["number_of_shards"]; exists {
			t.Errorf("%s: conflicting nested number_of_shards emitted: %#v", label, settings)
		}
		if _, exists := index["number_of_replicas"]; exists {
			t.Errorf("%s: conflicting nested number_of_replicas emitted: %#v", label, settings)
		}
	}
}

func TestOpenSearchIndexSettingsAppliedToTemplatesAndIndices(t *testing.T) {
	server, capture := newOSCapture(t)
	osConfig := parseOSConfig(t, `
os:
  hosts: '`+server.URL+`'
  index_settings:
    chunk:
      number_of_shards: 3
      number_of_replicas: 1
    doc_meta:
      number_of_shards: 4
      number_of_replicas: 2
    skill:
      number_of_shards: 5
      number_of_replicas: 3
    memory:
      number_of_shards: 6
      number_of_replicas: 4
`)

	engine, err := NewEngine(t.Context(), osConfig)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	chunkTemplate, ok := capture.templates["ragflow_mapping"]
	if !ok {
		t.Fatal("chunk template was not registered")
	}
	assertNestedIndexSettings(t, "chunk template", templateSettings(t, chunkTemplate), 3, 1)
	docMetaTemplate, ok := capture.templates["ragflow_doc_meta_mapping"]
	if !ok {
		t.Fatal("doc_meta template was not registered")
	}
	assertNestedIndexSettings(t, "doc_meta template", templateSettings(t, docMetaTemplate), 4, 2)

	ctx := t.Context()
	if err := engine.CreateChunkStore(ctx, "ragflow_dataset", "dataset", 0, "", ""); err != nil {
		t.Fatalf("CreateChunkStore(chunk): %v", err)
	}
	if err := engine.CreateMetadataStore(ctx, "tenant"); err != nil {
		t.Fatalf("CreateMetadataStore: %v", err)
	}
	if err := engine.CreateChunkStore(ctx, "skill_test", "skill", 0, "", ""); err != nil {
		t.Fatalf("CreateChunkStore(skill): %v", err)
	}
	if err := engine.CreateChunkStore(ctx, "memory_test", "dataset", 128, "", ""); err != nil {
		t.Fatalf("CreateChunkStore(memory): %v", err)
	}

	chunkSettings := capture.indices["ragflow_dataset"]["settings"].(map[string]interface{})
	assertNestedIndexSettings(t, "chunk index", chunkSettings, 3, 1)
	chunkIndex := chunkSettings["index"].(map[string]interface{})
	if chunkIndex["knn"] != true || chunkIndex["refresh_interval"] != "1000ms" {
		t.Errorf("chunk index unrelated settings changed: %#v", chunkIndex)
	}

	docMetaSettings := capture.indices["ragflow_doc_meta_tenant"]["settings"].(map[string]interface{})
	assertNestedIndexSettings(t, "doc_meta index", docMetaSettings, 4, 2)

	skillSettings := capture.indices["skill_test"]["settings"].(map[string]interface{})
	assertNestedIndexSettings(t, "skill index", skillSettings, 5, 3)
	skillIndex := skillSettings["index"].(map[string]interface{})
	if skillIndex["knn"] != true || skillIndex["refresh_interval"] != "1000ms" {
		t.Errorf("skill index unrelated settings changed: %#v", skillIndex)
	}

	memorySettings := capture.indices["memory_test"]["settings"].(map[string]interface{})
	assertFlatIndexSettings(t, "memory index", memorySettings, 6, 4)
	memoryIndex := memorySettings["index"].(map[string]interface{})
	if memoryIndex["knn"] != true {
		t.Errorf("memory index knn setting changed: %#v", memoryIndex)
	}
}

func TestOpenSearchIndexSettingsPartialOverrideAndExplicitZero(t *testing.T) {
	server, capture := newOSCapture(t)
	osConfig := parseOSConfig(t, `
os:
  hosts: '`+server.URL+`'
  index_settings:
    chunk:
      number_of_replicas: 2
    doc_meta:
      number_of_shards: 5
    skill:
      number_of_shards: 7
      number_of_replicas: 0
`)

	engine, err := NewEngine(t.Context(), osConfig)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	assertNestedIndexSettings(t, "chunk template", templateSettings(t, capture.templates["ragflow_mapping"]), 2, 2)
	assertNestedIndexSettings(t, "doc_meta template", templateSettings(t, capture.templates["ragflow_doc_meta_mapping"]), 5, 0)

	ctx := t.Context()
	if err := engine.CreateChunkStore(ctx, "ragflow_dataset", "dataset", 0, "", ""); err != nil {
		t.Fatalf("CreateChunkStore(chunk): %v", err)
	}
	if err := engine.CreateMetadataStore(ctx, "tenant"); err != nil {
		t.Fatalf("CreateMetadataStore: %v", err)
	}
	if err := engine.CreateChunkStore(ctx, "skill_test", "skill", 0, "", ""); err != nil {
		t.Fatalf("CreateChunkStore(skill): %v", err)
	}
	if err := engine.CreateChunkStore(ctx, "memory_test", "dataset", 128, "", ""); err != nil {
		t.Fatalf("CreateChunkStore(memory): %v", err)
	}

	assertNestedIndexSettings(t, "chunk index", capture.indices["ragflow_dataset"]["settings"].(map[string]interface{}), 2, 2)
	assertNestedIndexSettings(t, "doc_meta index", capture.indices["ragflow_doc_meta_tenant"]["settings"].(map[string]interface{}), 5, 0)
	assertNestedIndexSettings(t, "skill index", capture.indices["skill_test"]["settings"].(map[string]interface{}), 7, 0)
	assertFlatIndexSettings(t, "memory index", capture.indices["memory_test"]["settings"].(map[string]interface{}), 1, 0)
}

func TestOpenSearchIndexSettingsRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name      string
		yaml      string
		wantError string
	}{
		{
			name: "zero shards",
			yaml: `
os:
  index_settings:
    chunk:
      number_of_shards: 0
`,
			wantError: "number_of_shards",
		},
		{
			name: "negative shards",
			yaml: `
os:
  index_settings:
    doc_meta:
      number_of_shards: -1
`,
			wantError: "number_of_shards",
		},
		{
			name: "negative replicas",
			yaml: `
os:
  index_settings:
    skill:
      number_of_replicas: -1
`,
			wantError: "number_of_replicas",
		},
		{
			name: "string shards",
			yaml: `
os:
  index_settings:
    memory:
      number_of_shards: "2"
`,
			wantError: "number_of_shards",
		},
		{
			name: "fractional replicas",
			yaml: `
os:
  index_settings:
    chunk:
      number_of_replicas: 1.5
`,
			wantError: "number_of_replicas",
		},
		{
			name: "boolean replicas",
			yaml: `
os:
  index_settings:
    chunk:
      number_of_replicas: true
`,
			wantError: "number_of_replicas",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := viper.New()
			v.SetConfigType("yaml")
			if err := v.ReadConfig(strings.NewReader(tc.yaml)); err != nil {
				t.Fatalf("ReadConfig: %v", err)
			}
			c := &config.Config{}
			err := c.ParseDocEngineConfig(v)
			if err == nil {
				t.Fatal("ParseDocEngineConfig() succeeded, want validation error")
			}
			if !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("ParseDocEngineConfig() error = %v, want substring %q", err, tc.wantError)
			}
		})
	}
}
