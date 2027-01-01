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
	"fmt"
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

// A entity `parent` may name several superclasses, `|`-separated. The
// unknown-parent check and the cyclic-chain check both have to walk every one of
// them: a cycle that closes through a NON-first parent must still be rejected,
// and a diamond (one ancestor reached through two parents) must not be.
func TestValidateOntologyTemplateMultiParent(t *testing.T) {
	config := func(employeeParent, organizationParent string) map[string]interface{} {
		fields := []interface{}{
			map[string]interface{}{"type": "agent"},
			map[string]interface{}{"type": "person", "parent": "agent"},
		}
		org := map[string]interface{}{"type": "organization"}
		if organizationParent != "" {
			org["parent"] = organizationParent
		}
		fields = append(fields, org, map[string]interface{}{"type": "employee", "parent": employeeParent})
		return map[string]interface{}{
			"kind":     "ontology",
			"entity":   map[string]interface{}{"fields": fields},
			"relation": map[string]interface{}{"fields": []interface{}{}},
		}
	}

	// A diamond: both parents descend from `agent`, which is not a cycle.
	if err := ValidateOntologyTemplate(config("person | organization", "agent")); err != nil {
		t.Fatalf("multi-parent template rejected: %v", err)
	}

	// The unknown parent is the second one, so stopping at the first would pass.
	err := ValidateOntologyTemplate(config("person | nope", "agent"))
	if err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Fatalf("second parent unchecked: err = %v", err)
	}

	// organization -> employee closes the cycle through employee's second
	// parent; the first parent (`person`) is acyclic.
	err = ValidateOntologyTemplate(config("person | organization", "employee"))
	if err == nil || !strings.Contains(err.Error(), "cyclic parent chain") {
		t.Fatalf("cycle through a non-first parent not detected: err = %v", err)
	}
}

// Aliases, a closed value set and a mandatory attribute are declaration-time
// choices, so every way they can contradict the rest of the template is refused
// when the template is saved rather than discovered in the model graph later.
//
// The alias rules exist because an alias is resolved back to its term during
// compilation: two terms claiming one string would put the same row in whichever
// entity the map happened to yield, so the model graph would change between
// restarts.
func TestValidateOntologyTemplateAliasesAndAcceptanceRules(t *testing.T) {
	build := func(entity, relation []interface{}) map[string]interface{} {
		return map[string]interface{}{
			"kind":     "ontology",
			"entity":   map[string]interface{}{"fields": entity},
			"relation": map[string]interface{}{"fields": relation},
		}
	}
	entities := func(extra map[string]interface{}) []interface{} {
		organization := map[string]interface{}{"type": "organization"}
		for k, v := range extra {
			organization[k] = v
		}
		return []interface{}{map[string]interface{}{"type": "person"}, organization}
	}
	property := func(kind string, extra map[string]interface{}) []interface{} {
		field := map[string]interface{}{"type": "works_for", "kind": kind, "domain": "person", "range": "organization"}
		if kind == "datatype" {
			field["datatype"] = "string"
		}
		for k, v := range extra {
			field[k] = v
		}
		return []interface{}{field}
	}

	if err := ValidateOntologyTemplate(build(
		entities(map[string]interface{}{"aliases": []interface{}{"company", "firm"}}),
		property("object", map[string]interface{}{"aliases": []interface{}{"employed_by"}}),
	)); err != nil {
		t.Fatalf("declared aliases rejected: %v", err)
	}
	if err := ValidateOntologyTemplate(build(
		entities(nil),
		property("datatype", map[string]interface{}{"enum": "novel|poem", "required": true}),
	)); err != nil {
		t.Fatalf("declared enum/required rejected: %v", err)
	}

	// An alias that names another entity would resolve that name to two terms.
	err := ValidateOntologyTemplate(build(
		entities(map[string]interface{}{"aliases": []interface{}{"person"}}),
		property("object", nil),
	))
	if err == nil || !strings.Contains(err.Error(), "already names entity") {
		t.Fatalf("alias colliding with a entity name not rejected: err = %v", err)
	}

	// A term aliasing itself reads as a pasted duplicate and maps to a no-op.
	err = ValidateOntologyTemplate(build(
		entities(map[string]interface{}{"aliases": []interface{}{"ORGANIZATION"}}),
		property("object", nil),
	))
	if err == nil || !strings.Contains(err.Error(), "lists itself as an alias") {
		t.Fatalf("self-alias not rejected: err = %v", err)
	}

	// Property aliases are checked in the property namespace.
	err = ValidateOntologyTemplate(build(
		entities(nil),
		append(property("object", map[string]interface{}{"aliases": []interface{}{"works_for"}}),
			map[string]interface{}{"type": "genre", "kind": "datatype", "domain": "person", "datatype": "string"}),
	))
	if err == nil || !strings.Contains(err.Error(), "lists itself as an alias") {
		t.Fatalf("property self-alias not rejected: err = %v", err)
	}

	// A closed value set and a mandatory value are both datatype-property ideas.
	// On an object property the compiler would ignore them silently, which is
	// worse than refusing them.
	err = ValidateOntologyTemplate(build(entities(nil), property("object", map[string]interface{}{"enum": []interface{}{"a"}})))
	if err == nil || !strings.Contains(err.Error(), "only applies to datatype") {
		t.Fatalf("enum on an object property not rejected: err = %v", err)
	}
	err = ValidateOntologyTemplate(build(entities(nil), property("object", map[string]interface{}{"required": true})))
	if err == nil || !strings.Contains(err.Error(), "only applies to datatype") {
		t.Fatalf("required on an object property not rejected: err = %v", err)
	}

	// An enum is rendered into every extraction prompt, so it is bounded.
	many := make([]interface{}, 0, maxOntologyEnumValues+1)
	for i := 0; i <= maxOntologyEnumValues; i++ {
		many = append(many, fmt.Sprintf("value-%d", i))
	}
	err = ValidateOntologyTemplate(build(entities(nil), property("datatype", map[string]interface{}{"enum": many})))
	if err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("oversized enum not rejected: err = %v", err)
	}
}

// An action entity narrows the contract output to the fields this model's actions
// actually need. The compiler filters the declaration against the fixed six and
// drops what it does not recognise, so an unrecognised name is only survivable
// if it is refused at save time: a silently narrowed contract asks the model for
// less, and "never asked" is indistinguishable from "not stated in the source".
func TestValidateOntologyTemplateContractDeclaration(t *testing.T) {
	build := func(action map[string]interface{}) map[string]interface{} {
		return map[string]interface{}{
			"kind": "ontology",
			"entity": map[string]interface{}{"fields": []interface{}{
				map[string]interface{}{"type": "person"},
				action,
			}},
			"relation": map[string]interface{}{"fields": []interface{}{}},
		}
	}

	for _, declared := range []interface{}{
		"authorization|audit_required",
		[]interface{}{"authorization", "follow_ups"},
		"authorization|authorization", // duplicate collapses to one declaration
		"",                            // nothing declared reads as all six
	} {
		if err := ValidateOntologyTemplate(build(map[string]interface{}{
			"type": "action", "contract": declared,
		})); err != nil {
			t.Fatalf("declaration %#v rejected: %v", declared, err)
		}
	}

	// `type` matching is case-insensitive everywhere else, so it is here too.
	if err := ValidateOntologyTemplate(build(map[string]interface{}{
		"type": " Action ", "contract": "authorization",
	})); err != nil {
		t.Fatalf("padded/cased action entity rejected: %v", err)
	}

	err := ValidateOntologyTemplate(build(map[string]interface{}{
		"type": "action", "contract": "authorization|authorisation",
	}))
	if err == nil || !strings.Contains(err.Error(), `"authorisation"`) {
		t.Fatalf("unknown contract field not rejected: err = %v", err)
	}
	if err != nil && !strings.Contains(err.Error(), "authorization, preconditions") {
		t.Fatalf("error should list the allowed fields: %v", err)
	}

	// Authorization is not narrowable: without it the action can never be allowed,
	// so a declaration that drops it is refused rather than silently widened. The
	// canvas keeps the box ticked, so this only reaches hand-written templates.
	err = ValidateOntologyTemplate(build(map[string]interface{}{
		"type": "action", "contract": "audit_required|follow_ups",
	}))
	if err == nil || !strings.Contains(err.Error(), "which is always asked") {
		t.Fatalf("declaration without authorization not rejected: err = %v", err)
	}

	// The contract is read off the action entity alone; declaring it elsewhere
	// would be silently ignored at compile time.
	err = ValidateOntologyTemplate(map[string]interface{}{
		"kind": "ontology",
		"entity": map[string]interface{}{"fields": []interface{}{
			map[string]interface{}{"type": "person", "contract": "authorization"},
		}},
		"relation": map[string]interface{}{"fields": []interface{}{}},
	})
	if err == nil || !strings.Contains(err.Error(), `only the "action" entity`) {
		t.Fatalf("contract on a non-action entity not rejected: err = %v", err)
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

func decodeAndValidateTemplateConfig(t *testing.T, raw string) error {
	t.Helper()
	var config map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		t.Fatal(err)
	}
	payload := map[string]interface{}{"name": "Template", "kind": "wiki", "config": config}
	return ValidateTemplatePayload(payload, true)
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
				err := decodeAndValidateTemplateConfig(t, `{"`+section+`":`+tc.value+`}`)
				if err == nil || err.Error() != tc.message {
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
		if err := decodeAndValidateTemplateConfig(t, raw); err != nil {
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
		wantIDs[strings.TrimSuffix(stem, "-ee")] = struct{}{}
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

// The default ontology reference declares the one entity that is not a thing: an
// `action` is a step, and it carries the execution contract a reader needs in
// order to decide whether the step may run. The declaration is what asks the
// extractor for those fields, so it has to be visible in the prompt — and
// narrowing it has to narrow the prompt, which is the whole reason it lives on
// the entity instead of being hard-coded for every template.
func TestOntologyReferenceDeclaresTheActionContract(t *testing.T) {
	origWd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err = os.Chdir("../.."); err != nil {
		t.Fatalf("chdir to repo root: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWd) })

	templates, err := loadBuiltinTemplates()
	if err != nil {
		t.Fatalf("loadBuiltinTemplates: %v", err)
	}
	var reference *BuiltinTemplate
	for _, template := range templates {
		if template.ID == "ontology" {
			reference = template
		}
	}
	if reference == nil {
		t.Fatal("the ontology builtin (the default reference) is missing")
	}

	// The two response keys exist only because the action entity declares them,
	// and the skeleton is rendered from the declaration's field list.
	prompt, _ := structure.HypergraphPrompts(map[string]any(reference.Config), "English")
	for _, want := range []string{
		`"contract"`, `"contract_quotes"`, "<verbatim sentence>",
		`"authorization": "<string>"`, `"preconditions": "<string>"`,
		`"atomic_effects": ["<string>"]`, `"follow_ups": ["<string>"]`,
		`"failure_policy": "<string>"`, `"audit_required": "<true|false>"`,
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the default reference does not ask for the action contract: %s is missing", want)
		}
	}

	// Narrowing is edited on the entity in the template editor; the form then saves
	// the config this test builds, verbatim.
	config := deepCopyConfig(t, reference.Config)
	action := actionClassField(t, config)
	action["contract"] = "authorization|failure_policy"

	payload := map[string]interface{}{
		"name":   "narrowed model",
		"kind":   reference.Kind,
		"config": map[string]interface{}(config),
	}
	if err = ValidateTemplatePayload(payload, true); err != nil {
		t.Fatalf("a narrowed contract was rejected on save: %v", err)
	}

	narrowed, _ := structure.HypergraphPrompts(map[string]any(config), "English")
	for _, want := range []string{
		`"authorization": "<string>"`, `"failure_policy": "<string>"`,
	} {
		if !strings.Contains(narrowed, want) {
			t.Errorf("the narrowed declaration does not reach the prompt: %s is missing", want)
		}
	}
	for _, unwanted := range []string{
		`"preconditions": "<string>"`, `"atomic_effects": ["<string>"]`,
		`"follow_ups": ["<string>"]`, `"audit_required": "<true|false>"`,
	} {
		if strings.Contains(narrowed, unwanted) {
			t.Errorf("the prompt asks for a contract field the entity does not declare: %s", unwanted)
		}
	}
}

// actionClassField returns the entity field the reference declares as `action`,
// so a test can edit it the way the template editor does.
func actionClassField(t *testing.T, config map[string]interface{}) map[string]interface{} {
	t.Helper()
	entity, _ := config["entity"].(map[string]interface{})
	fields, _ := entity["fields"].([]interface{})
	for _, raw := range fields {
		field, _ := raw.(map[string]interface{})
		if strings.EqualFold(strings.TrimSpace(yamlStr(field["type"])), "action") {
			return field
		}
	}
	t.Fatal("the default reference declares no action entity")
	return nil
}

// deepCopyConfig round-trips a template config through JSON, which is the same
// shape the editor sends, so a test can edit it without touching the builtin.
func deepCopyConfig(t *testing.T, config entity.JSONMap) map[string]interface{} {
	t.Helper()
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal builtin config: %v", err)
	}
	var out map[string]interface{}
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal builtin config: %v", err)
	}
	return out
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

// The shape validator must retain the ontology cross-reference checks after
// splitting the validation paths into helpers.
func TestValidateTemplatePayloadRetainsOntologyReferences(t *testing.T) {
	for _, kindLocation := range []string{"config", "payload"} {
		t.Run(kindLocation, func(t *testing.T) {
			for _, parent := range []string{"missing", ""} {
				t.Run("parent="+parent, func(t *testing.T) {
					kind, configKind := "graph", "graph"
					if kindLocation == "config" {
						configKind = "ontology"
					} else {
						kind = "ontology"
					}
					config := map[string]interface{}{
						"kind": configKind,
						"entity": map[string]interface{}{"fields": []interface{}{
							map[string]interface{}{"type": "person", "description": "a person", "parent": parent},
						}},
					}
					err := ValidateTemplatePayload(map[string]interface{}{
						"name": "references", "kind": kind, "config": config,
					}, true)
					if parent == "missing" {
						if err == nil || !strings.Contains(err.Error(), "unknown parent") {
							t.Fatalf("want unknown parent error, got %v", err)
						}
					} else if err != nil {
						t.Fatalf("valid ontology rejected: %v", err)
					}
				})
			}
		})
	}
}
