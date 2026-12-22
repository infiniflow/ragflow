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
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/server/config"
	"ragflow/internal/utility"
)

type jsonObject = map[string]interface{}

// fakeCluster stores created indices and templates like OpenSearch would, and
// records every write so a test can see what a restart touches.
type fakeCluster struct {
	*httptest.Server
	mu        sync.Mutex
	indices   map[string]jsonObject
	templates map[string]jsonObject
	writes    []string
}

func newFakeCluster(t *testing.T) *fakeCluster {
	t.Helper()
	c := &fakeCluster{indices: map[string]jsonObject{}, templates: map[string]jsonObject{}}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		var body jsonObject
		if data, _ := io.ReadAll(r.Body); len(data) > 0 {
			if err := json.Unmarshal(data, &body); err != nil {
				t.Errorf("%s %s: invalid body: %v", r.Method, r.URL.Path, err)
			}
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			c.writes = append(c.writes, r.Method+" "+r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		reply := `{"acknowledged":true}`
		switch {
		case r.Method == http.MethodGet && name == "":
			reply = `{"version":{"distribution":"opensearch","number":"2.19.0"}}`
		case r.Method == http.MethodHead:
			if _, ok := c.indices[name]; !ok {
				w.WriteHeader(http.StatusNotFound)
			}
			return
		case r.Method == http.MethodGet && strings.HasSuffix(name, "/_mapping"):
			index := strings.TrimSuffix(name, "/_mapping")
			data, _ := json.Marshal(jsonObject{index: jsonObject{"mappings": c.indices[index]["mappings"]}})
			reply = string(data)
		case r.Method == http.MethodPut && strings.HasPrefix(name, "_index_template/"):
			c.templates[strings.TrimPrefix(name, "_index_template/")] = body
		case r.Method == http.MethodPut && !strings.Contains(name, "/"):
			c.indices[name] = body
		}
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *fakeCluster) start(t *testing.T, settings config.OpenSearchIndexSettingsByType) *Engine {
	t.Helper()
	e, err := NewEngine(t.Context(), config.OpenSearchConfig{Hosts: c.URL, IndexSettings: settings})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	return e
}

// createIndices creates one index of every type and returns their names by type.
func createIndices(t *testing.T, e *Engine, suffix string) map[string]string {
	t.Helper()
	names := map[string]string{
		"chunk":    "ragflow_" + suffix,
		"doc_meta": "ragflow_doc_meta_" + suffix,
		"skill":    "skill_" + suffix,
		"memory":   "memory_" + suffix,
	}
	for _, store := range []struct{ name, dataset string }{
		{names["chunk"], "kb"}, {names["skill"], "skill"}, {names["memory"], "mem"},
	} {
		if err := e.CreateChunkStore(t.Context(), store.name, store.dataset, 768, "", ""); err != nil {
			t.Fatalf("CreateChunkStore(%s): %v", store.name, err)
		}
	}
	if err := e.CreateMetadataStore(t.Context(), suffix); err != nil {
		t.Fatalf("CreateMetadataStore: %v", err)
	}
	return names
}

// useProjectRoot makes the bundled mapping files visible to the loaders that
// resolve them relative to the working directory. Without it, those loaders
// use their inline fallback mappings.
func useProjectRoot(t *testing.T) {
	t.Helper()
	path, err := utility.FindConfFileInProject("os_mapping.json")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Dir(filepath.Dir(*path)))
}

// splitSettings separates the shard and replica counts from everything else in
// a request body, and fails when either count is spelled more than once.
func splitSettings(t *testing.T, body jsonObject) (counts [2]float64, rest jsonObject) {
	t.Helper()
	settings, _ := body["settings"].(jsonObject)
	index, _ := settings["index"].(jsonObject)
	flat, nested := jsonObject{}, jsonObject{}
	maps.Copy(flat, settings)
	maps.Copy(nested, index)
	delete(flat, "index")
	for i, name := range []string{"number_of_shards", "number_of_replicas"} {
		found := 0
		for _, spelling := range []struct {
			in  jsonObject
			key string
		}{{flat, name}, {flat, "index." + name}, {nested, name}} {
			if value, ok := spelling.in[spelling.key]; ok {
				found++
				counts[i], _ = value.(float64)
				delete(spelling.in, spelling.key)
			}
		}
		if found != 1 {
			t.Fatalf("%s is set %d times in %v", name, found, settings)
		}
	}
	return counts, jsonObject{"flat": flat, "index": nested, "mappings": body["mappings"]}
}

func count(n int) *int { return &n }

func TestIndexSettingsForEveryIndexType(t *testing.T) {
	bundled := map[string][2]float64{"chunk": {2, 0}, "doc_meta": {2, 0}, "skill": {1, 0}, "memory": {1, 0}}
	// The inline chunk fallback has always used one shard.
	fallback := map[string][2]float64{"chunk": {1, 0}, "doc_meta": {2, 0}, "skill": {1, 0}, "memory": {1, 0}}

	for _, source := range []struct {
		name     string
		setup    func(*testing.T)
		defaults map[string][2]float64
	}{
		{"mapping files", useProjectRoot, bundled},
		{"fallback mappings", func(t *testing.T) { t.Chdir(t.TempDir()) }, fallback},
	} {
		for _, tc := range []struct {
			name     string
			settings config.OpenSearchIndexSettingsByType
			want     map[string][2]float64 // types not listed keep their defaults
		}{
			{name: "omitted"},
			{
				name: "all types",
				settings: config.OpenSearchIndexSettingsByType{
					Chunk:   config.OpenSearchIndexSettings{NumberOfShards: count(3), NumberOfReplicas: count(1)},
					DocMeta: config.OpenSearchIndexSettings{NumberOfShards: count(4), NumberOfReplicas: count(2)},
					Skill:   config.OpenSearchIndexSettings{NumberOfShards: count(5), NumberOfReplicas: count(3)},
					Memory:  config.OpenSearchIndexSettings{NumberOfShards: count(6), NumberOfReplicas: count(4)},
				},
				want: map[string][2]float64{"chunk": {3, 1}, "doc_meta": {4, 2}, "skill": {5, 3}, "memory": {6, 4}},
			},
			{
				name: "only shards",
				settings: config.OpenSearchIndexSettingsByType{
					Chunk:   config.OpenSearchIndexSettings{NumberOfShards: count(7)},
					DocMeta: config.OpenSearchIndexSettings{NumberOfShards: count(7)},
					Skill:   config.OpenSearchIndexSettings{NumberOfShards: count(7)},
					Memory:  config.OpenSearchIndexSettings{NumberOfShards: count(7)},
				},
				want: map[string][2]float64{"chunk": {7, 0}, "doc_meta": {7, 0}, "skill": {7, 0}, "memory": {7, 0}},
			},
			{
				name: "only replicas on two types",
				settings: config.OpenSearchIndexSettingsByType{
					DocMeta: config.OpenSearchIndexSettings{NumberOfReplicas: count(2)},
					Memory:  config.OpenSearchIndexSettings{NumberOfReplicas: count(2)},
				},
				want: map[string][2]float64{"doc_meta": {2, 2}, "memory": {1, 2}},
			},
			{
				name: "explicit zero replicas",
				settings: config.OpenSearchIndexSettingsByType{
					Chunk:  config.OpenSearchIndexSettings{NumberOfShards: count(3), NumberOfReplicas: count(0)},
					Memory: config.OpenSearchIndexSettings{NumberOfShards: count(3), NumberOfReplicas: count(0)},
				},
				want: map[string][2]float64{"chunk": {3, 0}, "memory": {3, 0}},
			},
		} {
			t.Run(source.name+"/"+tc.name, func(t *testing.T) {
				source.setup(t)
				baseline := newFakeCluster(t)
				baseNames := createIndices(t, baseline.start(t, config.OpenSearchIndexSettingsByType{}), "t")
				cluster := newFakeCluster(t)
				names := createIndices(t, cluster.start(t, tc.settings), "t")

				for indexType, name := range names {
					want, ok := tc.want[indexType]
					if !ok {
						want = source.defaults[indexType]
					}
					got, rest := splitSettings(t, cluster.indices[name])
					if got != want {
						t.Errorf("%s shards/replicas = %v, want %v", indexType, got, want)
					}
					_, baseRest := splitSettings(t, baseline.indices[baseNames[indexType]])
					if !reflect.DeepEqual(rest, baseRest) {
						t.Errorf("%s: overrides changed unrelated settings or mappings", indexType)
					}
				}
			})
		}
	}
}

func TestIndexSettingsKeepKNN(t *testing.T) {
	useProjectRoot(t)
	settings := config.OpenSearchIndexSettings{NumberOfShards: count(3), NumberOfReplicas: count(1)}
	cluster := newFakeCluster(t)
	names := createIndices(t, cluster.start(t, config.OpenSearchIndexSettingsByType{
		Chunk: settings, Skill: settings, Memory: settings,
	}), "t")
	for _, indexType := range []string{"chunk", "skill", "memory"} {
		_, rest := splitSettings(t, cluster.indices[names[indexType]])
		if rest["index"].(jsonObject)["knn"] != true {
			t.Errorf("%s lost index.knn: %v", indexType, rest["index"])
		}
	}
}

// TestTemplatesMatchDirectlyCreatedIndices covers the two types that have a
// startup template. An index created implicitly from the template must get the
// same settings as one created explicitly.
func TestTemplatesMatchDirectlyCreatedIndices(t *testing.T) {
	useProjectRoot(t)
	for _, tc := range []struct {
		name     string
		settings config.OpenSearchIndexSettingsByType
		chunk    [2]float64
		docMeta  [2]float64
	}{
		{name: "defaults", chunk: [2]float64{2, 0}, docMeta: [2]float64{2, 0}},
		{
			name: "overrides",
			settings: config.OpenSearchIndexSettingsByType{
				Chunk:   config.OpenSearchIndexSettings{NumberOfShards: count(3), NumberOfReplicas: count(1)},
				DocMeta: config.OpenSearchIndexSettings{NumberOfReplicas: count(2)},
			},
			chunk:   [2]float64{3, 1},
			docMeta: [2]float64{2, 2},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster := newFakeCluster(t)
			names := createIndices(t, cluster.start(t, tc.settings), "t")
			if len(cluster.templates) != 2 {
				t.Fatalf("templates = %v, want 2", len(cluster.templates))
			}
			for _, check := range []struct {
				template, indexType string
				want                [2]float64
			}{
				{"ragflow_mapping", "chunk", tc.chunk},
				{"ragflow_doc_meta_mapping", "doc_meta", tc.docMeta},
			} {
				template, _ := cluster.templates[check.template]["template"].(jsonObject)
				got, _ := splitSettings(t, template)
				if got != check.want {
					t.Errorf("%s shards/replicas = %v, want %v", check.template, got, check.want)
				}
				direct := cluster.indices[names[check.indexType]]
				if !reflect.DeepEqual(template["settings"], direct["settings"]) {
					t.Errorf("%s settings differ from a directly created %s index", check.template, check.indexType)
				}
			}
		})
	}
}

func TestRestartLeavesExistingIndicesUnchanged(t *testing.T) {
	useProjectRoot(t)
	cluster := newFakeCluster(t)
	oldNames := createIndices(t, cluster.start(t, config.OpenSearchIndexSettingsByType{}), "old")
	before := maps.Clone(cluster.indices)
	cluster.writes = nil

	settings := config.OpenSearchIndexSettings{NumberOfShards: count(5), NumberOfReplicas: count(2)}
	restarted := cluster.start(t, config.OpenSearchIndexSettingsByType{
		Chunk: settings, DocMeta: settings, Skill: settings, Memory: settings,
	})
	createIndices(t, restarted, "old")

	for _, write := range cluster.writes {
		if !strings.HasPrefix(write, "PUT /_index_template/") && !strings.HasSuffix(write, "/_mapping") {
			t.Errorf("restart sent %q", write)
		}
	}
	for indexType, name := range oldNames {
		if !reflect.DeepEqual(cluster.indices[name], before[name]) {
			t.Errorf("existing %s index changed", indexType)
		}
	}
	for indexType, name := range createIndices(t, restarted, "new") {
		if got, _ := splitSettings(t, cluster.indices[name]); got != [2]float64{5, 2} {
			t.Errorf("new %s index shards/replicas = %v, want [5 2]", indexType, got)
		}
	}
	for name, body := range cluster.templates {
		if got, _ := splitSettings(t, body["template"].(jsonObject)); got != [2]float64{5, 2} {
			t.Errorf("template %s shards/replicas = %v, want [5 2]", name, got)
		}
	}
}

func TestApplyIndexSettingsReplacesEverySpelling(t *testing.T) {
	mapping := jsonObject{"settings": jsonObject{
		"number_of_shards":         1,
		"index.number_of_shards":   1,
		"index.number_of_replicas": 0,
		"refresh_interval":         "1s",
	}}
	err := applyIndexSettings(mapping, config.OpenSearchIndexSettings{NumberOfShards: count(3), NumberOfReplicas: count(1)})
	if err != nil {
		t.Fatal(err)
	}
	want := jsonObject{"settings": jsonObject{
		"refresh_interval": "1s",
		"index":            jsonObject{"number_of_shards": 3, "number_of_replicas": 1},
	}}
	if !reflect.DeepEqual(mapping, want) {
		t.Fatalf("mapping = %v, want %v", mapping, want)
	}

	malformed := jsonObject{"settings": jsonObject{"index": "invalid"}}
	if err := applyIndexSettings(malformed, config.OpenSearchIndexSettings{NumberOfShards: count(3)}); err == nil {
		t.Fatal("expected an error for a malformed settings object")
	}
}

// TestIndexSettingsLeaveElasticsearchMappingsUnchanged checks that OpenSearch
// overrides cannot reach the mapping builders shared with Elasticsearch.
func TestIndexSettingsLeaveElasticsearchMappingsUnchanged(t *testing.T) {
	useProjectRoot(t)
	build := func() []jsonObject {
		skill, err := esoscommon.LoadSkillMapping("conf/skill_es_mapping.json", esoscommon.ESVectorField)
		if err != nil {
			t.Fatal(err)
		}
		return []jsonObject{
			skill,
			esoscommon.GetDefaultSkillMapping(esoscommon.ESVectorField),
			esoscommon.GetMemoryMessageMapping(768, esoscommon.ESVectorField),
		}
	}
	before := build()
	settings := config.OpenSearchIndexSettings{NumberOfShards: count(5), NumberOfReplicas: count(2)}
	createIndices(t, newFakeCluster(t).start(t, config.OpenSearchIndexSettingsByType{
		Chunk: settings, DocMeta: settings, Skill: settings, Memory: settings,
	}), "t")
	if !reflect.DeepEqual(build(), before) {
		t.Fatal("Elasticsearch mappings changed")
	}
	memory := before[2]["settings"].(jsonObject)
	if memory["number_of_shards"] != 1 || memory["number_of_replicas"] != 0 {
		t.Fatalf("Elasticsearch memory settings = %v", memory)
	}
}
