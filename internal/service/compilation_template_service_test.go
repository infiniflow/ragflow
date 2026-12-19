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
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/knowledge_compiler/structure"

	"gopkg.in/yaml.v3"
)

// TestValidateTemplatePayload_AcceptsJSONMapConfig covers the create-from-UI
// regression: GroupTemplate.Config is an entity.JSONMap (a named map type), and
// ValidateTemplatePayload used a bare config.(map[string]interface{}) assertion
// that silently rejected it, surfacing as "102 invalid template config". Both
// the raw map and the JSONMap forms must validate identically.
func TestValidateTemplatePayload_AcceptsJSONMapConfig(t *testing.T) {
	cfg := map[string]interface{}{
		"kind": "graph",
		"entity": map[string]interface{}{
			"fields": []interface{}{
				map[string]interface{}{
					"type":        "organization",
					"description": "company",
				},
			},
		},
		"relation": map[string]interface{}{
			"fields": []interface{}{
				map[string]interface{}{
					"type":        "acquisition",
					"description": "took over",
				},
			},
		},
	}
	base := map[string]interface{}{
		"name": "tpl",
		"kind": "graph",
	}

	// 1) Raw map[string]interface{} payload (older path) must pass.
	raw := map[string]interface{}{}
	for k, v := range base {
		raw[k] = v
	}
	raw["config"] = cfg
	if err := ValidateTemplatePayload(raw, true); err != nil {
		t.Fatalf("raw map config rejected: %v", err)
	}

	// 2) entity.JSONMap payload (what the group create path builds from
	// GroupTemplate.Config) must also pass — this is the regression.
	jm := map[string]interface{}{}
	for k, v := range base {
		jm[k] = v
	}
	jm["config"] = entity.JSONMap(cfg)
	if err := ValidateTemplatePayload(jm, true); err != nil {
		t.Fatalf("entity.JSONMap config rejected: %v", err)
	}

	// 3) A non-map config is still an error.
	bad := map[string]interface{}{}
	for k, v := range base {
		bad[k] = v
	}
	bad["config"] = "not-a-map"
	if err := ValidateTemplatePayload(bad, true); err == nil {
		t.Fatal("non-map config should be rejected")
	}
}

func TestValidateTemplatePayloadCountsTextLimitsByRune(t *testing.T) {
	valid := map[string]interface{}{
		"name":        "模板",
		"description": strings.Repeat("描", 1024),
		"kind":        "graph",
		"config": map[string]interface{}{
			"global_rules": strings.Repeat("规", 4096),
			"entity": map[string]interface{}{
				"fields": []interface{}{map[string]interface{}{
					"type": "person", "description": strings.Repeat("人", 1024), "rule": strings.Repeat("则", 1024),
				}},
			},
			"relation": map[string]interface{}{"fields": []interface{}{}},
		},
	}
	if err := ValidateTemplatePayload(valid, true); err != nil {
		t.Fatalf("valid Unicode lengths rejected: %v", err)
	}

	invalid := map[string]interface{}{
		"name": "模板",
		"kind": "graph",
		"config": map[string]interface{}{
			"global_rules": strings.Repeat("规", 4097),
		},
	}
	if err := ValidateTemplatePayload(invalid, true); err == nil {
		t.Fatal("global_rules over 4096 Unicode characters should be rejected")
	}
}

func TestValidateTemplatePayloadChecksSectionShapes(t *testing.T) {
	for _, section := range []string{"entity", "relation", "claim", "concept"} {
		for _, tc := range []struct {
			name, value, message string
		}{
			{"string", `"not-an-object"`, capitalizeTitle(section) + " must be an object"},
			{"null", `null`, capitalizeTitle(section) + " must be an object"},
			{"array", `[]`, capitalizeTitle(section) + " must be an object"},
			{"fields_object", `{"fields":{}}`, capitalizeTitle(section) + " fields must be a list"},
			{"fields_string", `{"fields":"not-a-list"}`, capitalizeTitle(section) + " fields must be a list"},
			{"fields_null", `{"fields":null}`, capitalizeTitle(section) + " fields must be a list"},
		} {
			t.Run(section+"/"+tc.name, func(t *testing.T) {
				var config map[string]interface{}
				if err := json.Unmarshal([]byte(`{"`+section+`":`+tc.value+`}`), &config); err != nil {
					t.Fatal(err)
				}
				payload := map[string]interface{}{"name": "Template", "kind": "wiki", "config": config}
				if err := ValidateTemplatePayload(payload, true); err == nil || err.Error() != tc.message {
					t.Fatalf("validation = %v, want %q", err, tc.message)
				}
			})
		}
	}
}

func TestValidateTemplatePayloadAllowsOptionalAndEmptySections(t *testing.T) {
	for _, raw := range []string{
		`{}`,
		`{"entity":{},"relation":{},"claim":{},"concept":{}}`,
		`{"entity":{"fields":[]},"relation":{"fields":[]},"claim":{"fields":[]},"concept":{"fields":[]}}`,
		`{"entity":{"description":"Free-form extraction"},"relation":{"description":"Free-form relationships"},"synthesis":{"enabled":true}}`,
	} {
		var config map[string]interface{}
		if err := json.Unmarshal([]byte(raw), &config); err != nil {
			t.Fatal(err)
		}
		payload := map[string]interface{}{"name": "Template", "kind": "wiki", "config": config}
		if err := ValidateTemplatePayload(payload, true); err != nil {
			t.Fatalf("valid config %s rejected: %v", raw, err)
		}
	}
}

// TestLoadWikiPresets_FrontendContract pins the Python API contract of
// /v1/compilation-templates/wiki-presets: every preset must expose the
// "example" JSON key filled from the yaml "example" key. The Go port once
// emitted "page_example" while reading a yaml key that does not exist, so
// the frontend received undefined for preset.example and the "Add template"
// page crashed with "TypeError: Cannot read properties of undefined
// (reading 'trim')" as soon as the Wiki kind was selected.
func TestLoadWikiPresets_FrontendContract(t *testing.T) {
	// LoadWikiPresets resolves the preset directory from the working
	// directory, so run from the repo root where the data files live.
	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err = os.Chdir("../.."); err != nil {
		t.Fatalf("chdir to repo root: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWd) })

	svc := NewCompilationTemplateService()
	presets, err := svc.LoadWikiPresets()
	if err != nil {
		t.Fatalf("LoadWikiPresets: %v", err)
	}
	if len(presets) == 0 {
		t.Fatal("expected wiki presets to load from internal/ingestion/knowledge_compile")
	}
	for _, preset := range presets {
		if preset.Instruction == "" {
			t.Errorf("preset %q: empty instruction", preset.ID)
		}
		if preset.Example == "" {
			t.Errorf("preset %q: empty example (yaml key mismatch?)", preset.ID)
		}
		blob, merr := json.Marshal(preset)
		if merr != nil {
			t.Fatalf("marshal preset %q: %v", preset.ID, merr)
		}
		var decoded map[string]interface{}
		if uerr := json.Unmarshal(blob, &decoded); uerr != nil {
			t.Fatalf("unmarshal preset %q: %v", preset.ID, uerr)
		}
		if _, ok := decoded["example"]; !ok {
			t.Errorf("preset %q: JSON payload missing \"example\" key: %s", preset.ID, blob)
		}
		if _, ok := decoded["page_example"]; ok {
			t.Errorf("preset %q: stale \"page_example\" key in JSON payload: %s", preset.ID, blob)
		}
	}
}

func TestLoadBuiltinTemplates_AllYAMLDefinitions(t *testing.T) {
	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err = os.Chdir("../.."); err != nil {
		t.Fatalf("chdir to repo root: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWd) })

	dir := filepath.Join("internal", "ingestion", "knowledge_compile", "templates")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read builtin template directory: %v", err)
	}
	wantIDs := make(map[string]struct{})
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".yaml" && filepath.Ext(entry.Name()) != ".yml" {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(dir, entry.Name()))
		if rerr != nil {
			t.Fatalf("read %s: %v", entry.Name(), rerr)
		}
		stem := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		var doc builtinTemplateDoc
		if uerr := yaml.Unmarshal(raw, &doc); uerr != nil {
			t.Fatalf("decode %s: %v", entry.Name(), uerr)
		}
		wantIDs[stem] = struct{}{}
	}

	templates, err := loadBuiltinTemplatesFromFS(os.DirFS(dir))
	if err != nil {
		t.Fatalf("loadBuiltinTemplates: %v", err)
	}
	if len(templates) != len(wantIDs) {
		t.Fatalf("loaded %d builtin templates, want %d YAML definitions", len(templates), len(wantIDs))
	}

	for _, template := range templates {
		if _, ok := wantIDs[template.ID]; !ok {
			t.Errorf("loaded unexpected builtin template %q", template.ID)
		}
		if template.Config["kind"] == nil {
			t.Errorf("builtin template %q has no config.kind", template.ID)
		}
		// Tree intentionally carries empty entity/relation stubs for the shared
		// form shape; those fields are not part of the tree template contract.
		if template.Kind != "tree" {
			payload := map[string]interface{}{
				"name":   template.DisplayName,
				"kind":   template.Kind,
				"config": map[string]interface{}(template.Config),
			}
			if err = ValidateTemplatePayload(payload, true); err != nil {
				t.Errorf("builtin template %q failed validation: %v", template.ID, err)
			}
		}
		delete(wantIDs, template.ID)
	}
	for id := range wantIDs {
		t.Errorf("builtin YAML %q was not loaded", id)
	}
}

// TestMemoryTemplatePromptsCarryTheirStructuredFields pins how the memory pipelines ask the
// model for their structured fields. `output_fields` is what reaches the prompt skeleton; the
// older `fact_fields` key never did, so every memory row silently lost its classification,
// dates and entities.
func TestMemoryTemplatePromptsCarryTheirStructuredFields(t *testing.T) {
	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err = os.Chdir("../.."); err != nil {
		t.Fatalf("chdir to repo root: %v", err)
	}
	defer func() { _ = os.Chdir(origWd) }()

	dir := filepath.Join("internal", "ingestion", "knowledge_compile", "templates")
	templates, err := loadBuiltinTemplatesFromFS(os.DirFS(dir))
	if err != nil {
		t.Fatalf("loadBuiltinTemplates: %v", err)
	}
	want := map[string][]string{
		"memory_facts": {
			"fact_type", "fact_kind", "occurred_start", "occurred_end", "entities",
			"when", "where", "who", "why",
		},
	}
	seen := make(map[string]bool, len(want))
	for _, template := range templates {
		fields, ok := want[template.ID]
		if !ok {
			continue
		}
		seen[template.ID] = true
		if section, ok := template.Config["entity"].(map[string]interface{}); ok {
			if _, stale := section["fact_fields"]; stale {
				t.Errorf("template %s declares fact_fields, which never reaches the prompt", template.ID)
			}
		}
		prompt, _ := structure.HypergraphPrompts(map[string]any(template.Config), "English")
		for _, field := range fields {
			if !strings.Contains(prompt, `"`+field+`"`) {
				t.Errorf("template %s prompt does not ask for %q:\n%s", template.ID, field, prompt)
			}
		}
	}
	for id := range want {
		if !seen[id] {
			t.Errorf("builtin template %q was not loaded", id)
		}
	}
}
