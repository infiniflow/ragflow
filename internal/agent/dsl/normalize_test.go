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

package dsl

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fixturesDir resolves the testdata/ directory for the dsl package. The
// production fixtures live at internal/agent/dsl/testdata/ (after the
// v1_examples/ flatten). Helpers and tests below walk that directory
// directly so a new fixture is picked up automatically.
func fixturesDir(t *testing.T) string {
	t.Helper()
	return filepath.Join("testdata")
}

func TestNormalizeForRunDoesNotMutateNestedDSLValues(t *testing.T) {
	in := map[string]any{
		"globals":   map[string]any{"nested": map[string]any{"value": "{IterationItem:x@item}"}},
		"variables": []any{map[string]any{"value": "{IterationItem:x@index}"}},
	}
	original := deepCopyDSL(in)

	_ = NormalizeForRun(in)

	if !reflect.DeepEqual(in, original) {
		t.Fatalf("NormalizeForRun mutated nested input: got %#v, want %#v", in, original)
	}
}

// loadFixture reads a JSON file from internal/agent/dsl/testdata into a
// map[string]any. The function t.Skip()s (not t.Fatal) on a missing
// file so a test run on a slim checkout still goes green.
func loadFixture(t *testing.T, name string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixturesDir(t), name))
	if err != nil {
		t.Skipf("fixture %s not readable: %v", name, err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("[%s] parse: %v", name, err)
	}
	return m
}

func TestComponentNameToNodeTypeRecognizesGeneralChunker(t *testing.T) {
	if got := componentNameToNodeType("GeneralChunker"); got != "chunkerNode" {
		t.Fatalf("GeneralChunker node type = %q, want chunkerNode", got)
	}
}

// TestNormalize_NoopWhenGraphPresent guards against accidentally
// clobbering a payload the front-end just saved. Any input with a
// non-empty `graph.nodes` must round-trip with `graph` untouched.
func TestNormalize_NoopWhenGraphPresent(t *testing.T) {
	in := map[string]any{
		"graph": map[string]any{
			"nodes": []any{
				map[string]any{"id": "begin", "type": "beginNode"},
			},
			"edges": []any{},
		},
		"components": map[string]any{},
	}
	out := NormalizeForCanvas(in)
	got, _ := out["graph"].(map[string]any)
	if got == nil {
		t.Fatal("graph block disappeared")
	}
	if nodes, _ := got["nodes"].([]any); len(nodes) != 1 {
		t.Errorf("graph.nodes length = %d, want 1", len(nodes))
	}
}

// TestNormalize_BuildsGraphFromComponents verifies the
// components → graph derivation path. Given a populated `components`
// block but no `graph`, the function should produce a deterministic
// graph with one node per component and one edge per downstream
// declaration. The graph node's `data.form` must always be present
// (even when empty) so the front-end's React Flow shape is stable.
func TestNormalize_BuildsGraphFromComponents(t *testing.T) {
	in := map[string]any{
		"components": map[string]any{
			"begin": map[string]any{
				"obj":        map[string]any{"component_name": "Begin", "params": map[string]any{}},
				"downstream": []any{"llm:0"},
			},
			"llm:0": map[string]any{
				"obj":        map[string]any{"component_name": "LLM", "params": map[string]any{"k": "v"}},
				"downstream": []any{},
			},
		},
	}
	out := NormalizeForCanvas(in)
	graph, _ := out["graph"].(map[string]any)
	if graph == nil {
		t.Fatal("graph not derived from components")
	}
	nodes, _ := graph["nodes"].([]any)
	if len(nodes) != 2 {
		t.Fatalf("graph.nodes length = %d, want 2", len(nodes))
	}
	edges, _ := graph["edges"].([]any)
	if len(edges) != 1 {
		t.Fatalf("graph.edges length = %d, want 1", len(edges))
	}
	// Each derived node must carry data.form, even when the source
	// params is empty — this is the front-end's React-Flow invariant.
	for _, n := range nodes {
		nm, _ := n.(map[string]any)
		if nm == nil {
			continue
		}
		data, _ := nm["data"].(map[string]any)
		if data == nil {
			t.Errorf("node %v missing data block", nm["id"])
			continue
		}
		if _, ok := data["form"]; !ok {
			t.Errorf("node %v data.form missing", nm["id"])
		}
	}
}

func TestNormalizeForCanvasSwitchRoutes(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"begin": map[string]any{"name": "Begin", "downstream": []any{"switch"}},
		"switch": map[string]any{
			"downstream": []any{"a", "b", "a", "a-end_cpn_ids"},
			"obj": map[string]any{"component_name": "Switch", "params": map[string]any{
				"conditions": []any{
					map[string]any{"to": []any{"b", "a", "stale"}},
					map[string]any{"to": []any{}},
					map[string]any{"to": "a"},
				},
				"end_cpn_ids": []any{"a", "b"},
			}},
		},
		"a":             map[string]any{"name": "Message"},
		"b":             map[string]any{"name": "Message"},
		"a-end_cpn_ids": map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	ids := map[string]bool{}
	routes := map[string][]string{}
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		id := edge["id"].(string)
		if id == "" || ids[id] {
			t.Errorf("missing or duplicate edge id %q", id)
		}
		ids[id] = true
		handle := edge["sourceHandle"].(string)
		routes[handle] = append(routes[handle], edge["target"].(string))
	}
	want := map[string][]string{
		"start":       {"switch", "a-end_cpn_ids"},
		"Case 1":      {"b", "a"},
		"Case 3":      {"a"},
		"end_cpn_ids": {"a", "b"},
	}
	if !reflect.DeepEqual(routes, want) {
		t.Errorf("routes = %v, want %v", routes, want)
	}
	if !reflect.DeepEqual(NormalizeForCanvas(in)["graph"], graph) {
		t.Error("deriving the same graph produced different edges")
	}
}

func TestNormalizeForCanvasCategorizeRoutes(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"categorize:0": map[string]any{
			"downstream": []any{"msg:a", "msg:b", "msg:a"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"llm_id": "model-1",
				"category_description": map[string]any{
					"billing": map[string]any{
						"description": "billing question",
						"examples":    []any{"invoice", "refund"},
						"to":          []any{"msg:a", "msg:a"},
					},
					"support": map[string]any{
						"description": "support question",
						"examples":    []any{map[string]any{"value": "help"}},
						"to":          []string{"msg:a"},
					},
				},
			}},
		},
		"msg:a": map[string]any{"name": "Message"},
		"msg:b": map[string]any{"name": "Message"},
	}}
	canvas := NormalizeForCanvas(in)
	graph := canvas["graph"].(map[string]any)
	var cat map[string]any
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] == "categorize:0" {
			cat = node["data"].(map[string]any)["form"].(map[string]any)
		}
	}
	if cat == nil {
		t.Fatal("categorize node missing")
	}
	if _, exists := cat["category_description"]; exists {
		t.Error("graph form still carries category_description instead of canvas items")
	}
	items, _ := cat["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items length = %d, want 2", len(items))
	}
	handles := map[string]string{}
	for _, raw := range items {
		item := raw.(map[string]any)
		name, _ := item["name"].(string)
		id, _ := item["uuid"].(string)
		if id == "" {
			t.Errorf("item %q missing uuid", name)
		}
		handles[name] = id
	}
	if handles["billing"] == "" || handles["support"] == "" || handles["billing"] == handles["support"] {
		t.Fatalf("category uuids not distinct: %v", handles)
	}
	billingExamples, _ := items[0].(map[string]any)["examples"].([]any)
	if len(billingExamples) != 2 {
		t.Errorf("billing examples = %v, want 2 value objects", billingExamples)
	}
	ids := map[string]bool{}
	routes := map[string][]string{}
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		id := edge["id"].(string)
		if id == "" || ids[id] {
			t.Errorf("missing or duplicate edge id %q", id)
		}
		ids[id] = true
		handle := edge["sourceHandle"].(string)
		routes[handle] = append(routes[handle], edge["target"].(string))
	}
	want := map[string][]string{
		handles["billing"]: {"msg:a"},
		handles["support"]: {"msg:a"},
		"start":            {"msg:b"},
	}
	if !reflect.DeepEqual(routes, want) {
		t.Errorf("routes = %v, want %v", routes, want)
	}
	if !reflect.DeepEqual(NormalizeForCanvas(in)["graph"], graph) {
		t.Error("deriving the same graph produced different edges")
	}
	comps := canvas["components"].(map[string]any)
	comp := comps["categorize:0"].(map[string]any)
	params := comp["params"].(map[string]any)
	if _, ok := params["category_description"].(map[string]any); !ok {
		t.Error("runtime components params lost category_description")
	}
}

func TestNormalizeForCanvasCategorizeStringDescription(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"categorize:0": map[string]any{
			"downstream": []any{"a"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"category_description": map[string]any{
					"plain": "legacy string description",
					"mapped": map[string]any{
						"description": "map description",
						"to":          []any{"a"},
					},
				},
			}},
		},
		"a": map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] != "categorize:0" {
			continue
		}
		form := node["data"].(map[string]any)["form"].(map[string]any)
		items := form["items"].([]any)
		if len(items) != 2 {
			t.Fatalf("items=%v want 2", items)
		}
		descs := map[string]string{}
		for _, rawItem := range items {
			item := rawItem.(map[string]any)
			descs[item["name"].(string)] = item["description"].(string)
		}
		if descs["plain"] != "legacy string description" || descs["mapped"] != "map description" {
			t.Fatalf("descriptions=%v", descs)
		}
		return
	}
	t.Fatal("categorize node missing")
}

func TestNormalizeForCanvasCategorizeFixture(t *testing.T) {
	in := loadFixture(t, "all.json")
	delete(in, "graph")
	cs := NormalizeForCanvas(in)
	graph := cs["graph"].(map[string]any)
	var items []any
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] == "Categorize:Demo" {
			form := node["data"].(map[string]any)["form"].(map[string]any)
			items, _ = form["items"].([]any)
			if _, exists := form["category_description"]; exists {
				t.Error("fixture graph form still carries category_description")
			}
		}
	}
	if len(items) != 3 {
		t.Fatalf("fixture items length = %d, want 3", len(items))
	}
	handles := map[string]string{}
	for _, raw := range items {
		item := raw.(map[string]any)
		handles[item["name"].(string)] = item["uuid"].(string)
	}
	for _, name := range []string{"打招呼", "Retrieval", "Other"} {
		if handles[name] == "" {
			t.Errorf("fixture item %q missing uuid", name)
		}
	}
	edgeRoutes := map[string]string{}
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		if edge["source"] != "Categorize:Demo" {
			continue
		}
		handle := edge["sourceHandle"].(string)
		if edgeRoutes[handle] != "" {
			t.Errorf("duplicate categorize route handle %q", handle)
		}
		edgeRoutes[handle] = edge["target"].(string)
	}
	for name, target := range map[string]string{
		"打招呼":       "Message:CateLoop",
		"Retrieval": "Message:CateRetrieval",
		"Other":     "Message:CateOther",
	} {
		if got := edgeRoutes[handles[name]]; got != target {
			t.Errorf("fixture category %q route = %q, want %q", name, got, target)
		}
	}
}

func TestNormalizeForCanvasCategorizeItemsPreserveUUID(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"categorize:0": map[string]any{
			"downstream": []any{"a", "b"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"items": []any{map[string]any{
					"name": "custom",
					"uuid": "u-1",
					"to":   []any{"a"},
				}},
			}},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	handles := map[string]bool{}
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		handles[edge["sourceHandle"].(string)] = true
	}
	if !handles["u-1"] || !handles["start"] {
		t.Errorf("expected preserved item handle u-1 plus fallback start edge, got %v", handles)
	}
}

func TestNormalizeForCanvasCategorizeEdgeIDsEncodeHandleBoundary(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"b-a", "a"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"items": []any{
					map[string]any{"name": "one", "uuid": "u", "to": []any{"b-a"}},
					map[string]any{"name": "two", "uuid": "u-b", "to": []any{"a"}},
				},
			}},
		},
		"b-a": map[string]any{"name": "Message"},
		"a":   map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	ids := map[string]bool{}
	routes := map[string]string{}
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		id := edge["id"].(string)
		if id == "" || ids[id] {
			t.Errorf("missing or duplicate edge id %q", id)
		}
		ids[id] = true
		routes[edge["sourceHandle"].(string)] = edge["target"].(string)
	}
	if routes["u"] != "b-a" || routes["u-b"] != "a" {
		t.Fatalf("routes = %v, want u->b-a and u-b->a", routes)
	}
}

func TestNormalizeForCanvasCategorizeEmptyDescriptionKeepsItems(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"items": []any{map[string]any{
					"name":        "keep",
					"uuid":        "item-uuid",
					"description": "kept description",
					"examples":    []any{map[string]any{"value": "example"}},
					"to":          []any{"a"},
				}},
				"category_description": map[string]any{},
			}},
		},
		"a": map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	var form map[string]any
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] == "cat" {
			form = node["data"].(map[string]any)["form"].(map[string]any)
		}
	}
	items, _ := form["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items = %v, want preserved keep item", items)
	}
	item := items[0].(map[string]any)
	if item["name"] != "keep" || item["uuid"] != "item-uuid" || item["description"] != "kept description" {
		t.Fatalf("item = %v", item)
	}
	if examples, _ := item["examples"].([]any); len(examples) != 1 {
		t.Fatalf("examples = %v, want 1", item["examples"])
	}
	var handle string
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		if edge["target"] == "a" {
			handle = edge["sourceHandle"].(string)
		}
	}
	if handle != "item-uuid" {
		t.Fatalf("route handle = %q, want item-uuid", handle)
	}
}

func TestNormalizeForCanvasCategorizeDuplicateHandles(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a", "b"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"items": []any{
					map[string]any{"name": "one", "uuid": "dup", "to": []any{"a"}},
					map[string]any{"name": "two", "uuid": "dup", "to": []any{"b"}},
				},
			}},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	var form map[string]any
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] == "cat" {
			form = node["data"].(map[string]any)["form"].(map[string]any)
		}
	}
	items := form["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %v, want 2", items)
	}
	handles := map[string]string{}
	for _, raw := range items {
		item := raw.(map[string]any)
		handles[item["name"].(string)] = item["uuid"].(string)
	}
	if handles["one"] != "dup" || handles["two"] == "" || handles["two"] == "dup" {
		t.Fatalf("duplicate supplied handles were not separated: %v", handles)
	}
	ids := map[string]bool{}
	routes := map[string]string{}
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		id := edge["id"].(string)
		if id == "" || ids[id] {
			t.Errorf("missing or duplicate edge id %q", id)
		}
		ids[id] = true
		routes[edge["sourceHandle"].(string)] = edge["target"].(string)
	}
	if routes[handles["one"]] != "a" || routes[handles["two"]] != "b" {
		t.Fatalf("routes = %v, want %s->a and %s->b", routes, handles["one"], handles["two"])
	}
	if !reflect.DeepEqual(NormalizeForCanvas(in)["graph"], graph) {
		t.Error("deriving duplicate-handle graph twice was not deterministic")
	}
}

func TestNormalizeForCanvasCategorizeDuplicateDescriptionHandles(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a", "b"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"category_description": map[string]any{
					"one": map[string]any{"uuid": "dup", "to": []any{"a"}},
					"two": map[string]any{"uuid": "dup", "to": []any{"b"}},
				},
			}},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	var form map[string]any
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] == "cat" {
			form = node["data"].(map[string]any)["form"].(map[string]any)
		}
	}
	items := form["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %v, want 2", items)
	}
	handles := map[string]string{}
	for _, raw := range items {
		item := raw.(map[string]any)
		handles[item["name"].(string)] = item["uuid"].(string)
	}
	if handles["one"] != "dup" || handles["two"] == "" || handles["two"] == "dup" {
		t.Fatalf("duplicate description handles were not separated: %v", handles)
	}
	routes := map[string]string{}
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		routes[edge["sourceHandle"].(string)] = edge["target"].(string)
	}
	if routes[handles["one"]] != "a" || routes[handles["two"]] != "b" {
		t.Fatalf("routes = %v, want %s->a and %s->b", routes, handles["one"], handles["two"])
	}
}

func TestNormalizeForCanvasCategorizeMergesItemsAndDescription(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"b", "c", "d"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"items": []any{
					map[string]any{
						"name":        "shared",
						"uuid":        "shared-uuid",
						"description": "item description",
						"examples":    []any{"old"},
						"to":          []any{"a"},
					},
					map[string]any{
						"name":        "item-only",
						"uuid":        "only-uuid",
						"description": "only description",
						"examples":    []any{map[string]any{"value": "kept"}},
						"to":          []any{"b"},
					},
				},
				"category_description": map[string]any{
					"shared": map[string]any{
						"description": "map description",
						"examples":    []any{"new"},
						"to":          []any{"c"},
					},
					"map-only": map[string]any{
						"description": "map only description",
						"examples":    []any{map[string]any{"value": "m"}},
						"to":          []any{"d"},
					},
				},
			}},
		},
		"b": map[string]any{"name": "Message"},
		"c": map[string]any{"name": "Message"},
		"d": map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	var form map[string]any
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] == "cat" {
			form = node["data"].(map[string]any)["form"].(map[string]any)
		}
	}
	items := form["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %v, want 2 (item categories only; map-only names are not executable)", items)
	}
	if items[0].(map[string]any)["name"] != "shared" || items[1].(map[string]any)["name"] != "item-only" {
		t.Fatalf("item order = %v", items)
	}
	shared := items[0].(map[string]any)
	if shared["uuid"] != "shared-uuid" || shared["description"] != "map description" {
		t.Fatalf("shared item = %v", shared)
	}
	if examples, _ := shared["examples"].([]any); len(examples) != 1 || examples[0].(map[string]any)["value"] != "new" {
		t.Fatalf("shared examples = %v", shared["examples"])
	}
	only := items[1].(map[string]any)
	if only["uuid"] != "only-uuid" || only["description"] != "only description" {
		t.Fatalf("item-only = %v", only)
	}
	if examples, _ := only["examples"].([]any); len(examples) != 1 || examples[0].(map[string]any)["value"] != "kept" {
		t.Fatalf("item-only examples = %v", only["examples"])
	}
	for _, rawItem := range items {
		if rawItem.(map[string]any)["name"] == "map-only" {
			t.Fatal("map-only category was exposed as executable item")
		}
	}
	routes := map[string]string{}
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		routes[edge["sourceHandle"].(string)] = edge["target"].(string)
	}
	if routes["shared-uuid"] != "c" || routes["only-uuid"] != "b" || routes["start"] != "d" {
		t.Fatalf("routes = %v", routes)
	}
}

func TestNormalizeForCanvasCategorizeUUIDRouteFallback(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"messageA"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"items": []any{map[string]any{"name": "X", "uuid": "messageA"}},
			}},
		},
		"messageA": map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	var handle string
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		if edge["target"] == "messageA" {
			handle = edge["sourceHandle"].(string)
		}
	}
	if handle != "messageA" {
		t.Fatalf("uuid route fallback handle = %q, want messageA", handle)
	}
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] != "cat" {
			continue
		}
		items := node["data"].(map[string]any)["form"].(map[string]any)["items"].([]any)
		if items[0].(map[string]any)["uuid"] != "messageA" {
			t.Fatalf("item = %v", items[0])
		}
	}

	// A description-map uuid is a runtime fallback route too and overrides the
	// item's explicit route, so the saved canvas must keep that branch.
	override := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a", "messageC"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"items": []any{map[string]any{"name": "X", "uuid": "u1", "to": []any{"a"}}},
				"category_description": map[string]any{
					"X": map[string]any{"uuid": "messageC"},
				},
			}},
		},
		"a":        map[string]any{"name": "Message"},
		"messageC": map[string]any{"name": "Message"},
	}}
	graph = NormalizeForCanvas(override)["graph"].(map[string]any)
	routes := map[string]string{}
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		routes[edge["sourceHandle"].(string)] = edge["target"].(string)
	}
	if routes["u1"] != "messageC" {
		t.Fatalf("map uuid route fallback = %v, want u1->messageC", routes)
	}
}

func TestNormalizeForCanvasCategorizeMapExamplesOverride(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"items": []any{
					map[string]any{
						"name":        "X",
						"uuid":        "u1",
						"description": "item description",
						"examples":    []any{"old"},
						"to":          []any{"a"},
					},
					map[string]any{
						"name":     "S",
						"uuid":     "s1",
						"examples": []any{"keep"},
						"to":       []any{"a"},
					},
				},
				"category_description": map[string]any{
					"X": map[string]any{"description": "map description"},
					"S": "string description",
				},
			}},
		},
		"a": map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] != "cat" {
			continue
		}
		items := node["data"].(map[string]any)["form"].(map[string]any)["items"].([]any)
		x := items[0].(map[string]any)
		if x["description"] != "map description" {
			t.Fatalf("X description = %v", x["description"])
		}
		if examples, ok := x["examples"].([]any); !ok || len(examples) != 0 {
			t.Fatalf("map entry without examples must clear item examples: %v", x["examples"])
		}
		s := items[1].(map[string]any)
		if s["description"] != "string description" {
			t.Fatalf("S description = %v", s["description"])
		}
		if examples, ok := s["examples"].([]any); !ok || len(examples) != 1 || examples[0].(map[string]any)["value"] != "keep" {
			t.Fatalf("string description must preserve item examples: %v", s["examples"])
		}
		return
	}
	t.Fatal("cat node missing")
}

func TestNormalizeForCanvasCategorizeReconcilesDuplicateNames(t *testing.T) {
	base := map[string]any{
		"items": []any{
			map[string]any{
				"name":        "X",
				"uuid":        "u1",
				"description": "one",
				"examples":    []any{"e1"},
				"to":          []any{"a"},
			},
			map[string]any{
				"name":        "X",
				"uuid":        "u2",
				"description": "two",
				"examples":    []any{"e2"},
				"to":          []any{"b"},
			},
		},
		"category_description": map[string]any{
			"X": map[string]any{"to": []any{"c"}},
		},
	}
	in := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a", "b", "c"},
			"obj":        map[string]any{"component_name": "Categorize", "params": base},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
		"c": map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] != "cat" {
			continue
		}
		items := node["data"].(map[string]any)["form"].(map[string]any)["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("duplicate names not consolidated: %v", items)
		}
		item := items[0].(map[string]any)
		if item["name"] != "X" || item["uuid"] != "u1" || item["description"] != "two" {
			t.Fatalf("consolidated item = %v", item)
		}
		if examples, _ := item["examples"].([]any); len(examples) != 0 {
			t.Fatalf("map override should clear examples, got %v", item["examples"])
		}
	}
	routes := map[string]string{}
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		routes[edge["sourceHandle"].(string)] = edge["target"].(string)
	}
	if routes["u1"] != "c" {
		t.Fatalf("consolidated route = %v, want u1->c", routes)
	}
}

func TestNormalizeForCanvasCategorizeExplicitCategories(t *testing.T) {
	base := map[string]any{
		"items": []any{map[string]any{"name": "shared", "uuid": "u1", "to": []any{"a"}}},
		"category_description": map[string]any{
			"shared": map[string]any{"to": []any{"b"}},
			"ghost":  map[string]any{"to": []any{"c"}},
		},
	}
	in := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a", "b", "c"},
			"obj":        map[string]any{"component_name": "Categorize", "params": base},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
		"c": map[string]any{"name": "Message"},
	}}
	graph := NormalizeForCanvas(in)["graph"].(map[string]any)
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] == "cat" {
			items := node["data"].(map[string]any)["form"].(map[string]any)["items"].([]any)
			if len(items) != 1 || items[0].(map[string]any)["name"] != "shared" {
				t.Fatalf("without explicit categories only items are executable: %v", items)
			}
		}
	}
	base["categories"] = []any{"shared", "ghost"}
	graph = NormalizeForCanvas(in)["graph"].(map[string]any)
	for _, raw := range graph["nodes"].([]any) {
		node := raw.(map[string]any)
		if node["id"] != "cat" {
			continue
		}
		items := node["data"].(map[string]any)["form"].(map[string]any)["items"].([]any)
		if len(items) != 2 || items[0].(map[string]any)["name"] != "shared" || items[1].(map[string]any)["name"] != "ghost" {
			t.Fatalf("explicit categories = %v", items)
		}
		ghost := items[1].(map[string]any)
		if ghost["description"] != nil {
			t.Fatalf("explicit map-only category got unexpected description: %v", ghost)
		}
	}
	routes := map[string]string{}
	for _, raw := range graph["edges"].([]any) {
		edge := raw.(map[string]any)
		routes[edge["sourceHandle"].(string)] = edge["target"].(string)
	}
	if routes["u1"] != "b" {
		t.Fatalf("shared route = %v, want u1->b", routes)
	}
}

func findCategorizeForm(t *testing.T, canvas map[string]any, nodeID string) map[string]any {
	t.Helper()
	graph, _ := canvas["graph"].(map[string]any)
	if graph == nil {
		t.Fatal("canvas graph missing")
	}
	for _, raw := range graph["nodes"].([]any) {
		node, _ := raw.(map[string]any)
		if node == nil || node["id"] != nodeID {
			continue
		}
		form, _ := node["data"].(map[string]any)["form"].(map[string]any)
		if form == nil {
			t.Fatalf("node %s form missing", nodeID)
		}
		return form
	}
	t.Fatalf("node %s missing", nodeID)
	return nil
}

func categorizeEdgeRoutes(canvas map[string]any, nodeID string) map[string][]string {
	routes := map[string][]string{}
	graph, _ := canvas["graph"].(map[string]any)
	if graph == nil {
		return routes
	}
	for _, raw := range graph["edges"].([]any) {
		edge, _ := raw.(map[string]any)
		if edge == nil || edge["source"] != nodeID {
			continue
		}
		handle, _ := edge["sourceHandle"].(string)
		target, _ := edge["target"].(string)
		routes[handle] = append(routes[handle], target)
	}
	return routes
}

func copyCategorizeForm(form map[string]any) map[string]any {
	saved := map[string]any{}
	for key, value := range form {
		if key != "items" {
			saved[key] = value
		}
	}
	return saved
}

func addCategorizeFallbackUUID(fallback map[string]bool, raw any) {
	if uuid, _ := raw.(string); uuid != "" {
		fallback[uuid] = true
	}
}

func categorizeFallbackUUIDs(meta map[string]any) map[string]bool {
	fallback := map[string]bool{}
	switch uuids := meta["fallbackUuids"].(type) {
	case []any:
		for _, raw := range uuids {
			addCategorizeFallbackUUID(fallback, raw)
		}
	case []string:
		for _, uuid := range uuids {
			addCategorizeFallbackUUID(fallback, uuid)
		}
	}
	return fallback
}

func inferredCategorizeCategories(meta map[string]any, items []any) []any {
	fallback := categorizeFallbackUUIDs(meta)
	categories := make([]any, 0, len(items))
	for _, rawItem := range items {
		item := rawItem.(map[string]any)
		uuid, _ := item["uuid"].(string)
		if fallback[uuid] {
			continue
		}
		categories = append(categories, item["name"])
	}
	return categories
}

func syncSavedCategorizeDefault(saved map[string]any, items []any, defaultUUID string) {
	for _, rawItem := range items {
		item := rawItem.(map[string]any)
		if item["uuid"] == defaultUUID {
			saved["default_category"] = item["name"]
			return
		}
	}
	delete(saved, "default_category")
}

func applyCategorizeNormalizeMeta(saved, meta map[string]any, items []any) {
	if inferred, _ := meta["categoriesInferred"].(bool); inferred {
		saved["categories"] = inferredCategorizeCategories(meta, items)
	}
	if defaultUUID, _ := meta["defaultUuid"].(string); defaultUUID != "" {
		syncSavedCategorizeDefault(saved, items, defaultUUID)
	}
}

func categorizeRouteTargets(nodeID, handle string, edges []any) []any {
	targets := []any{}
	for _, rawEdge := range edges {
		edge := rawEdge.(map[string]any)
		if edge["source"] == nodeID && edge["sourceHandle"] == handle {
			targets = append(targets, edge["target"])
		}
	}
	return targets
}

func categorizeDescriptionEntry(item map[string]any, targets []any) map[string]any {
	entry := map[string]any{"examples": []any{}, "to": targets}
	if examples, _ := item["examples"].([]any); examples != nil {
		values := make([]any, 0, len(examples))
		for _, rawExample := range examples {
			values = append(values, rawExample.(map[string]any)["value"])
		}
		entry["examples"] = values
	}
	if value, ok := item["description"]; ok {
		entry["description"] = value
	}
	return entry
}

func buildCategorizeDescription(nodeID string, items, edges []any) map[string]any {
	desc := map[string]any{}
	for _, rawItem := range items {
		item := rawItem.(map[string]any)
		name, _ := item["name"].(string)
		handle, _ := item["uuid"].(string)
		desc[name] = categorizeDescriptionEntry(item, categorizeRouteTargets(nodeID, handle, edges))
	}
	return desc
}

// simulateCategorizeCanvasSave mirrors buildCategorize in build-dsl-components.ts:
// it applies the inferred-override marker to edited items, rebuilds
// category_description from the canvas form items and matching edges, drops the
// items array, and retains the marker and other form params.
func simulateCategorizeCanvasSave(t *testing.T, canvas map[string]any, nodeID string) map[string]any {
	t.Helper()
	form := findCategorizeForm(t, canvas, nodeID)
	graph := canvas["graph"].(map[string]any)
	items, _ := form["items"].([]any)
	saved := copyCategorizeForm(form)
	if meta, _ := form["__normalize_meta"].(map[string]any); meta != nil {
		applyCategorizeNormalizeMeta(saved, meta, items)
	}
	saved["category_description"] = buildCategorizeDescription(nodeID, items, graph["edges"].([]any))
	return saved
}

func normalizeCategorizeComponents(params map[string]any, downstream []string) map[string]any {
	components := map[string]any{
		"cat": map[string]any{
			"downstream": stringsToAny(downstream),
			"obj":        map[string]any{"component_name": "Categorize", "params": params},
		},
	}
	for _, dst := range downstream {
		components[dst] = map[string]any{"name": "Message"}
	}
	return NormalizeForCanvas(map[string]any{"components": components})
}

func renameCategorizeItems(items []any, renames map[string]string) {
	for _, raw := range items {
		item := raw.(map[string]any)
		if name, ok := renames[item["name"].(string)]; ok {
			item["name"] = name
		}
	}
}

func appendCategorizeItemAndEdge(canvas, form map[string]any, item map[string]any, edgeID, handle, target string) {
	form["items"] = append(form["items"].([]any), item)
	graph := canvas["graph"].(map[string]any)
	graph["edges"] = append(graph["edges"].([]any), map[string]any{
		"id": edgeID, "source": "cat", "sourceHandle": handle, "target": target,
	})
}

func appendCategorizeEdge(canvas map[string]any, edgeID, handle, target string) {
	graph := canvas["graph"].(map[string]any)
	graph["edges"] = append(graph["edges"].([]any), map[string]any{
		"id": edgeID, "source": "cat", "sourceHandle": handle, "target": target,
	})
}

func initialCategorizeEditSaved(t *testing.T) map[string]any {
	t.Helper()
	params := map[string]any{
		"default_category": "Other",
		"items": []any{
			map[string]any{"name": "A", "uuid": "a1", "to": []any{"a"}},
		},
		"category_description": map[string]any{
			"Other": map[string]any{"description": "fallback", "to": []any{"b"}},
		},
	}
	canvas := normalizeCategorizeComponents(params, []string{"a", "b"})
	form := findCategorizeForm(t, canvas, "cat")
	items := form["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("initial items = %v, want A and Other", items)
	}
	renameCategorizeItems(items, map[string]string{"A": "A2", "Other": "Other2"})
	appendCategorizeItemAndEdge(
		canvas,
		form,
		map[string]any{"name": "B", "uuid": "b1", "description": "added", "examples": []any{map[string]any{"value": "b"}}},
		"cat-b1-b",
		"b1",
		"b",
	)
	return simulateCategorizeCanvasSave(t, canvas, "cat")
}

func assertCategorizeStringList(t *testing.T, label string, form map[string]any, key string, want []any) {
	t.Helper()
	got, ok := form[key].([]any)
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("%s %s = %v, want %v", label, key, form[key], want)
	}
}

func assertCategorizeStringField(t *testing.T, label string, form map[string]any, key, want string) {
	t.Helper()
	if form[key] != want {
		t.Fatalf("%s %s = %v, want %s", label, key, form[key], want)
	}
}

func assertCategorizeDescriptionEntry(t *testing.T, desc map[string]any, name string, wantTo []any, wantDescription string, wantExamples []any) {
	t.Helper()
	entry, _ := desc[name].(map[string]any)
	if entry == nil {
		t.Fatalf("category_description missing %s: %v", name, desc)
	}
	if !reflect.DeepEqual(entry["to"], wantTo) {
		t.Fatalf("%s route = %v, want %v", name, entry["to"], wantTo)
	}
	if wantDescription != "" && entry["description"] != wantDescription {
		t.Fatalf("%s description = %v, want %s", name, entry["description"], wantDescription)
	}
	if wantExamples != nil && !reflect.DeepEqual(entry["examples"], wantExamples) {
		t.Fatalf("%s examples = %v, want %v", name, entry["examples"], wantExamples)
	}
}

func assertCategorizeInferredFlag(t *testing.T, label string, form map[string]any) {
	t.Helper()
	meta, _ := form["__normalize_meta"].(map[string]any)
	if inferred, _ := meta["categoriesInferred"].(bool); !inferred {
		t.Fatalf("%s lost inferred marker: %v", label, form["__normalize_meta"])
	}
}

func categorizeItemsByName(t *testing.T, form map[string]any) (map[string]string, []string) {
	t.Helper()
	items := form["items"].([]any)
	handles := make(map[string]string, len(items))
	order := make([]string, 0, len(items))
	for _, raw := range items {
		item := raw.(map[string]any)
		name := item["name"].(string)
		order = append(order, name)
		handles[name] = item["uuid"].(string)
	}
	return handles, order
}

func assertCategorizeOverrides(t *testing.T, label string, form map[string]any, categories []any, defaultCategory string) {
	t.Helper()
	assertCategorizeStringList(t, label, form, "categories", categories)
	assertCategorizeStringField(t, label, form, "default_category", defaultCategory)
}

func assertCategorizeRoutesByName(t *testing.T, label string, canvas map[string]any, nodeID string, want map[string][]string) {
	t.Helper()
	form := findCategorizeForm(t, canvas, nodeID)
	handles, _ := categorizeItemsByName(t, form)
	routes := categorizeEdgeRoutes(canvas, nodeID)
	got := make(map[string][]string, len(handles))
	for name, handle := range handles {
		got[name] = routes[handle]
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s routes = %v, want %v (handles=%v)", label, got, want, handles)
	}
}

func assertCategorizeInferredMeta(t *testing.T, label string, form map[string]any, handles map[string]string, fallbackName string) {
	t.Helper()
	meta, _ := form["__normalize_meta"].(map[string]any)
	if meta == nil {
		t.Fatalf("%s normalize marker missing", label)
	}
	if inferred, _ := meta["categoriesInferred"].(bool); !inferred {
		t.Fatalf("%s lost inferred flag: %v", label, meta)
	}
	wantFallback := []any{handles[fallbackName]}
	if fallback, _ := meta["fallbackUuids"].([]any); !reflect.DeepEqual(fallback, wantFallback) {
		t.Fatalf("%s fallbackUuids = %v, want %v", label, meta["fallbackUuids"], wantFallback)
	}
	if meta["defaultUuid"] != handles[fallbackName] {
		t.Fatalf("%s defaultUuid = %v, want %s", label, meta["defaultUuid"], handles[fallbackName])
	}
}

func assertCategorizeItemMetadata(t *testing.T, label string, form map[string]any, name, wantDescription string, wantExamples []any) {
	t.Helper()
	items := form["items"].([]any)
	for _, raw := range items {
		item := raw.(map[string]any)
		if item["name"] != name {
			continue
		}
		if item["description"] != wantDescription || !reflect.DeepEqual(item["examples"], wantExamples) {
			t.Fatalf("%s %s metadata = %v, want description=%s examples=%v", label, name, item, wantDescription, wantExamples)
		}
		return
	}
	t.Fatalf("%s missing item %s in %v", label, name, items)
}

func TestNormalizeForCanvasCategorizeDefaultCategoryRoute(t *testing.T) {
	params := map[string]any{
		"categories":       []any{"A"},
		"default_category": "Other",
		"category_description": map[string]any{
			"A":     map[string]any{"description": "allowed", "to": []any{"a"}},
			"Other": map[string]any{"description": "fallback", "to": []any{"b"}},
		},
	}
	components := map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a", "b"},
			"obj":        map[string]any{"component_name": "Categorize", "params": params},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
	}
	canvas := NormalizeForCanvas(map[string]any{"components": components})
	form := findCategorizeForm(t, canvas, "cat")
	items := form["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %v, want allowed A plus configured default Other", items)
	}
	handles := map[string]string{}
	for _, raw := range items {
		item := raw.(map[string]any)
		handles[item["name"].(string)] = item["uuid"].(string)
	}
	if handles["A"] == "" || handles["Other"] == "" || handles["A"] == handles["Other"] {
		t.Fatalf("handles = %v", handles)
	}
	if categories, ok := form["categories"].([]any); !ok || len(categories) != 1 || categories[0] != "A" {
		t.Fatalf("explicit allowed categories changed: %v", form["categories"])
	}
	if form["default_category"] != "Other" {
		t.Fatalf("default_category = %v", form["default_category"])
	}
	meta, _ := form["__normalize_meta"].(map[string]any)
	if meta == nil {
		t.Fatal("normalize meta missing")
	}
	if inferred, _ := meta["categoriesInferred"].(bool); inferred {
		t.Fatalf("explicit categories marked inferred: %v", meta)
	}
	if fallback, _ := meta["fallbackUuids"].([]any); !reflect.DeepEqual(fallback, []any{handles["Other"]}) {
		t.Fatalf("fallbackUuids = %v, want [%s]", meta["fallbackUuids"], handles["Other"])
	}
	if meta["defaultUuid"] != handles["Other"] {
		t.Fatalf("defaultUuid = %v, want %s", meta["defaultUuid"], handles["Other"])
	}
	routes := categorizeEdgeRoutes(canvas, "cat")
	if !reflect.DeepEqual(routes[handles["A"]], []string{"a"}) || !reflect.DeepEqual(routes[handles["Other"]], []string{"b"}) {
		t.Fatalf("routes = %v", routes)
	}

	saved := simulateCategorizeCanvasSave(t, canvas, "cat")
	savedDesc, _ := saved["category_description"].(map[string]any)
	other, _ := savedDesc["Other"].(map[string]any)
	if other == nil || !reflect.DeepEqual(other["to"], []any{"b"}) {
		t.Fatalf("saved category_description lost default route: %v", savedDesc)
	}
	if categories, ok := saved["categories"].([]any); !ok || len(categories) != 1 || categories[0] != "A" {
		t.Fatalf("saved explicit categories changed: %v", saved["categories"])
	}

	// Reload the saved component: both the allowed category and the configured
	// default must keep their branch edges.
	reloaded := NormalizeForCanvas(map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a", "b"},
			"obj":        map[string]any{"component_name": "Categorize", "params": saved},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
	}})
	reloadedRoutes := categorizeEdgeRoutes(reloaded, "cat")
	values := map[string]string{}
	for handle, targets := range reloadedRoutes {
		if handle == "start" || len(targets) != 1 {
			continue
		}
		values[handle] = targets[0]
	}
	foundOther := false
	for _, target := range values {
		if target == "b" {
			foundOther = true
		}
	}
	if !foundOther {
		t.Fatalf("reloaded routes lost default Other->b: %v", reloadedRoutes)
	}
	reloadedForm := findCategorizeForm(t, reloaded, "cat")
	if reloadedForm["default_category"] != "Other" {
		t.Fatalf("reloaded default_category = %v", reloadedForm["default_category"])
	}
}

func TestNormalizeForCanvasCategorizeImplicitDefaultPreserved(t *testing.T) {
	components := map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a", "b"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"items": []any{
					map[string]any{"name": "Z", "uuid": "z1", "to": []any{"a"}},
					map[string]any{"name": "A", "uuid": "a1", "to": []any{"b"}},
				},
			}},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
	}
	canvas := NormalizeForCanvas(map[string]any{"components": components})
	form := findCategorizeForm(t, canvas, "cat")
	if _, exists := form["default_category"]; exists {
		t.Fatalf("implicit default should not be persisted as explicit config: %v", form["default_category"])
	}
	if categories, ok := form["categories"].([]any); !ok || !reflect.DeepEqual(categories, []any{"Z", "A"}) {
		t.Fatalf("implicit allowed order not recorded: %v", form["categories"])
	}
	meta, _ := form["__normalize_meta"].(map[string]any)
	if inferred, _ := meta["categoriesInferred"].(bool); !inferred {
		t.Fatalf("implicit categories not marked inferred: %v", meta)
	}
	if _, exists := meta["defaultUuid"]; exists {
		t.Fatalf("implicit default should not use explicit default sync: %v", meta)
	}
	saved := simulateCategorizeCanvasSave(t, canvas, "cat")
	if _, exists := saved["default_category"]; exists {
		t.Fatalf("saved implicit default became explicit: %v", saved["default_category"])
	}
	if categories, ok := saved["categories"].([]any); !ok || !reflect.DeepEqual(categories, []any{"Z", "A"}) {
		t.Fatalf("saved implicit allowed order = %v", saved["categories"])
	}
	reloaded := NormalizeForCanvas(map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a", "b"},
			"obj":        map[string]any{"component_name": "Categorize", "params": saved},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
	}})
	reloadForm := findCategorizeForm(t, reloaded, "cat")
	reloadItems := reloadForm["items"].([]any)
	if len(reloadItems) != 2 || reloadItems[0].(map[string]any)["name"] != "Z" || reloadItems[1].(map[string]any)["name"] != "A" {
		t.Fatalf("reloaded item order changed: %v", reloadItems)
	}
	routes := categorizeEdgeRoutes(reloaded, "cat")
	zHandle := ""
	for _, raw := range reloadItems {
		item := raw.(map[string]any)
		if item["name"] == "Z" {
			zHandle = item["uuid"].(string)
		}
	}
	if zHandle == "" || !reflect.DeepEqual(routes[zHandle], []string{"a"}) {
		t.Fatalf("reloaded Z route = %v (handle %q), routes=%v", routes[zHandle], zHandle, routes)
	}
}

func TestNormalizeForCanvasCategorizeDefaultWithoutExplicitCategories(t *testing.T) {
	params := map[string]any{
		"default_category": "Other",
		"items": []any{
			map[string]any{"name": "A", "uuid": "a1", "to": []any{"a"}},
		},
		"category_description": map[string]any{
			"Other": map[string]any{"description": "fallback", "to": []any{"b"}},
		},
	}
	components := map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a", "b"},
			"obj":        map[string]any{"component_name": "Categorize", "params": params},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
	}
	canvas := NormalizeForCanvas(map[string]any{"components": components})
	form := findCategorizeForm(t, canvas, "cat")
	if categories, ok := form["categories"].([]any); !ok || !reflect.DeepEqual(categories, []any{"A"}) {
		t.Fatalf("implicit allowed categories not preserved: %v", form["categories"])
	}
	meta, _ := form["__normalize_meta"].(map[string]any)
	if inferred, _ := meta["categoriesInferred"].(bool); !inferred {
		t.Fatalf("implicit categories not marked inferred: %v", meta)
	}
	items := form["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %v, want A plus default Other", items)
	}
	handles := map[string]string{}
	for _, raw := range items {
		item := raw.(map[string]any)
		handles[item["name"].(string)] = item["uuid"].(string)
	}
	if fallback, _ := meta["fallbackUuids"].([]any); !reflect.DeepEqual(fallback, []any{handles["Other"]}) {
		t.Fatalf("fallbackUuids = %v, want [%s]", meta["fallbackUuids"], handles["Other"])
	}
	if meta["defaultUuid"] != handles["Other"] {
		t.Fatalf("defaultUuid = %v, want %s", meta["defaultUuid"], handles["Other"])
	}
	routes := categorizeEdgeRoutes(canvas, "cat")
	if !reflect.DeepEqual(routes[handles["A"]], []string{"a"}) || !reflect.DeepEqual(routes[handles["Other"]], []string{"b"}) {
		t.Fatalf("routes = %v", routes)
	}
	saved := simulateCategorizeCanvasSave(t, canvas, "cat")
	if categories, ok := saved["categories"].([]any); !ok || !reflect.DeepEqual(categories, []any{"A"}) {
		t.Fatalf("saved allowed categories expanded: %v", saved["categories"])
	}
	savedDesc := saved["category_description"].(map[string]any)
	if other, _ := savedDesc["Other"].(map[string]any); other == nil || !reflect.DeepEqual(other["to"], []any{"b"}) {
		t.Fatalf("saved default route lost: %v", savedDesc)
	}
	reloaded := NormalizeForCanvas(map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a", "b"},
			"obj":        map[string]any{"component_name": "Categorize", "params": saved},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
	}})
	reloadForm := findCategorizeForm(t, reloaded, "cat")
	if categories, ok := reloadForm["categories"].([]any); !ok || !reflect.DeepEqual(categories, []any{"A"}) {
		t.Fatalf("reloaded allowed categories changed: %v", reloadForm["categories"])
	}
	reloadItems := reloadForm["items"].([]any)
	if len(reloadItems) != 2 {
		t.Fatalf("reloaded items = %v", reloadItems)
	}
	reloadRoutes := categorizeEdgeRoutes(reloaded, "cat")
	foundFallback := false
	for _, raw := range reloadItems {
		item := raw.(map[string]any)
		if item["name"] == "Other" && reflect.DeepEqual(reloadRoutes[item["uuid"].(string)], []string{"b"}) {
			foundFallback = true
		}
	}
	if !foundFallback {
		t.Fatalf("reloaded default fallback route lost: %v", reloadRoutes)
	}
}

func TestNormalizeForCanvasCategorizeCanvasEditsSyncInferredOverrides(t *testing.T) {
	t.Run("first edit syncs generated categories on save and components-only reload", func(t *testing.T) {
		saved := initialCategorizeEditSaved(t)
		assertCategorizeInferredFlag(t, "first save", saved)
		assertCategorizeOverrides(t, "first save", saved, []any{"A2", "B"}, "Other2")
		desc := saved["category_description"].(map[string]any)
		assertCategorizeDescriptionEntry(t, desc, "A2", []any{"a"}, "", nil)
		assertCategorizeDescriptionEntry(t, desc, "B", []any{"b"}, "added", []any{"b"})
		assertCategorizeDescriptionEntry(t, desc, "Other2", []any{"b"}, "", nil)

		reloaded := normalizeCategorizeComponents(saved, []string{"a", "b"})
		reloadForm := findCategorizeForm(t, reloaded, "cat")
		assertCategorizeOverrides(t, "first reload", reloadForm, []any{"A2", "B"}, "Other2")
		handles, order := categorizeItemsByName(t, reloadForm)
		if !reflect.DeepEqual(order, []string{"A2", "B", "Other2"}) {
			t.Fatalf("first reload item order = %v, want A2,B,Other2", order)
		}
		assertCategorizeRoutesByName(t, "first reload", reloaded, "cat", map[string][]string{
			"A2": {"a"}, "B": {"b"}, "Other2": {"b"},
		})
		assertCategorizeInferredMeta(t, "first reload", reloadForm, handles, "Other2")
	})

	t.Run("second edit after components-only reload keeps syncing", func(t *testing.T) {
		reloaded := normalizeCategorizeComponents(initialCategorizeEditSaved(t), []string{"a", "b"})
		reloadForm := findCategorizeForm(t, reloaded, "cat")
		items := append(reloadForm["items"].([]any), map[string]any{
			"name": "C", "uuid": "c1", "description": "second", "examples": []any{map[string]any{"value": "c"}},
		})
		reloadForm["items"] = items
		appendCategorizeEdge(reloaded, "cat-c1-c", "c1", "c")

		saved2 := simulateCategorizeCanvasSave(t, reloaded, "cat")
		assertCategorizeInferredFlag(t, "second save", saved2)
		assertCategorizeOverrides(t, "second save", saved2, []any{"A2", "B", "C"}, "Other2")
		desc2 := saved2["category_description"].(map[string]any)
		assertCategorizeDescriptionEntry(t, desc2, "C", []any{"c"}, "", nil)
		assertCategorizeDescriptionEntry(t, desc2, "Other2", []any{"b"}, "", nil)

		reloaded2 := normalizeCategorizeComponents(saved2, []string{"a", "b", "c"})
		reloadForm2 := findCategorizeForm(t, reloaded2, "cat")
		assertCategorizeOverrides(t, "second reload", reloadForm2, []any{"A2", "B", "C"}, "Other2")
		handles2, order2 := categorizeItemsByName(t, reloadForm2)
		if !reflect.DeepEqual(order2, []string{"A2", "B", "C", "Other2"}) {
			t.Fatalf("second reload item order = %v, want A2,B,C,Other2", order2)
		}
		assertCategorizeItemMetadata(t, "second reload", reloadForm2, "B", "added", []any{map[string]any{"value": "b"}})
		assertCategorizeRoutesByName(t, "second reload", reloaded2, "cat", map[string][]string{
			"A2": {"a"}, "B": {"b"}, "C": {"c"}, "Other2": {"b"},
		})
		assertCategorizeInferredMeta(t, "second reload", reloadForm2, handles2, "Other2")
	})
}

func TestNormalizeForCanvasCategorizeUsesOuterDownstreamOnly(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"b"},
			"obj": map[string]any{
				"component_name": "Categorize",
				"downstream":     []any{"a", "b"},
				"params": map[string]any{
					"items": []any{map[string]any{"name": "X", "uuid": "u1", "to": []any{"a"}}},
				},
			},
		},
		"a": map[string]any{"name": "Message"},
		"b": map[string]any{"name": "Message"},
	}}
	routes := categorizeEdgeRoutes(NormalizeForCanvas(in), "cat")
	if _, ok := routes["u1"]; ok {
		t.Fatalf("nested-only target was bound to category handle: %v", routes)
	}
	if !reflect.DeepEqual(routes["start"], []string{"b"}) {
		t.Fatalf("fallback route = %v, want b from outer downstream", routes)
	}
}

func TestNormalizeForCanvasCategorizeFirstTargetRule(t *testing.T) {
	t.Run("empty first falls back to uuid", func(t *testing.T) {
		in := map[string]any{"components": map[string]any{
			"cat": map[string]any{
				"downstream": []any{"a", "b"},
				"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
					"items": []any{map[string]any{"name": "X", "uuid": "a", "to": []any{"", "b"}}},
				}},
			},
			"a": map[string]any{"name": "Message"},
			"b": map[string]any{"name": "Message"},
		}}
		routes := categorizeEdgeRoutes(NormalizeForCanvas(in), "cat")
		if !reflect.DeepEqual(routes["a"], []string{"a"}) {
			t.Fatalf("routes = %v, want uuid fallback a->a", routes)
		}
		if _, ok := routes["b"]; ok {
			t.Fatalf("later target b was promoted: %v", routes)
		}
	})

	t.Run("unregistered first target yields no successor", func(t *testing.T) {
		in := map[string]any{"components": map[string]any{
			"cat": map[string]any{
				"downstream": []any{"b"},
				"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
					"items": []any{map[string]any{"name": "X", "uuid": "u1", "to": []any{"ghost", "b"}}},
				}},
			},
			"b": map[string]any{"name": "Message"},
		}}
		canvas := NormalizeForCanvas(in)
		routes := categorizeEdgeRoutes(canvas, "cat")
		if _, ok := routes["u1"]; ok {
			t.Fatalf("later target b promoted under category handle: %v", routes)
		}
		if !reflect.DeepEqual(routes["start"], []string{"b"}) {
			t.Fatalf("fallback start route = %v, want b", routes["start"])
		}
		saved := simulateCategorizeCanvasSave(t, canvas, "cat")
		savedDesc := saved["category_description"].(map[string]any)
		entry := savedDesc["X"].(map[string]any)
		if targets, _ := entry["to"].([]any); len(targets) != 0 {
			t.Fatalf("save promoted ghost/b route: %v", entry["to"])
		}
	})

	t.Run("first valid target only", func(t *testing.T) {
		in := map[string]any{"components": map[string]any{
			"cat": map[string]any{
				"downstream": []any{"a", "b"},
				"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
					"items": []any{map[string]any{"name": "X", "uuid": "u1", "to": []any{"a", "b"}}},
				}},
			},
			"a": map[string]any{"name": "Message"},
			"b": map[string]any{"name": "Message"},
		}}
		routes := categorizeEdgeRoutes(NormalizeForCanvas(in), "cat")
		if !reflect.DeepEqual(routes["u1"], []string{"a"}) {
			t.Fatalf("routes for u1 = %v, want only runtime first target a", routes["u1"])
		}
	})
}

func TestNormalizeForCanvasCategorizeReservedHandles(t *testing.T) {
	for _, reserved := range []string{"start", "agentBottom", "agentTop", "agentException", "tool", "end_cpn_ids"} {
		in := map[string]any{"components": map[string]any{
			"cat": map[string]any{
				"downstream": []any{"a", "b"},
				"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
					"items": []any{map[string]any{"name": "X", "uuid": reserved, "to": []any{"a"}}},
				}},
			},
			"a": map[string]any{"name": "Message"},
			"b": map[string]any{"name": "Message"},
		}}
		canvas := NormalizeForCanvas(in)
		form := findCategorizeForm(t, canvas, "cat")
		items := form["items"].([]any)
		handle := items[0].(map[string]any)["uuid"].(string)
		if handle == reserved {
			t.Errorf("reserved handle %q was reused as category uuid", reserved)
		}
		routes := categorizeEdgeRoutes(canvas, "cat")
		if !reflect.DeepEqual(routes[handle], []string{"a"}) {
			t.Errorf("reserved %q: category route = %v", reserved, routes[handle])
		}
		if !reflect.DeepEqual(routes["start"], []string{"b"}) {
			t.Errorf("reserved %q: fallback start route = %v, want b", reserved, routes["start"])
		}
	}

	in := map[string]any{"components": map[string]any{
		"cat": map[string]any{
			"downstream": []any{"a"},
			"obj": map[string]any{"component_name": "Categorize", "params": map[string]any{
				"items": []any{map[string]any{"name": "X", "uuid": "end", "to": []any{"a"}}},
			}},
		},
		"a": map[string]any{"name": "Message"},
	}}
	canvas := NormalizeForCanvas(in)
	form := findCategorizeForm(t, canvas, "cat")
	if handle := form["items"].([]any)[0].(map[string]any)["uuid"]; handle != "end" {
		t.Fatalf("supplied end uuid changed: %v", handle)
	}
	if routes := categorizeEdgeRoutes(canvas, "cat"); !reflect.DeepEqual(routes["end"], []string{"a"}) {
		t.Fatalf("initial end route = %v", routes)
	}
	reloaded := NormalizeForCanvas(canvas)
	if routes := categorizeEdgeRoutes(reloaded, "cat"); !reflect.DeepEqual(routes["end"], []string{"a"}) {
		t.Fatalf("reloaded end route rewritten: %v", routes)
	}
}

func TestNormalizeRestoresLoopGroupsFromComponents(t *testing.T) {
	in := loadFixture(t, "all.json")
	wantParents := buildParentMap(in)
	delete(in, "graph")

	canvas := NormalizeForCanvas(in)
	if got := buildParentMap(canvas); !reflect.DeepEqual(got, wantParents) {
		t.Errorf("derived parents = %v, want %v", got, wantParents)
	}
	flat := canvas["components"].(map[string]any)
	seen := make(map[string]bool)
	for _, id := range nodeIDs(t, canvas) {
		parent := wantParents[id]
		if parent != "" && !seen[parent] {
			t.Errorf("%s appears before its parent %s", id, parent)
		}
		seen[id] = true
	}
	for id, parent := range wantParents {
		if got := flat[id].(map[string]any)["parent_id"]; got != parent {
			t.Errorf("%s parent_id = %v, want %s", id, got, parent)
		}
	}

	comps := NormalizeForRun(in)["components"].(map[string]any)
	for _, id := range []string{"LoopItem:InputUntil1Start", "IterationItem:IterStart"} {
		if _, ok := comps[id]; ok {
			t.Errorf("%s was not folded into its parent", id)
		}
	}
	for id, want := range map[string][]any{
		"Loop:InputUntil1":      {"Message:LoopDone", "UserFillUp:LoopInput"},
		"Iteration:IterateList": {"Message:IterDone", "StringTransform:FmtItem"},
	} {
		if got := comps[id].(map[string]any)["downstream"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s downstream = %v, want %v", id, got, want)
		}
	}
}

func TestNormalizeSkipsUnresolvedParents(t *testing.T) {
	in := map[string]any{"components": map[string]any{
		"Loop:a": map[string]any{"name": "Loop", "parent_id": "Loop:a"},
		"Loop:b": map[string]any{"name": "Loop", "parent_id": "missing"},
	}}
	canvas := NormalizeForCanvas(in)
	if got := nodeIDs(t, canvas); !equalStringSlices(got, []string{"Loop:a", "Loop:b"}) {
		t.Errorf("derived nodes = %v, want both loops", got)
	}
	if got := buildParentMap(canvas); len(got) != 0 {
		t.Errorf("unexpected parents = %v", got)
	}
}

// TestNormalize_DeterministicNodeOrder guards against the Go runtime
// map iteration lottery producing a different graph layout on
// successive normalize passes. The function must sort the component
// ids before iterating so the layout (x = 50 + i*350) is a stable
// function of the input dsl.
func TestNormalize_DeterministicNodeOrder(t *testing.T) {
	comps := map[string]any{}
	for _, k := range []string{"z", "a", "m", "b"} {
		comps[k] = map[string]any{
			"obj":        map[string]any{"component_name": "Begin", "params": map[string]any{}},
			"downstream": []any{},
		}
	}
	first := NormalizeForCanvas(map[string]any{"components": comps})
	second := NormalizeForCanvas(map[string]any{"components": comps})

	idsFirst := nodeIDs(t, first)
	idsSecond := nodeIDs(t, second)
	if !equalStringSlices(idsFirst, idsSecond) {
		t.Errorf("non-deterministic order: first=%v second=%v", idsFirst, idsSecond)
	}
	// Sorted order expected.
	want := []string{"a", "b", "m", "z"}
	if !equalStringSlices(idsFirst, want) {
		t.Errorf("node order = %v, want %v", idsFirst, want)
	}
}

// TestNormalize_HandleIdsEnforced ensures source/target handle ids
// match the front-end's React Flow convention (source=start,
// target=end) regardless of which value the writer used. Agent/tool
// handles (non-"end"/"start" ids) are left alone.
func TestNormalize_HandleIdsEnforced(t *testing.T) {
	in := map[string]any{
		"graph": map[string]any{
			"nodes": []any{
				map[string]any{"id": "a", "type": "beginNode"},
				map[string]any{"id": "b", "type": "messageNode"},
			},
			"edges": []any{
				// Inverted: source uses "end" instead of "start".
				map[string]any{
					"id":           "e1",
					"source":       "a",
					"target":       "b",
					"sourceHandle": "end",
					"targetHandle": "start",
				},
				// Agent/tool handle: must NOT be touched.
				map[string]any{
					"id":           "e2",
					"source":       "a",
					"target":       "b",
					"sourceHandle": "tool-1",
					"targetHandle": "tool-1",
				},
			},
		},
		"components": map[string]any{},
	}
	out := NormalizeForCanvas(in)
	edges, _ := out["graph"].(map[string]any)["edges"].([]any)
	if len(edges) != 2 {
		t.Fatalf("edges length = %d, want 2", len(edges))
	}
	e1, _ := edges[0].(map[string]any)
	if e1["sourceHandle"] != "start" {
		t.Errorf("e1 sourceHandle = %v, want start", e1["sourceHandle"])
	}
	if e1["targetHandle"] != "end" {
		t.Errorf("e1 targetHandle = %v, want end", e1["targetHandle"])
	}
	e2, _ := edges[1].(map[string]any)
	if e2["sourceHandle"] != "tool-1" {
		t.Errorf("e2 sourceHandle = %v, want tool-1 (preserved)", e2["sourceHandle"])
	}
	if e2["targetHandle"] != "tool-1" {
		t.Errorf("e2 targetHandle = %v, want tool-1 (preserved)", e2["targetHandle"])
	}
}

// TestNormalizeForRun_FoldsLoopAndIteration is the runtime
// compatibility step: a dsl carrying the legacy Loop+LoopItem or
// Iteration+IterationItem node pair must be folded into a single
// Loop/Parallel node, with the child node removed and its downstream
// merged into the parent. Iteration parents are also renamed to
// "Parallel" so downstream compile/expand paths only see modern names.
//
// Two cases are exercised end-to-end:
//
//  1. Loop:abc + LoopItem:def + Body:1 → Loop:abc + Body:1
//     (child dropped; Body:1 appended to parent.downstream)
//  2. Iteration:abc + IterationItem:def + Body:1 → Parallel:abc + Body:1
//     (child dropped; parent renamed to Parallel; Body:1 appended)
func TestNormalizeForRun_FoldsLoopAndIteration(t *testing.T) {
	t.Run("LoopPlusLoopItem", func(t *testing.T) {
		in := map[string]any{
			"graph": map[string]any{
				"nodes": []any{
					map[string]any{"id": "Loop:abc", "type": "loopNode"},
					map[string]any{"id": "LoopItem:def", "type": "loopStartNode", "parentId": "Loop:abc"},
					map[string]any{"id": "Body:1", "type": "messageNode"},
				},
				"edges": []any{},
			},
			"components": map[string]any{
				"Loop:abc": map[string]any{
					"obj":        map[string]any{"component_name": "Loop", "params": map[string]any{"k": "v"}},
					"downstream": []any{"LoopItem:def"},
				},
				"LoopItem:def": map[string]any{
					"obj":        map[string]any{"component_name": "LoopItem", "params": map[string]any{}},
					"downstream": []any{"Body:1"},
				},
				"Body:1": map[string]any{
					"obj":        map[string]any{"component_name": "Message", "params": map[string]any{}},
					"downstream": []any{},
				},
			},
		}
		out := NormalizeForRun(in)
		comps, _ := out["components"].(map[string]any)
		if _, dropped := comps["LoopItem:def"]; dropped {
			t.Error("LoopItem:def should be folded away")
		}
		parent, _ := comps["Loop:abc"].(map[string]any)
		if parent == nil {
			t.Fatal("Loop:abc missing after fold")
		}
		ds, _ := parent["downstream"].([]any)
		gotDS := stringSliceAny(ds)
		if !equalStringSlices(gotDS, []string{"Body:1"}) {
			t.Errorf("parent.downstream = %v, want [Body:1]", gotDS)
		}
	})

	t.Run("IterationPlusIterationItem", func(t *testing.T) {
		in := map[string]any{
			"graph": map[string]any{
				"nodes": []any{
					map[string]any{"id": "Iteration:abc", "type": "iterationNode"},
					map[string]any{"id": "IterationItem:def", "type": "iterationStartNode", "parentId": "Iteration:abc"},
					map[string]any{"id": "Body:1", "type": "messageNode"},
				},
				"edges": []any{},
			},
			"components": map[string]any{
				"Iteration:abc": map[string]any{
					"obj":        map[string]any{"component_name": "Iteration", "params": map[string]any{"items_ref": "x"}},
					"downstream": []any{"IterationItem:def"},
				},
				"IterationItem:def": map[string]any{
					"obj":        map[string]any{"component_name": "IterationItem", "params": map[string]any{}},
					"downstream": []any{"Body:1"},
				},
				"Body:1": map[string]any{
					"obj":        map[string]any{"component_name": "Message", "params": map[string]any{}},
					"downstream": []any{},
				},
			},
		}
		out := NormalizeForRun(in)
		comps, _ := out["components"].(map[string]any)
		if _, dropped := comps["IterationItem:def"]; dropped == false {
			// has anything, we want it dropped
			if comps["IterationItem:def"] != nil {
				t.Error("IterationItem:def should be folded away")
			}
		}
		parent, _ := comps["Iteration:abc"].(map[string]any)
		if parent == nil {
			t.Fatal("Iteration:abc missing after fold")
		}
		// Renamed to "Parallel".
		if obj, _ := parent["obj"].(map[string]any); obj != nil {
			if obj["component_name"] != "Parallel" {
				t.Errorf("parent.obj.component_name = %v, want Parallel", obj["component_name"])
			}
		}
		ds, _ := parent["downstream"].([]any)
		gotDS := stringSliceAny(ds)
		if !equalStringSlices(gotDS, []string{"Body:1"}) {
			t.Errorf("parent.downstream = %v, want [Body:1]", gotDS)
		}
		// Graph node label also renamed so the front-end's
		// componentNameToNodeTypeMap lookup ("Parallel" →
		// "parallelNode") succeeds.
		graph, _ := out["graph"].(map[string]any)
		if graph != nil {
			nodes, _ := graph["nodes"].([]any)
			for _, n := range nodes {
				nm, _ := n.(map[string]any)
				if nm == nil {
					continue
				}
				if nm["id"] != "Iteration:abc" {
					continue
				}
				if data, _ := nm["data"].(map[string]any); data != nil {
					if data["label"] != "Parallel" {
						t.Errorf("graph node data.label = %v, want Parallel", data["label"])
					}
				}
				if nm["type"] != "parallelNode" {
					t.Errorf("graph node type = %v, want parallelNode", nm["type"])
				}
			}
		}
	})
}

func TestNormalizeForRun_RewritesLegacyIterationAliases(t *testing.T) {
	in := map[string]any{
		"graph": map[string]any{
			"nodes": []any{
				map[string]any{"id": "Iteration:abc", "type": "iterationNode"},
				map[string]any{"id": "IterationItem:def", "type": "iterationStartNode", "parentId": "Iteration:abc"},
				map[string]any{"id": "Body:1", "type": "messageNode"},
			},
			"edges": []any{},
		},
		"components": map[string]any{
			"Iteration:abc": map[string]any{
				"obj": map[string]any{
					"component_name": "Iteration",
					"params": map[string]any{
						"items_ref": "sys.arr",
						"outputs": map[string]any{
							"lines": map[string]any{
								"ref":  "StringTransform:FmtItem@result",
								"type": "Array<string>",
							},
						},
					},
				},
				"downstream": []any{"IterationItem:def", "Done:1"},
			},
			"IterationItem:def": map[string]any{
				"obj":        map[string]any{"component_name": "IterationItem", "params": map[string]any{}},
				"downstream": []any{"Body:1"},
			},
			"Body:1": map[string]any{
				"obj": map[string]any{
					"component_name": "Message",
					"params": map[string]any{
						"content": []any{
							"{IterationItem:def@index}: {IterationItem:def@item}",
						},
					},
				},
				"downstream": []any{},
			},
			"Done:1": map[string]any{
				"obj": map[string]any{
					"component_name": "Message",
					"params": map[string]any{
						"content": []any{
							"done {Iteration:abc@lines}",
						},
					},
				},
				"downstream": []any{},
			},
		},
	}

	out := NormalizeForRun(in)
	comps, _ := out["components"].(map[string]any)
	body, _ := comps["Body:1"].(map[string]any)
	if body == nil {
		t.Fatal("Body:1 missing after normalize")
	}
	obj, _ := body["obj"].(map[string]any)
	params, _ := obj["params"].(map[string]any)
	content, _ := params["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content len = %d, want 1", len(content))
	}
	got, _ := content[0].(string)
	want := "{index}: {item}"
	if got != want {
		t.Fatalf("legacy iteration aliases: got %q, want %q", got, want)
	}
}

// TestNormalizeForCanvas_PreservesIterationCanvasShape pins the
// front-end protocol boundary: canvas-facing normalization may repair
// graph structure, but it must not rename Iteration to Parallel or
// emit the internal parallelNode type.
func TestNormalizeForCanvas_PreservesIterationCanvasShape(t *testing.T) {
	in := map[string]any{
		"graph": map[string]any{
			"nodes": []any{
				map[string]any{
					"id":   "Iteration:abc",
					"type": "iterationNode",
					"data": map[string]any{"label": "Iteration", "name": "Iteration"},
				},
				map[string]any{
					"id":       "IterationItem:def",
					"type":     "iterationStartNode",
					"parentId": "Iteration:abc",
					"data":     map[string]any{"label": "IterationItem", "name": "IterationItem"},
				},
			},
			"edges": []any{},
		},
		"components": map[string]any{
			"Iteration:abc": map[string]any{
				"obj":        map[string]any{"component_name": "Iteration", "params": map[string]any{"items_ref": "x"}},
				"downstream": []any{"IterationItem:def"},
			},
			"IterationItem:def": map[string]any{
				"obj":        map[string]any{"component_name": "IterationItem", "params": map[string]any{}},
				"downstream": []any{},
			},
		},
	}

	out := NormalizeForCanvas(in)
	comps, _ := out["components"].(map[string]any)
	parent, _ := comps["Iteration:abc"].(map[string]any)
	if parent == nil {
		t.Fatal("Iteration:abc missing after canvas normalize")
	}
	if obj, _ := parent["obj"].(map[string]any); obj != nil {
		if obj["component_name"] != "Iteration" {
			t.Errorf("canvas normalize renamed component_name = %v, want Iteration", obj["component_name"])
		}
	}
	if _, ok := comps["IterationItem:def"]; !ok {
		t.Error("canvas normalize folded away IterationItem:def; want preserved")
	}

	graph, _ := out["graph"].(map[string]any)
	nodes, _ := graph["nodes"].([]any)
	for _, n := range nodes {
		nm, _ := n.(map[string]any)
		if nm == nil || nm["id"] != "Iteration:abc" {
			continue
		}
		if nm["type"] != "iterationNode" {
			t.Errorf("canvas normalize graph node type = %v, want iterationNode", nm["type"])
		}
		if data, _ := nm["data"].(map[string]any); data != nil {
			if data["label"] != "Iteration" {
				t.Errorf("canvas normalize graph label = %v, want Iteration", data["label"])
			}
		}
	}
}

// TestNormalizeForCanvas_RepairsLeakedParallelShape verifies that a
// historically polluted stored DSL is repaired on read before it goes
// back to the front-end: internal Parallel / parallelNode must be
// mapped back to Iteration / iterationNode without mutating the input.
func TestNormalizeForCanvas_RepairsLeakedParallelShape(t *testing.T) {
	in := map[string]any{
		"graph": map[string]any{
			"nodes": []any{
				map[string]any{
					"id":   "Iteration:abc",
					"type": "parallelNode",
					"data": map[string]any{"label": "Parallel", "name": "Parallel"},
				},
			},
			"edges": []any{},
		},
		"components": map[string]any{
			"Iteration:abc": map[string]any{
				"obj": map[string]any{
					"component_name": "Parallel",
					"params":         map[string]any{},
				},
				"downstream": []any{},
				"upstream":   []any{},
			},
		},
	}

	out := NormalizeForCanvas(in)
	comps, _ := out["components"].(map[string]any)
	parent, _ := comps["Iteration:abc"].(map[string]any)
	obj, _ := parent["obj"].(map[string]any)
	if obj["component_name"] != "Iteration" {
		t.Errorf("component_name = %v, want Iteration", obj["component_name"])
	}

	graph, _ := out["graph"].(map[string]any)
	nodes, _ := graph["nodes"].([]any)
	node, _ := nodes[0].(map[string]any)
	if node["type"] != "iterationNode" {
		t.Errorf("graph node type = %v, want iterationNode", node["type"])
	}
	data, _ := node["data"].(map[string]any)
	if data["label"] != "Iteration" {
		t.Errorf("graph node label = %v, want Iteration", data["label"])
	}
	if data["name"] != "Iteration" {
		t.Errorf("graph node name = %v, want Iteration", data["name"])
	}

	origNode := in["graph"].(map[string]any)["nodes"].([]any)[0].(map[string]any)
	if origNode["type"] != "parallelNode" {
		t.Errorf("input node type mutated to %v", origNode["type"])
	}
}

// TestNormalize_DoesNotMutateInput pins the documented
// "never mutates its input"  The original DSL map's
// graph.edges[*].sourceHandle / targetHandle, components
// entries, and components[*].obj.component_name must all be
// unchanged after NormalizeForCanvas returns.
func TestNormalize_DoesNotMutateInput(t *testing.T) {
	in := map[string]any{
		"graph": map[string]any{
			"nodes": []any{
				map[string]any{"id": "begin", "type": "beginNode"},
			},
			"edges": []any{
				map[string]any{
					"id":           "e1",
					"source":       "begin",
					"target":       "begin",
					"sourceHandle": "end", // inverted — to be rewritten
					"targetHandle": "start",
				},
			},
		},
		"components": map[string]any{
			"Iteration:abc": map[string]any{
				"obj": map[string]any{
					"component_name": "Iteration", // to be renamed to Parallel
					"params":         map[string]any{"items_ref": "x"},
				},
				"downstream": []any{"IterationItem:def"},
			},
			"IterationItem:def": map[string]any{
				"obj": map[string]any{
					"component_name": "IterationItem",
					"params":         map[string]any{},
				},
				"downstream": []any{"Body:1"},
			},
		},
	}

	// Snapshot the original before NormalizeForCanvas runs.
	origEdge := in["graph"].(map[string]any)["edges"].([]any)[0].(map[string]any)
	origSourceHandle := origEdge["sourceHandle"]
	origTargetHandle := origEdge["targetHandle"]

	origIterObj := in["components"].(map[string]any)["Iteration:abc"].(map[string]any)["obj"].(map[string]any)
	origIterName := origIterObj["component_name"]

	iterItemKey := "IterationItem:def"
	hadIterItem := false
	if _, ok := in["components"].(map[string]any)[iterItemKey]; ok {
		hadIterItem = true
	}

	// Run the normalizer.
	_ = NormalizeForRun(in)

	// (1) graph.edges[*].sourceHandle / targetHandle must NOT be
	// rewritten in the original input.
	if got := origEdge["sourceHandle"]; got != origSourceHandle {
		t.Errorf("input edge sourceHandle mutated: %v -> %v", origSourceHandle, got)
	}
	if got := origEdge["targetHandle"]; got != origTargetHandle {
		t.Errorf("input edge targetHandle mutated: %v -> %v", origTargetHandle, got)
	}

	// (2) components[*].obj.component_name must NOT be renamed
	// in the original input.
	if got := origIterObj["component_name"]; got != origIterName {
		t.Errorf("input components[Itr].obj.component_name mutated: %v -> %v", origIterName, got)
	}

	// (3) The legacy child component must still be present in
	// the original components map (fold deletes from the COPY).
	if !hadIterItem {
		t.Errorf("input was missing IterationItem:def before normalize — fixture bug")
	}
	if _, ok := in["components"].(map[string]any)[iterItemKey]; !ok {
		t.Errorf("input components[IterationItem:def] was deleted by fold — input was mutated")
	}
}

// TestNormalize_FixtureSmoke walks the on-disk testdata/ directory
// and runs every fixture through NormalizeForCanvas. The dsl_examples e2e
// suite enumerates the same fixture names; keeping the two lists in
// sync is the responsibility of internal/agent/canvas/dsl_examples_test.go
// — the comment in dsl_examples_test.go is the single source of truth.
func TestNormalize_FixtureSmoke(t *testing.T) {
	dir := fixturesDir(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("testdata/ not readable: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		name := e.Name()
		t.Run(name, func(t *testing.T) {
			raw := loadFixture(t, name)
			out := NormalizeForRun(raw)
			if out == nil {
				t.Fatalf("[%s] normalize returned nil", name)
			}
			// Must have either graph or components at minimum.
			_, hasGraph := out["graph"].(map[string]any)
			comps, hasComps := out["components"].(map[string]any)
			if !hasGraph && !hasComps {
				t.Errorf("[%s] normalize produced neither graph nor components", name)
			}
			// If components survived on the runtime-normalized view, no
			// Iteration / LoopItem / IterationItem may linger — those are folded.
			if hasComps {
				for id, raw := range comps {
					comp, _ := raw.(map[string]any)
					if comp == nil {
						continue
					}
					if obj, _ := comp["obj"].(map[string]any); obj != nil {
						switch obj["component_name"] {
						case "LoopItem", "IterationItem":
							t.Errorf("[%s] component %q still has legacy name %q", name, id, obj["component_name"])
						case "Iteration":
							t.Errorf("[%s] component %q still has pre-rename name %q", name, id, obj["component_name"])
						}
					}
				}
			}
		})
	}
}

// ----- helpers -----

func nodeIDs(t *testing.T, dsl map[string]any) []string {
	t.Helper()
	graph, _ := dsl["graph"].(map[string]any)
	if graph == nil {
		return nil
	}
	nodes, _ := graph["nodes"].([]any)
	ids := make([]string, 0, len(nodes))
	for _, n := range nodes {
		nm, _ := n.(map[string]any)
		if nm == nil {
			continue
		}
		if id, _ := nm["id"].(string); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func stringSliceAny(v []any) []string {
	out := make([]string, 0, len(v))
	for _, x := range v {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestDeepCopyDSL_ByteSliceSafe guards the contract of the deep copy used by
// DSL normalization: []byte values must be copied defensively rather than
// aliasing the caller's backing array. The local copy in normalize.go must
// route through common.DeepCopyMap (which copies []byte), not share it by
// reference, so a later mutation of the copy can never corrupt the caller's
// original input.
func TestDeepCopyDSL_ByteSliceSafe(t *testing.T) {
	src := []byte("secret-bytes")
	in := map[string]any{"raw": src}

	got := deepCopyDSL(in)
	bs, ok := got["raw"].([]byte)
	if !ok {
		t.Fatalf("[]byte value changed type: %T", got["raw"])
	}
	bs[0] = 'X'

	if src[0] != 's' {
		t.Fatal("deepCopyDSL shares the []byte backing array with the original input")
	}
}
