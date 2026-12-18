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

package pipeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

// The canvas keys its rendering off data.label: the node icon, the form drawer
// it opens (FormConfigMap[label]) and single-step debugging all look the label
// up as an operator name. The instance id belongs in node.id and data.name, so a
// label of "Compiler:memory_facts" leaves the node unrenderable — the drawer
// falls back to the empty enterprise stub — even though the node carries valid
// params. Keep every shipped graph node's label equal to its component_name.
func TestBuiltinPipelineGraphLabelsAreOperatorNames(t *testing.T) {
	registry, err := DefaultRegistry()
	if err != nil {
		t.Fatalf("DefaultRegistry: %v", err)
	}

	for _, ref := range registry.AllRefs() {
		t.Run(ref, func(t *testing.T) {
			dsl, err := LoadBuiltinDSL(ref)
			if err != nil {
				t.Fatalf("LoadBuiltinDSL(%q): %v", ref, err)
			}
			var root struct {
				Graph struct {
					Nodes []struct {
						ID   string `json:"id"`
						Data struct {
							Label string `json:"label"`
							Name  string `json:"name"`
						} `json:"data"`
					} `json:"nodes"`
				} `json:"graph"`
				Components map[string]struct {
					Obj struct {
						ComponentName string `json:"component_name"`
					} `json:"obj"`
				} `json:"components"`
			}
			if err := json.Unmarshal([]byte(dsl), &root); err != nil {
				t.Fatalf("decode DSL: %v", err)
			}
			if len(root.Graph.Nodes) == 0 {
				t.Fatal("template has no canvas nodes")
			}

			for _, node := range root.Graph.Nodes {
				if strings.Contains(node.Data.Label, ":") {
					t.Errorf("node %q label %q is an instance id, want the operator name", node.ID, node.Data.Label)
				}
				component, ok := root.Components[node.ID]
				if !ok {
					// Nodes the engine ignores (notes, placeholders) have no
					// component entry and no operator form either.
					continue
				}
				if component.Obj.ComponentName != node.Data.Label {
					t.Errorf("node %q label %q != component_name %q", node.ID, node.Data.Label, component.Obj.ComponentName)
				}
			}
		})
	}
}

func TestRegistryIncludesEnrichmentPipelines(t *testing.T) {
	registry, err := DefaultRegistry()
	if err != nil {
		t.Fatalf("DefaultRegistry: %v", err)
	}
	listed := make(map[string]string)
	for _, meta := range registry.List().BuiltinPipelines {
		listed[meta.ParserID] = meta.Title
	}
	for _, tc := range []struct {
		id      string
		title   string
		chunker string
	}{
		{"outline", "Outline", "TitleChunker:WideResultsTeach"},
		{"summary", "Summary", "TokenChunker:ModernPetsKneel"},
		{"enriched", "Enriched", "TokenChunker:BumpyStarsPress"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			if listed[tc.id] != tc.title {
				t.Errorf("listed title = %q, want %q", listed[tc.id], tc.title)
			}
			if !registry.IsValid(tc.id) {
				t.Fatalf("parser_id %q is not valid", tc.id)
			}
			dsl, err := LoadBuiltinDSL(tc.id)
			if err != nil {
				t.Fatalf("LoadBuiltinDSL: %v", err)
			}
			var root map[string]any
			if err := json.Unmarshal([]byte(dsl), &root); err != nil {
				t.Fatalf("decode DSL: %v", err)
			}
			components := root["components"].(map[string]any)
			if len(components) != 5 || components[tc.chunker] == nil {
				t.Fatalf("pipeline lost its original component chain: %#v", components)
			}
			graph := root["graph"].(map[string]any)
			if len(graph["nodes"].([]any)) != 5 || len(graph["edges"].([]any)) != 4 {
				t.Fatal("pipeline lost its canvas nodes or connections")
			}
			if _, err := NewPipelineFromDSL([]byte(dsl), "builtin-"+tc.id); err != nil {
				t.Fatalf("build pipeline: %v", err)
			}
		})
	}
}

func TestRegistryLoadsSummaries(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	mustWrite("ingestion_pipeline_general.json", `{"title":{"zh":"通用","en":"General"},"description":{"zh":"desc"},"dsl":{"components":{}}}`)
	mustWrite("ingestion_pipeline_book.json", `{"title":{"en":"Book"},"dsl":{"components":{}}}`)

	r, err := NewRegistryFromDir(dir)
	if err != nil {
		t.Fatalf("NewRegistryFromDir: %v", err)
	}
	if got := len(r.List().BuiltinPipelines); got != 2 {
		t.Fatalf("len(List()) = %d, want 2", got)
	}
	if got := r.List().Total; got != 2 {
		t.Fatalf("Total = %d, want 2", got)
	}
	tpl, ok := r.Get("general")
	if !ok {
		t.Fatal("expected general template")
	}
	// Title must be the English value so it aligns with the front-end's
	// hardcoded parser labels, not a localized variant.
	if tpl.Title != "General" {
		t.Fatalf("title = %q, want General", tpl.Title)
	}
	if tpl.Description != "desc" {
		t.Fatalf("description = %q, want desc (English)", tpl.Description)
	}
}

func TestRegistryRefsMatchList(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	mustWrite("ingestion_pipeline_general.json", `{"title":{"en":"General"},"dsl":{"components":{}}}`)
	mustWrite("ingestion_pipeline_book.json", `{"title":{"en":"Book"},"dsl":{"components":{}}}`)

	r, err := NewRegistryFromDir(dir)
	if err != nil {
		t.Fatalf("NewRegistryFromDir: %v", err)
	}
	refs := r.Refs()
	if len(refs) != 2 {
		t.Fatalf("len(Refs()) = %d, want 2", len(refs))
	}
	if refs[0] != "general" || refs[1] != "book" {
		t.Fatalf("refs = %#v, want Python-compatible builtin order", refs)
	}
}

func TestRegistryCanonicalOrderAppendsUnknownTemplates(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	for _, id := range []string{"email", "book", "general", "qa", "manual", "table", "paper", "laws", "presentation", "picture", "one", "audio", "enriched", "summary", "outline", "custom"} {
		mustWrite("ingestion_pipeline_"+id+".json", `{"title":{"en":"`+id+`"},"dsl":{"components":{}}}`)
	}

	r, err := NewRegistryFromDir(dir)
	if err != nil {
		t.Fatalf("NewRegistryFromDir: %v", err)
	}
	want := []string{"general", "qa", "manual", "table", "paper", "book", "laws", "presentation", "picture", "one", "audio", "email", "outline", "summary", "enriched", "custom"}
	if got := r.Refs(); len(got) != len(want) {
		t.Fatalf("Refs() length = %d, want %d (%#v)", len(got), len(want), want)
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("Refs()[%d] = %q, want %q; full order %#v", i, got[i], want[i], got)
			}
		}
	}
}

// TestRegistryVsHardcodedList compares the built-in registry with the hardcoded list in service/dataset.go
func TestRegistryVsHardcodedList(t *testing.T) {
	r, err := DefaultRegistry()
	if err != nil {
		t.Fatalf("DefaultRegistry: %v", err)
	}

	registryRefs := make(map[string]bool)
	for _, ref := range r.Refs() {
		registryRefs[ref] = true
		t.Logf("Registry has: %s", ref)
	}

	// Hardcoded list from service/dataset.go
	hardcoded := map[string]bool{
		"naive":        true,
		"book":         true,
		"email":        true,
		"laws":         true,
		"manual":       true,
		"one":          true,
		"paper":        true,
		"picture":      true,
		"presentation": true,
		"qa":           true,
		"table":        true,
	}
	for h := range hardcoded {
		t.Logf("Hardcoded has: %s", h)
	}

	// Find differences
	onlyInRegistry := []string{}
	onlyInHardcoded := []string{}
	inBoth := []string{}

	for ref := range registryRefs {
		if hardcoded[ref] {
			inBoth = append(inBoth, ref)
		} else {
			onlyInRegistry = append(onlyInRegistry, ref)
		}
	}
	for h := range hardcoded {
		if !registryRefs[h] {
			onlyInHardcoded = append(onlyInHardcoded, h)
		}
	}

	t.Logf("--- Summary ---")
	t.Logf("In both: %v", inBoth)
	t.Logf("Only in registry: %v", onlyInRegistry)
	t.Logf("Only in hardcoded: %v", onlyInHardcoded)

	// After alias mechanism: naive is an alias for general, so every
	// hardcoded value is now reachable through the registry.
	for h := range hardcoded {
		if !r.IsValid(h) {
			t.Errorf("hardcoded value %q is not valid in registry (not a ref and not an alias)", h)
		}
	}
}

// TestRegistryAliasNaiveResolvesGeneral verifies that the legacy parser_id
// "naive" resolves to the "general" builtin template via the alias mechanism.
// This keeps existing dataset rows (which store parser_id="naive") runnable
// after the hardcoded list is removed.
func TestRegistryAliasNaiveResolvesGeneral(t *testing.T) {
	r, err := DefaultRegistry()
	if err != nil {
		t.Fatalf("DefaultRegistry: %v", err)
	}

	// "naive" is valid (alias) even though it is not in Refs().
	if !r.IsValid("naive") {
		t.Error("IsValid(naive) = false, want true")
	}
	if !r.IsValid("general") {
		t.Error("IsValid(general) = false, want true")
	}
	if r.IsValid("unknown-parser") {
		t.Error("IsValid(unknown-parser) = true, want false")
	}

	// Get("naive") returns the general template.
	tpl, ok := r.Get("naive")
	if !ok {
		t.Fatal("Get(naive) returned false, want true")
	}
	if tpl.ParserID != "general" {
		t.Fatalf("Get(naive).ParserID = %q, want general", tpl.ParserID)
	}
	if tpl.Filename != "ingestion_pipeline_general.json" {
		t.Fatalf("Get(naive).Filename = %q, want ingestion_pipeline_general.json", tpl.Filename)
	}

	// Refs/List must NOT include the alias - only canonical templates.
	for _, ref := range r.Refs() {
		if ref == "naive" {
			t.Error("Refs() contains alias naive; aliases must be hidden from listing")
		}
	}
	for _, meta := range r.List().BuiltinPipelines {
		if meta.ParserID == "naive" {
			t.Error("List() contains alias naive; aliases must be hidden from listing")
		}
	}
}

// TestLoadBuiltinDSL verifies that valid and aliased parser_ids resolve to
// real DSL content, and that unknown ids fail.
func TestLoadBuiltinDSL_Canonical(t *testing.T) {
	dsl, err := LoadBuiltinDSL("general")
	if err != nil {
		t.Fatalf("LoadBuiltinDSL(general): %v", err)
	}
	if dsl == "" {
		t.Fatal("LoadBuiltinDSL(general) returned empty DSL")
	}
	// DSL should start like a JSON object containing the canvas components.
	if dsl[0] != '{' {
		t.Fatalf("dsl is not JSON: %s", dsl[:80])
	}
}

func TestLoadBuiltinDSL_NaiveAlias(t *testing.T) {
	generalDSL, err := LoadBuiltinDSL("general")
	if err != nil {
		t.Fatalf("LoadBuiltinDSL(general): %v", err)
	}
	naiveDSL, err := LoadBuiltinDSL("naive")
	if err != nil {
		t.Fatalf("LoadBuiltinDSL(naive): %v", err)
	}
	if generalDSL != naiveDSL {
		t.Fatal("naive alias must resolve to general DSL")
	}
}

func TestRegistryMetaIncludesDSL(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	mustWrite("ingestion_pipeline_general.json", `{
		"title": {"en": "General"},
		"dsl": {"components": {"File": {"obj": {"component_name": "File"}}}}
	}`)

	r, err := NewRegistryFromDir(dir)
	if err != nil {
		t.Fatalf("NewRegistryFromDir: %v", err)
	}

	general, ok := r.Get("general")
	if !ok {
		t.Fatal("Get(general) failed")
	}

	// Verify DSL is included in the meta.
	if general.DSL == nil {
		t.Fatal("DSL is nil, want non-nil")
	}
	if _, ok := general.DSL["components"]; !ok {
		t.Fatal("DSL missing components key")
	}
}

func TestLoadBuiltinDSL_UnknownFails(t *testing.T) {
	_, err := LoadBuiltinDSL("nonexistent")
	if err == nil {
		t.Fatal("LoadBuiltinDSL(nonexistent) = nil, want error")
	}
}

func TestRegistryDiscoversTemplatesWithEditionSuffix(t *testing.T) {
	registry, err := NewRegistryFromFS(fstest.MapFS{
		"ingestion_pipeline_general.json":  {Data: []byte(`{"title":{"en":"General"},"dsl":{"components":{}}}`)},
		"ingestion_pipeline_zeta_ee.json":  {Data: []byte(`{"title":{"en":"Zeta"},"dsl":{"components":{}}}`)},
		"ingestion_pipeline_alpha_ee.json": {Data: []byte(`{"title":{"en":"Alpha"},"description":{"en":"Additional pipeline"},"dsl":{"components":{"File":{}}}}`)},
		"ingestion_pipeline_book.json":     {Data: []byte(`{"title":{"en":"Book"},"dsl":{"components":{}}}`)},
	}, ".")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"general", "book", "alpha", "zeta"}
	if got := registry.Refs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Refs() = %v, want %v", got, want)
	}
	list := registry.List()
	if list.Total != 4 || len(list.BuiltinPipelines) != 4 {
		t.Fatalf("List() = %#v", list)
	}
	wantMeta := BuiltinPipelineMeta{ParserID: "alpha", Title: "Alpha", Description: "Additional pipeline", Filename: "ingestion_pipeline_alpha_ee.json", Kind: BuiltinPipelineKindParsing}
	if got := list.BuiltinPipelines[2]; !reflect.DeepEqual(*got, wantMeta) {
		t.Fatalf("listed metadata = %#v, want %#v", got, wantMeta)
	}
	got, ok := registry.Get("alpha")
	if !ok {
		t.Fatal("normalized parser_id alpha is not registered")
	}
	if _, ok := got.DSL["components"].(map[string]any)["File"]; !ok {
		t.Fatalf("additional template lost DSL: %#v", got.DSL)
	}
	if registry.IsValid("alpha_ee") {
		t.Fatal("edition suffix leaked into the public parser_id")
	}
}

func TestRegistryRejectsDuplicateNormalizedParserIDs(t *testing.T) {
	for _, ref := range []string{"general", "extra"} {
		t.Run(ref, func(t *testing.T) {
			_, err := NewRegistryFromFS(fstest.MapFS{
				"ingestion_pipeline_" + ref + ".json":    {Data: []byte(`{"title":{"en":"Original"},"dsl":{"components":{}}}`)},
				"ingestion_pipeline_" + ref + "_ee.json": {Data: []byte(`{"title":{"en":"Replacement"},"dsl":{"components":{}}}`)},
			}, ".")
			if err == nil {
				t.Fatal("two files defining the same parser_id were accepted")
			}
		})
	}
}

// TestNewRegistryFromFSReadsNestedDirectory pins that the registry addresses its
// fs.FS with slash-separated paths. io/fs never accepts an OS-specific
// separator, so building the lookup path with filepath.Join made every builtin
// template unreadable on Windows ("open template\ingestion_pipeline_general.json:
// file does not exist") and DefaultRegistry/LoadBuiltinDSL failed for the whole
// set, not just for one file.
func TestNewRegistryFromFSReadsNestedDirectory(t *testing.T) {
	files := fstest.MapFS{
		"template/ingestion_pipeline_general.json": {
			Data: []byte(`{"title":{"en":"General"},"dsl":{"components":{}}}`),
		},
	}
	r, err := NewRegistryFromFS(files, "template")
	if err != nil {
		t.Fatalf("NewRegistryFromFS: %v", err)
	}
	if _, ok := r.Get("general"); !ok {
		t.Fatal("nested builtin template was not loaded")
	}
}

// TestRegistryKeepsMemoryPipelinesOutOfTheDatasetSurface pins the family split:
// a memory pipeline (memory_pipeline_*.json) is a builtin template the catalog
// lists and the DSL loader resolves by id, but it is not a parsing method —
// accepting it as a parser_id would bind a document to a pipeline that never
// parses a file, because its entry component is MemoryMessage and it declares no
// file family for the declared-family check to fail against.
func TestRegistryKeepsMemoryPipelinesOutOfTheDatasetSurface(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"ingestion_pipeline_general.json": `{"title":{"en":"General"},"dsl":{"components":{"File":{}}}}`,
		"memory_pipeline_facts.json":      `{"title":{"en":"Memory Facts"},"dsl":{"components":{"MemoryMessage:memory_facts":{}}}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	r, err := NewRegistryFromDir(dir)
	if err != nil {
		t.Fatalf("NewRegistryFromDir: %v", err)
	}
	tpl, ok := r.Get("facts")
	if !ok || tpl == nil || len(tpl.DSL) == 0 {
		t.Fatalf("Get(facts) = (%v, %v), want the memory template with its DSL", tpl, ok)
	}
	if tpl.Kind != BuiltinPipelineKindMemory {
		t.Fatalf("Get(facts).Kind = %q, want %q", tpl.Kind, BuiltinPipelineKindMemory)
	}
	if parser, ok := r.DatasetTemplate("general"); !ok || parser.Kind != BuiltinPipelineKindParsing {
		t.Fatalf("DatasetTemplate(general) = (%v, %v), want the parsing template", parser, ok)
	}
	if _, ok := r.DatasetTemplate("facts"); ok {
		t.Fatal("DatasetTemplate(facts) resolved a memory pipeline, want refusal")
	}
	if r.IsValid("facts") {
		t.Fatal("IsValid(facts) = true, want false: a memory pipeline is not a dataset parser")
	}
	if refs := r.Refs(); len(refs) != 1 || refs[0] != "general" {
		t.Fatalf("Refs() = %#v, want the dataset template only", refs)
	}
	if all := r.AllRefs(); len(all) != 2 {
		t.Fatalf("AllRefs() = %#v, want both families", all)
	}
	// The catalog keeps both: the builtin pipeline UI opens a memory pipeline as
	// a canvas, so dropping it here makes it unreachable.
	list := r.List()
	if list.Total != 2 || len(list.BuiltinPipelines) != 2 {
		t.Fatalf("List() = %#v, want both families", list)
	}
	kinds := map[string]string{}
	for _, item := range list.BuiltinPipelines {
		kinds[item.ParserID] = item.Kind
	}
	if kinds["general"] != BuiltinPipelineKindParsing || kinds["facts"] != BuiltinPipelineKindMemory {
		t.Fatalf("List() kinds = %#v, want general=parser facts=memory", kinds)
	}
}
