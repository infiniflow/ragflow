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

// memory_facts_test.go — fact-level behaviour of the memory feature: the type
// filter that separates extracted facts from raw conversations, the temporal
// validity predicate over valid_at/invalid_at, and the ingest-time dedupe that
// keeps one statement from being stored twice.

package service

import (
	"strings"
	"testing"
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/ingestion/component/knowledge_compiler/structure"
)

// TestMemoryNotesNarrowingDropsTheOtherShapes pins that a narrowed selection
// reaches the prompt: selecting semantic must not leave the procedure
// instructions in it, or the model would still produce procedures.
func TestMemoryNotesNarrowingDropsTheOtherShapes(t *testing.T) {
	template, err := builtinMemoryTemplate("memory_notes")
	if err != nil {
		t.Fatalf("builtinMemoryTemplate: %v", err)
	}
	cfg := map[string]any(template.Config)
	full, _ := structure.HypergraphPrompts(cfg, "English")
	for _, shape := range []string{"semantic", "episodic", "procedure"} {
		if !strings.Contains(full, "- type: "+shape) {
			t.Fatalf("full memory_notes prompt is missing the %s shape", shape)
		}
	}

	semanticOnly, err := structure.FilterConfigFields(cfg, []string{"semantic"}, nil)
	if err != nil {
		t.Fatalf("FilterConfigFields: %v", err)
	}
	prompt, _ := structure.HypergraphPrompts(semanticOnly, "English")
	if !strings.Contains(prompt, "- type: semantic") {
		t.Fatalf("narrowed prompt lost the semantic shape:\n%s", prompt)
	}
	for _, shape := range []string{"episodic", "procedure"} {
		if strings.Contains(prompt, "- type: "+shape) {
			t.Fatalf("narrowed prompt still asks for %s:\n%s", shape, prompt)
		}
	}
	for _, key := range []string{"- steps (list", "- goal (str", "- preconditions (list", "- tools (list"} {
		if strings.Contains(prompt, key) {
			t.Fatalf("narrowed prompt still asks for %q:\n%s", key, prompt)
		}
	}
}

func TestMemoryMessageTypesValidatesNames(t *testing.T) {
	tests := []struct {
		name    string
		value   interface{}
		want    string
		wantErr bool
	}{
		{name: "absent selects nothing", value: nil, want: ""},
		{name: "single type", value: []string{"semantic"}, want: "semantic"},
		{name: "list keeps canonical order", value: []string{"procedural", "semantic"}, want: "procedural,semantic"},
		{name: "raw allowed", value: []string{"raw", "episodic"}, want: "raw,episodic"},
		{name: "case and spaces normalised", value: []string{" Semantic "}, want: "semantic"},
		{name: "duplicates collapse", value: []string{"semantic", "semantic"}, want: "semantic"},
		{name: "pipeline id stays alone", value: []string{"memory_facts"}, want: "memory_facts"},
		{name: "notes expands to its shapes", value: []string{"memory_notes"}, want: "semantic,episodic,procedural"},
		{name: "notes does not repeat a named shape", value: []string{"memory_notes", "semantic"}, want: "semantic,episodic,procedural"},
		{name: "unknown rejected", value: []string{"semantic", "working"}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := memoryMessageTypes(test.value)
			if test.wantErr {
				if err == nil {
					t.Fatalf("memoryMessageTypes(%v) error = nil, want error", test.value)
				}
				return
			}
			if err != nil {
				t.Fatalf("memoryMessageTypes(%v) error = %v", test.value, err)
			}
			if strings.Join(got, ",") != test.want {
				t.Fatalf("memoryMessageTypes(%v) = %v, want %q", test.value, got, test.want)
			}
		})
	}
}

func TestFactOnlyMessageTypesExcludesRaw(t *testing.T) {
	got := strings.Join(FactOnlyMessageTypes(), ",")
	if strings.Contains(got, "raw") {
		t.Fatalf("FactOnlyMessageTypes() = %q, must not include raw", got)
	}
	// Rows carry the shape they were extracted as, so the derived set is the
	// three shapes plus the fact graph and the observations they became.
	for _, want := range []string{"semantic", "episodic", "procedural", "memory_facts"} {
		if !strings.Contains(got, want) {
			t.Fatalf("FactOnlyMessageTypes() = %q, missing %q", got, want)
		}
	}
}

// TestFactMessageTypesFollowTheConfiguredPipelines pins the type filter: a
// facts-only memory searches only fact rows, a notes memory only its shapes, and
// both always see the observations consolidation wrote from them.
func TestFactMessageTypesFollowTheConfiguredPipelines(t *testing.T) {
	facts := strings.Join(factMessageTypesFor(int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts)), ",")
	if facts != "memory_facts,observation" {
		t.Fatalf("facts-only filter = %q", facts)
	}
	notes := strings.Join(factMessageTypesFor(int64(dao.MemoryTypeRaw|dao.MemoryTypeNotes)), ",")
	if notes != "semantic,episodic,procedural,observation" {
		t.Fatalf("notes filter = %q", notes)
	}
	both := strings.Join(factMessageTypesFor(int64(dao.MemoryTypeFacts|dao.MemoryTypeNotes)), ",")
	if both != "memory_facts,semantic,episodic,procedural,observation" {
		t.Fatalf("combined filter = %q", both)
	}
	// A memory whose rows predate its current selection keeps them reachable.
	if got := strings.Join(factMessageTypesFor(int64(dao.MemoryTypeRaw)), ","); got != strings.Join(FactOnlyMessageTypes(), ",") {
		t.Fatalf("unconfigured filter = %q", got)
	}
}

// TestDefaultMemoryTypesSelectsNotes pins the default pipeline: a memory created
// without an explicit selection runs memory_notes only. memory_facts costs a
// second extraction pass and must be opted into.
func TestDefaultMemoryTypesSelectsNotes(t *testing.T) {
	got := strings.Join(DefaultMemoryTypes(), ",")
	if want := "memory_notes"; got != want {
		t.Fatalf("DefaultMemoryTypes() = %q, want %q", got, want)
	}
}

// TestUpdateMemoryTypeRerendersSystemPrompt pins that switching the pipeline
// selection re-renders the stored prompt unless the request supplies one.
func TestUpdateMemoryTypeRerendersSystemPrompt(t *testing.T) {
	assembler := PromptAssembler{}
	if got := assembler.AssembleSystemPrompt([]string{"memory_facts"}); !strings.Contains(got, "fact_type") && !strings.Contains(got, "polarity") {
		t.Fatalf("memory_facts prompt = %q, want the fact graph rules", got)
	}
	notes := strings.Join(resolveMemoryCompileKinds([]string{"memory_notes"}), ",")
	if notes != "memory_notes" {
		t.Fatalf("resolveMemoryCompileKinds([memory_notes]) = %q", notes)
	}
	if got := strings.Join(resolveMemoryCompileKinds([]string{"raw"}), ","); got != "" {
		t.Fatalf("resolveMemoryCompileKinds([raw]) = %q, want no pipeline", got)
	}
}

// TestMemoryValidityFilterAsOf pins the "true at this instant" reading: a fact
// with no invalid_at stays true, an ended fact stops being true at its
// invalid_at, and a fact that has not become true yet is not visible.
func TestMemoryValidityFilterAsOf(t *testing.T) {
	asOf := time.Date(2026, 3, 1, 0, 0, 0, 0, time.Local)
	filter, err := parseMemoryValidityFilter(map[string]interface{}{"as_of": "2026-03-01 00:00:00"})
	if err != nil {
		t.Fatalf("parseMemoryValidityFilter() error = %v", err)
	}
	if !filter.active() {
		t.Fatal("as_of must activate the predicate")
	}
	tests := []struct {
		name string
		row  map[string]interface{}
		want bool
	}{
		{name: "open ended fact is visible", row: map[string]interface{}{"valid_at": "2026-01-01 00:00:00"}, want: true},
		{name: "fact ending after as_of is visible", row: map[string]interface{}{"valid_at": "2026-01-01 00:00:00", "invalid_at": "2026-06-01 00:00:00"}, want: true},
		{name: "fact ended before as_of is hidden", row: map[string]interface{}{"valid_at": "2026-01-01 00:00:00", "invalid_at": "2026-02-01 00:00:00"}, want: false},
		{name: "future fact is hidden", row: map[string]interface{}{"valid_at": "2026-09-01 00:00:00"}, want: false},
		{name: "timeless fact stays visible", row: map[string]interface{}{}, want: true},
		{name: "unparseable bound does not hide the row", row: map[string]interface{}{"valid_at": "not a date"}, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := filter.matches(test.row); got != test.want {
				t.Fatalf("matches(%v) = %v, want %v", test.row, got, test.want)
			}
		})
	}
	if !filter.hasAsOf || !filter.asOf.Equal(asOf) {
		t.Fatalf("as_of parsed to %v, want %v", filter.asOf, asOf)
	}
}

// TestMemoryValidityFilterWindow pins valid_at_from/to as a window over when a
// fact became true, with an upper bound excluding timeless facts.
func TestMemoryValidityFilterWindow(t *testing.T) {
	filter, err := parseMemoryValidityFilter(map[string]interface{}{
		"valid_at_from": "2026-01-01 00:00:00",
		"valid_at_to":   "2026-12-31 23:59:59",
	})
	if err != nil {
		t.Fatalf("parseMemoryValidityFilter() error = %v", err)
	}
	tests := []struct {
		name string
		row  map[string]interface{}
		want bool
	}{
		{name: "inside the window", row: map[string]interface{}{"valid_at": "2026-05-05 00:00:00"}, want: true},
		{name: "before the window", row: map[string]interface{}{"valid_at": "2025-12-31 00:00:00"}, want: false},
		{name: "after the window", row: map[string]interface{}{"valid_at": "2027-01-01 00:00:00"}, want: false},
		{name: "timeless fact excluded by the upper bound", row: map[string]interface{}{}, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := filter.matches(test.row); got != test.want {
				t.Fatalf("matches(%v) = %v, want %v", test.row, got, test.want)
			}
		})
	}
}

func TestMemoryValidityFilterRejectsBadTimestamp(t *testing.T) {
	if _, err := parseMemoryValidityFilter(map[string]interface{}{"as_of": "yesterday"}); err == nil {
		t.Fatal("parseMemoryValidityFilter() error = nil, want error")
	}
	// RFC3339 is accepted alongside the stored layout.
	if _, err := parseMemoryValidityFilter(map[string]interface{}{"as_of": "2026-03-01T10:00:00Z"}); err != nil {
		t.Fatalf("RFC3339 as_of rejected: %v", err)
	}
}

func TestDedupeExtractedFacts(t *testing.T) {
	items := []extractedMemory{
		{MessageType: "semantic", Content: "The capital of France is Paris."},
		{MessageType: "semantic", Content: "  the capital of france is paris.  "},
		{MessageType: "episodic", Content: "The capital of France is Paris."},
		{MessageType: "semantic", Content: "   "},
		{MessageType: "semantic", Content: "x"},
	}
	got := dedupeExtractedFacts(items)
	if len(got) != 2 {
		t.Fatalf("dedupeExtractedFacts() kept %d items, want 2: %+v", len(got), got)
	}
	if got[0].Content != "The capital of France is Paris." {
		t.Errorf("content not trimmed/preserved: %q", got[0].Content)
	}
	if got[1].MessageType != "episodic" {
		t.Errorf("type-specific repeat must survive: %+v", got[1])
	}
}

func TestFactKeyIsStableAcrossSpelling(t *testing.T) {
	// Ingest only drops rows that are byte-identical after normalisation; the
	// semantic duplicate of a stored fact is consolidation's job, so the key
	// must not be so loose that ingest loses a restatement.
	first := factKey("semantic", " water   boils at 100c. ")
	second := factKey("semantic", "Water boils at 100C.")
	if first != second {
		t.Fatalf("factKey() must normalise whitespace and case: %q vs %q", first, second)
	}
	if first == factKey("episodic", "Water boils at 100C.") {
		t.Fatal("factKey() must keep the row type in the identity")
	}
}

// TestMemoryFactRowKeepsTheHindsightShape pins the fact row against the write pipeline it
// is modelled on: the searchable text is "what | when | where | who | why" plus the entity
// names (hindsight stores the same shape in its `text` column and builds both the embedding
// and the lexical index from it), fact_type is the merge axis, entities feed the entity
// network, and the evidence quote stays in meta.
func TestMemoryFactRowKeepsTheHindsightShape(t *testing.T) {
	item, ok := memoryFactRow(map[string]any{
		"type":           "fact",
		"name":           "Alice Zhang leads the infrastructure team at Acme since March 2026",
		"description":    "\"I've been running infra at Acme since March\"",
		"when":           "since March 2026",
		"where":          "N/A",
		"who":            "Alice Zhang",
		"why":            "N/A",
		"fact_kind":      "conversation",
		"fact_type":      "World",
		"occurred_start": "",
		"occurred_end":   "",
		"entities":       []any{"infrastructure", "Alice Zhang", "Acme"},
	})
	if !ok {
		t.Fatal("a fact row was dropped")
	}
	if item.MessageType != "memory_facts" {
		t.Fatalf("fact row = %+v", item)
	}
	want := "Alice Zhang leads the infrastructure team at Acme since March 2026" +
		" | since March 2026 | Alice Zhang [Acme, Alice Zhang, infrastructure]"
	if item.Content != want {
		t.Fatalf("fact content = %q, want %q", item.Content, want)
	}
	if item.ValidAt != "" {
		t.Fatalf("a conversation fact has no occurred dates, got valid_at %q", item.ValidAt)
	}
	if item.Meta.FactType != "world" {
		t.Fatalf("fact classification = %+v", item.Meta)
	}
	if item.Meta.Evidence == "" {
		t.Fatalf("the evidence quote was dropped: %+v", item.Meta)
	}
	if len(item.Meta.Entities) != 3 {
		t.Fatalf("fact entities = %v", item.Meta.Entities)
	}
	encoded := encodeMemoryRowMeta(item.Meta)
	for _, retired := range []string{"fact_kind", "\"when\"", "\"where\"", "\"who\"", "\"why\"", "occurred_end"} {
		if strings.Contains(encoded, retired) {
			t.Fatalf("meta kept the retired key %s: %s", retired, encoded)
		}
	}
}

// TestMemoryFactTextIsDeterministicAndSkipsEmptyFacets pins the rendered text: the same
// fact must produce the same string on every run (the embedding is derived from it), and
// empty / "N/A" facets must not become tokens.
func TestMemoryFactTextIsDeterministicAndSkipsEmptyFacets(t *testing.T) {
	payload := map[string]any{
		"name":     "Alice moved to Berlin",
		"when":     "2026-03-01",
		"where":    "Berlin",
		"who":      "Alice",
		"why":      "a new role",
		"entities": []any{"Alice", "Berlin", "alice"},
	}
	first := memoryFactText("Alice moved to Berlin", payload, anyStringList(payload["entities"]))
	second := memoryFactText("Alice moved to Berlin", payload, anyStringList(payload["entities"]))
	if first != second {
		t.Fatalf("fact text is not deterministic: %q vs %q", first, second)
	}
	if want := "Alice moved to Berlin | 2026-03-01 | Berlin | Alice | a new role [Alice, Berlin]"; first != want {
		t.Fatalf("fact text = %q, want %q", first, want)
	}
	bare := memoryFactText("nothing else", map[string]any{"where": "N/A", "why": "-"}, nil)
	if bare != "nothing else" {
		t.Fatalf("empty facets leaked into the text: %q", bare)
	}
}

func TestMemoryFactRowKeepsTheEventSpan(t *testing.T) {
	item, ok := memoryFactRow(map[string]any{
		"name":           "Alice visited Paris in February 2026",
		"fact_kind":      "event",
		"fact_type":      "world",
		"occurred_start": "2026-02-01T00:00:00",
		"occurred_end":   "2026-02-28T23:59:59",
	})
	if !ok {
		t.Fatal("an event fact was dropped")
	}
	if item.ValidAt != "2026-02-01T00:00:00" {
		t.Fatalf("valid_at = %q, want the occurred_start", item.ValidAt)
	}
	// The occurrence window ends the row's validity, so it lands in the column the
	// engines range-filter on instead of a meta key nothing queries.
	if item.InvalidAt != "2026-02-28T23:59:59" {
		t.Fatalf("invalid_at = %q, want the occurred_end", item.InvalidAt)
	}
	if _, ok := memoryFactRow(map[string]any{"description": "evidence only"}); ok {
		t.Fatal("a row without a statement must not become a fact")
	}
}

// TestMergeGroupKeyFollowsTheDeclaredAxes pins the derived merge partition: who the
// knowledge is about (fact_type) times whether it is a set of steps (message_type). An
// event is a statement with an occurrence window, not a partition of its own.
func TestMergeGroupKeyFollowsTheDeclaredAxes(t *testing.T) {
	tests := []struct {
		messageType, factType string
		want                  string
	}{
		{"memory_facts", "world", "world:statement"},
		{"memory_facts", "assistant", "assistant:statement"},
		{"semantic", "", "world:statement"},
		{"episodic", "", "world:statement"},
		{"procedural", "", "world:procedure"},
		// An unknown classification must not silently open a new partition.
		{"memory_facts", "other", "world:statement"},
		{"memory_facts", "WORLD", "world:statement"},
	}
	for _, tc := range tests {
		if got := mergeGroupKey(tc.messageType, tc.factType); got != tc.want {
			t.Errorf("mergeGroupKey(%q, %q) = %q, want %q", tc.messageType, tc.factType, got, tc.want)
		}
	}
}

// TestMemoryProcedureRowRendersTheSteps pins the notes pipeline: a procedure row keeps its
// label, the prose that carries the steps, and the structured prerequisites.
func TestMemoryProcedureRowRendersTheSteps(t *testing.T) {
	item, ok := memoryRow(map[string]any{
		"type":          "procedure",
		"name":          "Cut a release",
		"description":   "Branch from main, tag, push the tag.",
		"goal":          "ship a version",
		"steps":         []any{"branch", "tag", "push"},
		"preconditions": []any{"green CI"},
		"tools":         []any{"git"},
	}, "memory_notes")
	if !ok {
		t.Fatal("a procedure row was dropped")
	}
	if item.MessageType != "procedural" {
		t.Fatalf("procedure row = %+v", item)
	}
	for _, want := range []string{"Cut a release", "Branch from main", "goal: ship a version",
		"steps: branch -> tag -> push", "preconditions: green CI", "tools: git"} {
		if !strings.Contains(item.Content, want) {
			t.Fatalf("procedure content missing %q:\n%s", want, item.Content)
		}
	}
	if _, ok := memoryRow(map[string]any{"type": "relation", "name": "x"}, "memory_notes"); ok {
		t.Fatal("a relation row is not a memory item")
	}
	if _, ok := memoryRow(map[string]any{"type": "procedure"}, "memory_notes"); ok {
		t.Fatal("a procedure without text must not become a row")
	}
}

// TestMemoryNoteRowKeepsTheShape pins the three shapes memory_notes emits: the
// row keeps the shape it was extracted as, so a filter on semantic never returns
// an event.
func TestMemoryNoteRowKeepsTheShape(t *testing.T) {
	tests := []struct {
		name        string
		payload     map[string]any
		wantType    string
		wantValid   string
		wantInvalid string
	}{
		{
			name: "semantic keeps its window",
			payload: map[string]any{
				"type": "semantic", "name": "Wang Wei is a data engineer based in Chengdu.",
				"valid_at": "2026-11-30 10:00:00",
			},
			wantType: "semantic", wantValid: "2026-11-30 10:00:00",
		},
		{
			name: "episodic keeps its window",
			payload: map[string]any{
				"type": "episodic", "name": "On 2026-11-29 the user passed the CKA exam.",
				"valid_at": "2026-11-29 00:00:00", "invalid_at": "2026-11-29 00:00:00",
			},
			wantType:  "episodic",
			wantValid: "2026-11-29 00:00:00", wantInvalid: "2026-11-29 00:00:00",
		},
		{
			name: "unknown shape stays a procedure",
			payload: map[string]any{
				"name": "Cut a release", "description": "Run the script.",
			},
			wantType: "procedural",
		},
	}
	for _, tc := range tests {
		item, ok := memoryRow(tc.payload, "memory_notes")
		if !ok {
			t.Fatalf("%s: row dropped", tc.name)
		}
		if item.MessageType != tc.wantType ||
			item.ValidAt != tc.wantValid || item.InvalidAt != tc.wantInvalid {
			t.Fatalf("%s: row = %+v", tc.name, item)
		}
	}
}

// TestMemoryNoteSections pins the narrowing: the selection decides which shapes
// the compiler is asked to produce, and memory_notes means all of them.
func TestMemoryNoteSections(t *testing.T) {
	tests := []struct {
		types []string
		want  string
	}{
		{nil, ""},
		{[]string{"raw"}, ""},
		{[]string{"memory_notes"}, ""},
		{[]string{"memory_notes", "semantic"}, ""},
		{[]string{"raw", "semantic"}, "semantic"},
		{[]string{"raw", "procedural"}, "procedure"},
		{[]string{"raw", "episodic", "semantic"}, "semantic,episodic"},
		{[]string{"raw", "semantic", "episodic", "procedural"}, "semantic,episodic,procedure"},
		{[]string{"raw", "memory_facts"}, ""},
	}
	for _, tc := range tests {
		if got := strings.Join(memoryNoteSections(tc.types), ","); got != tc.want {
			t.Errorf("memoryNoteSections(%v) = %q, want %q", tc.types, got, tc.want)
		}
	}
}

// TestMemoryShapeWanted pins the read-side guard: a row of a shape the memory did
// not select is dropped even if the model produced it.
func TestMemoryShapeWanted(t *testing.T) {
	tests := []struct {
		kind        string
		sections    []string
		messageType string
		want        bool
	}{
		{"memory_notes", nil, "procedural", true},
		{"memory_notes", []string{"semantic"}, "semantic", true},
		{"memory_notes", []string{"semantic"}, "episodic", false},
		{"memory_notes", []string{"semantic"}, "procedural", false},
		{"memory_notes", []string{"procedure"}, "procedural", true},
		{"memory_notes", []string{"episodic", "procedure"}, "procedural", true},
		{"memory_facts", []string{"semantic"}, "memory_facts", true},
	}
	for _, tc := range tests {
		if got := memoryShapeWanted(tc.kind, tc.sections, tc.messageType); got != tc.want {
			t.Errorf("memoryShapeWanted(%q, %v, %q) = %v, want %v",
				tc.kind, tc.sections, tc.messageType, got, tc.want)
		}
	}
}

func TestFactTypesOf(t *testing.T) {
	got := factTypesOf([]extractedMemory{
		{MessageType: "semantic"},
		{MessageType: "SEMANTIC"},
		{MessageType: "episodic"},
		{MessageType: ""},
	})
	if strings.Join(got, ",") != "semantic,episodic" {
		t.Fatalf("factTypesOf() = %v, want [semantic episodic]", got)
	}
}
