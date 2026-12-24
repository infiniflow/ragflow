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

// template_jinja_test.go — gonja-backed template tests.
//
// Three groups:
//
//   - ContainsJinjaSyntax: detection helpers (no gonja parse cost).
//   - ResolveTemplateJinja: gonja path directly. Verifies the
//     state-to-context flattening and basic Jinja2 syntax (filters,
//     ifs, comments).
//   - ResolveTemplateAuto: dispatcher. Verifies the fast path is
//     taken for the common case and gonja is taken when Jinja2
//     markers are present.

package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestContainsJinjaSyntax_PlainReference: pure {{ref}} form does
// NOT trigger the gonja fallback — the regex fast path handles
// it.
func TestContainsJinjaSyntax_PlainReference(t *testing.T) {
	cases := []string{
		"hello {{name}}",
		"{{a.b}}",
		"{{ cpn_0@content }}",
		"{{ cpn_0@content }} | literal pipe",
		"no refs at all",
		"",
	}
	for _, c := range cases {
		if ContainsJinjaSyntax(c) {
			t.Errorf("ContainsJinjaSyntax(%q) = true, want false", c)
		}
	}
}

// TestContainsJinjaSyntax_StatementBlock: {% if %} triggers
// the fallback.
func TestContainsJinjaSyntax_StatementBlock(t *testing.T) {
	cases := []string{
		"{% if x %}yes{% endif %}",
		"before {% for i in list %}body{% endfor %} after",
	}
	for _, c := range cases {
		if !ContainsJinjaSyntax(c) {
			t.Errorf("ContainsJinjaSyntax(%q) = false, want true", c)
		}
	}
}

// TestContainsJinjaSyntax_Comment: {# comment #} triggers the
// fallback.
func TestContainsJinjaSyntax_Comment(t *testing.T) {
	if !ContainsJinjaSyntax("hello {# inline #} world") {
		t.Errorf("comment not detected as Jinja2 syntax")
	}
}

// TestContainsJinjaSyntax_FilterPipe: {{ x | upper }} triggers
// the fallback.
func TestContainsJinjaSyntax_FilterPipe(t *testing.T) {
	cases := []string{
		"{{ name | upper }}",
		"{{ x | filter('arg') }}",
	}
	for _, c := range cases {
		if !ContainsJinjaSyntax(c) {
			t.Errorf("filter pipe not detected in %q", c)
		}
	}
}

// TestResolveTemplateJinja_TopLevelVar: a top-level variable
// resolves from the state.
func TestResolveTemplateJinja_TopLevelVar(t *testing.T) {
	state := NewCanvasState("r1", "t1")
	state.SetVar("begin_0", "content", "hello from begin")
	out, err := ResolveTemplateJinja("{{ begin_0.content }}", state)
	if err != nil {
		t.Fatalf("ResolveTemplateJinja: %v", err)
	}
	if out != "hello from begin" {
		t.Errorf("output = %q, want \"hello from begin\"", out)
	}
}

// TestResolveTemplateJinja_NestedMap: nested maps are walked
// via gonja's standard dot syntax (no flatten needed).
func TestResolveTemplateJinja_NestedMap(t *testing.T) {
	state := NewCanvasState("r1", "t1")
	state.SetVar("agent_0", "user", map[string]any{
		"name": "alice",
		"role": "admin",
	})
	out, err := ResolveTemplateJinja("{{ agent_0.user.name }} / {{ agent_0.user.role }}", state)
	if err != nil {
		t.Fatalf("ResolveTemplateJinja: %v", err)
	}
	if out != "alice / admin" {
		t.Errorf("output = %q, want \"alice / admin\"", out)
	}
}

// TestResolveTemplateJinja_Filter: Jinja2 filters are honoured
// (verifies the gonja path is actually engaged).
func TestResolveTemplateJinja_Filter(t *testing.T) {
	state := NewCanvasState("r1", "t1")
	state.SetVar("begin_0", "content", "hello")
	out, err := ResolveTemplateJinja("{{ begin_0.content | upper }}", state)
	if err != nil {
		t.Fatalf("ResolveTemplateJinja: %v", err)
	}
	if out != "HELLO" {
		t.Errorf("output = %q, want \"HELLO\" (upper filter)", out)
	}
}

// TestResolveTemplateJinja_IfStatement: an if/else conditional
// works under gonja.
func TestResolveTemplateJinja_IfStatement(t *testing.T) {
	state := NewCanvasState("r1", "t1")
	state.SetVar("begin_0", "flag", true)
	out, err := ResolveTemplateJinja(`{% if begin_0.flag %}yes{% else %}no{% endif %}`, state)
	if err != nil {
		t.Fatalf("ResolveTemplateJinja: %v", err)
	}
	if out != "yes" {
		t.Errorf("output = %q, want \"yes\"", out)
	}
}

// TestResolveTemplateJinja_NilState: a nil state surfaces a
// clear error (gonja would panic on a nil map).
func TestResolveTemplateJinja_NilState(t *testing.T) {
	_, err := ResolveTemplateJinja("{{ x }}", nil)
	if err == nil {
		t.Fatal("expected error for nil state")
	}
	if !strings.Contains(err.Error(), "nil canvas state") {
		t.Errorf("error = %v, want 'nil canvas state'", err)
	}
}

// TestResolveTemplateAuto_PlainReferenceFallsToFastPath: a
// template without Jinja2 markers must resolve via the regex
// fast path. We assert this indirectly: the result matches what
// the legacy ResolveTemplate returns.
func TestResolveTemplateAuto_PlainReferenceFallsToFastPath(t *testing.T) {
	state := NewCanvasState("r1", "t1")
	state.SetVar("begin_0", "content", "fast path")
	got, err := ResolveTemplateAuto("{{begin_0@content}}", state)
	if err != nil {
		t.Fatalf("ResolveTemplateAuto: %v", err)
	}
	want, _ := ResolveTemplate("{{begin_0@content}}", state)
	if got != want {
		t.Errorf("ResolveTemplateAuto (plain) = %q, ResolveTemplate = %q", got, want)
	}
}

// TestResolveTemplateAuto_FilterFallsToGonja: a template with a
// filter pipe must resolve via gonja (regex fast path can't
// handle filters).
func TestResolveTemplateAuto_FilterFallsToGonja(t *testing.T) {
	state := NewCanvasState("r1", "t1")
	state.SetVar("begin_0", "content", "auto")
	got, err := ResolveTemplateAuto("{{ begin_0.content | upper }}", state)
	if err != nil {
		t.Fatalf("ResolveTemplateAuto: %v", err)
	}
	if got != "AUTO" {
		t.Errorf("output = %q, want \"AUTO\" (filter applied via gonja path)", got)
	}
}

func TestResolveTemplateAutoResolvesSysAndEnvNamespaces(t *testing.T) {
	state := NewCanvasState("r1", "t1")
	state.MergeNamespaces(
		map[string]any{"query": "rag"},
		map[string]any{"max_tokens": 32},
		nil,
	)

	got, err := ResolveTemplateAuto("{{sys.query}} | literal pipe", state)
	if err != nil {
		t.Fatalf("ResolveTemplateAuto with literal pipe: %v", err)
	}
	if want := "rag | literal pipe"; got != want {
		t.Fatalf("ResolveTemplateAuto with literal pipe = %q, want %q", got, want)
	}

	got, err = ResolveTemplateAuto("{{ sys.query | upper }} / {{ env.max_tokens }}", state)
	if err != nil {
		t.Fatalf("ResolveTemplateAuto with Jinja filter: %v", err)
	}
	if want := "RAG / 32"; got != want {
		t.Fatalf("ResolveTemplateAuto with Jinja filter = %q, want %q", got, want)
	}
}

func TestResolveTemplateAutoIterationAliases(t *testing.T) {
	state := NewCanvasState("r1", "t1")
	state.SetGlobal("__item__", "rail")
	state.SetGlobal("__index__", 0)
	state.SetGlobal("unrelated", "private")

	for _, tc := range []struct{ template, want string }{
		{"route-{{item}}-{{index}}{# label #}", "route-rail-0"},
		{"route-{{ item | upper }}-{{ index }}", "route-RAIL-0"},
		{"{{ unrelated }}{{ __item__ }}{{ __index__ }}{# internal keys #}", ""},
	} {
		got, err := ResolveTemplateAuto(tc.template, state)
		if err != nil {
			t.Fatalf("ResolveTemplateAuto(%q): %v", tc.template, err)
		}
		if got != tc.want {
			t.Errorf("ResolveTemplateAuto(%q) = %q, want %q", tc.template, got, tc.want)
		}
	}
}

func TestResolveTemplateAutoIterationAliasScope(t *testing.T) {
	state := NewCanvasState("r1", "t1")
	state.SetVar("item", "content", "source")
	state.SetVar("index", "content", "position")

	got, err := ResolveTemplateAuto("{{ item.content | upper }}-{{ index.content }}", state)
	if err != nil || got != "SOURCE-position" {
		t.Fatalf("outside iteration: got %q, err %v", got, err)
	}

	state.SetGlobal("__item__", "bus")
	state.SetGlobal("__index__", 1)
	got, err = ResolveTemplateAuto("{{ item | upper }}-{{ index }}", state)
	if err != nil || got != "BUS-1" {
		t.Fatalf("inside iteration: got %q, err %v", got, err)
	}
}

// TestResolveTemplateAuto_NoFileAccess: canvas templates are written by
// ordinary users, so no statement or filter may read the server's files.
func TestResolveTemplateAuto_NoFileAccess(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(file, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// fileset resolves its pattern against the working directory.
	relDir, err := filepath.Rel(wd, dir)
	if err != nil {
		t.Fatal(err)
	}
	state := NewCanvasState("run-1", "task-1")
	state.SetVar("cpn_0", "path", file)

	for _, tpl := range []string{
		`{% include "` + file + `" %}`,
		`{% include cpn_0.path %}`,
		`{% extends "` + file + `" %}`,
		`{% import "` + file + `" as m %}`,
		`{% import cpn_0.path as m %}`,
		`{% from "` + file + `" import m %}`,
		`{{ "` + file + `" | file }}`,
		`{{ cpn_0.path | file }}`,
		`{{ "` + relDir + `/*" | fileset }}`,
		`{% filter file %}` + file + `{% endfilter %}`,
	} {
		got, err := ResolveTemplateAuto(tpl, state)
		if err == nil {
			t.Errorf("ResolveTemplateAuto(%q): got %q, want an error", tpl, got)
		}
		if strings.Contains(got, "SECRET") || strings.Contains(got, "secret.txt") {
			t.Errorf("ResolveTemplateAuto(%q) read the filesystem: %q", tpl, got)
		}
	}

	// map reports a missing filter in its output rather than as an error.
	if got, _ := ResolveTemplateAuto(`{{ ["`+file+`"] | map("file") | join }}`, state); strings.Contains(got, "SECRET") {
		t.Errorf("map(\"file\") read the filesystem: %q", got)
	}

	got, err := ResolveTemplateAuto(`{% include "`+file+`" ignore missing %}ok`, state)
	if err != nil || got != "ok" {
		t.Errorf("include ignore missing: got %q, err %v, want \"ok\"", got, err)
	}
}

// TestFlattenMap_ShallowNesting: nested maps flatten to dotted
// keys; scalars pass through. Slices are passed through as-is
// (compared with reflect.DeepEqual because []any is not
// comparable with ==).
func TestFlattenMap_ShallowNesting(t *testing.T) {
	in := map[string]any{
		"a": "x",
		"b": map[string]any{
			"c": "y",
			"d": map[string]any{
				"e": 1,
			},
		},
		"f": []any{1, 2, 3},
	}
	out := flattenMap(in)
	if got := out["a"]; got != "x" {
		t.Errorf("out[a] = %v, want \"x\"", got)
	}
	if got := out["b.c"]; got != "y" {
		t.Errorf("out[b.c] = %v, want \"y\"", got)
	}
	if got := out["b.d.e"]; got != 1 {
		t.Errorf("out[b.d.e] = %v, want 1", got)
	}
	// f: slice — use reflect.DeepEqual to avoid the
	// "comparing uncomparable type" panic.
	if !reflect.DeepEqual(out["f"], []any{1, 2, 3}) {
		t.Errorf("out[f] = %v, want [1 2 3]", out["f"])
	}
}

// TestResolveTemplateJinja_JSONNumber: tools that keep exact numbers return
// json.Number, which gonja would treat as a string.
func TestResolveTemplateJinja_JSONNumber(t *testing.T) {
	state := NewCanvasState("r1", "t1")
	row := map[string]any{
		"id": json.Number("9007199254740993"), "amount": json.Number("0.25"), "qty": json.Number("3"), "zero": json.Number("0"),
	}
	state.SetVar("sql_0", "json", []any{[]any{row}})
	state.SetVar("sql_0", "rows", []map[string]any{row})

	for template, want := range map[string]string{
		"{% for r in sql_0.json[0] %}{{ r.amount * 2 }}{% endfor %}":                            "0.5",
		"{% for r in sql_0.rows %}{{ r.qty * 2 }}{% endfor %}":                                  "6",
		"{% for r in sql_0.json[0] %}{{ r.qty + 1 }}{% endfor %}":                               "4",
		"{% for r in sql_0.json[0] %}{% if r.zero %}yes{% else %}no{% endif %}{% endfor %}":     "no",
		"{% for r in sql_0.json[0] %}{% if r.qty == 3 %}yes{% else %}no{% endif %}{% endfor %}": "yes",
		"{% for r in sql_0.json[0] %}{{ r.id }}{% endfor %}":                                    "9007199254740993",
	} {
		got, err := ResolveTemplateJinja(template, state)
		if err != nil {
			t.Errorf("ResolveTemplateJinja(%q): %v", template, err)
		} else if got != want {
			t.Errorf("ResolveTemplateJinja(%q) = %q, want %q", template, got, want)
		}
	}
	if _, ok := row["amount"].(json.Number); !ok {
		t.Errorf("state value changed to %T, want json.Number", row["amount"])
	}
}
