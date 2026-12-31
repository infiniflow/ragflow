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
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/component/knowledge_compiler/structure"
	"ragflow/internal/server/config"
)

// TestMemoryMessageTypesValidatesNames pins the accepted filter names: the two
// stored pipelines plus the rows consolidation and topic tracking derived from
// them. The retired semantic/episodic/procedural shapes are rejected.
func TestMemoryMessageTypesValidatesNames(t *testing.T) {
	tests := []struct {
		name    string
		value   interface{}
		want    string
		wantErr bool
	}{
		{name: "absent selects nothing", value: nil, want: ""},
		{name: "empty slice selects nothing", value: []string{}, want: ""},
		{name: "single type", value: []string{"raw"}, want: "raw"},
		{name: "keeps the caller order", value: []string{"memory_facts", "raw"}, want: "memory_facts,raw"},
		{name: "pipeline id stays alone", value: []string{"memory_facts"}, want: "memory_facts"},
		{name: "derived rows are selectable", value: []string{"observation", "memory_topics", "memory_transcript", "entity", "link"}, want: "observation,memory_topics,memory_transcript,entity,link"},
		{name: "query string supports comma separation", value: "raw, memory_facts", want: "raw,memory_facts"},
		{name: "query string empty is omitted", value: " , ", want: ""},
		{name: "duplicates collapse", value: []string{"raw", "raw"}, want: "raw"},
		{name: "uppercase rejected", value: []string{"MEMORY_FACTS"}, wantErr: true},
		{name: "mixed case and spaces rejected in slice", value: []string{" Memory_Facts "}, wantErr: true},
		{name: "embedded comma rejected in slice", value: []string{"memory_facts,raw"}, wantErr: true},
		{name: "empty item rejected in slice", value: []string{""}, wantErr: true},
		{name: "uppercase rejected in query string", value: "Memory_Facts", wantErr: true},
		{name: "non-string rejected in slice", value: []interface{}{123}, wantErr: true},
		{name: "retired shape rejected", value: []string{"semantic"}, wantErr: true},
		{name: "unknown rejected", value: []string{"raw", "working"}, wantErr: true},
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
	// The derived set is the fact graph plus the observations it became.
	for _, want := range []string{"memory_facts", "observation"} {
		if !strings.Contains(got, want) {
			t.Fatalf("FactOnlyMessageTypes() = %q, missing %q", got, want)
		}
	}
}

// TestDefaultMessageTypesFollowMemoryAndIngestSwitches pins the automatic type
// filter: a facts memory searches its fact rows and observations, while a
// raw-only memory searches raw plus whichever derived channels are enabled.
func TestDefaultMessageTypesFollowMemoryAndIngestSwitches(t *testing.T) {
	bothSwitches := config.MemoryIngestConfig{WriteTranscript: true, WriteTopics: true}
	facts := strings.Join(defaultMessageTypesFor(int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts), bothSwitches), ",")
	if facts != "memory_facts,observation" {
		t.Fatalf("facts-only filter = %q", facts)
	}
	for _, testCase := range []struct {
		name string
		cfg  config.MemoryIngestConfig
		want string
	}{
		{name: "raw only", cfg: config.DefaultMemoryIngestConfig(), want: "raw"},
		{name: "transcript", cfg: config.MemoryIngestConfig{WriteTranscript: true}, want: "raw,memory_transcript"},
		{name: "topics", cfg: config.MemoryIngestConfig{WriteTopics: true}, want: "raw,memory_topics"},
		{name: "all", cfg: bothSwitches, want: "raw,memory_transcript,memory_topics"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := strings.Join(defaultMessageTypesFor(int64(dao.MemoryTypeRaw), testCase.cfg), ","); got != testCase.want {
				t.Fatalf("raw-only filter = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestDefaultMemoryTypesSelectsFacts pins the default pipeline: a memory created
// without an explicit selection runs memory_facts.
func TestDefaultMemoryTypesSelectsFacts(t *testing.T) {
	got := strings.Join(DefaultMemoryTypes(), ",")
	if want := "memory_facts"; got != want {
		t.Fatalf("DefaultMemoryTypes() = %q, want %q", got, want)
	}
}

// TestUpdateMemoryTypeRerendersSystemPrompt pins that switching the pipeline
// selection re-renders the stored prompt unless the request supplies one.
func TestUpdateMemoryTypeRerendersSystemPrompt(t *testing.T) {
	assembler := PromptAssembler{}
	got := assembler.AssembleSystemPrompt([]string{"memory_facts"})
	if !strings.Contains(got, "fact_type") && !strings.Contains(got, "polarity") {
		t.Fatalf("memory_facts prompt = %q, want the fact graph rules", got)
	}
	if !strings.Contains(got, "illustrative example") {
		t.Fatalf("memory_facts prompt missing illustrative example qualification: %q", got)
	}
	if got := strings.Join(resolveMemoryCompileKinds([]string{"memory_facts"}), ","); got != "memory_facts" {
		t.Fatalf("resolveMemoryCompileKinds([memory_facts]) = %q", got)
	}
	if got := strings.Join(resolveMemoryCompileKinds([]string{"raw"}), ","); got != "" {
		t.Fatalf("resolveMemoryCompileKinds([raw]) = %q, want no pipeline", got)
	}
}

func TestUpdateMemoryPreservesCustomSystemPrompt(t *testing.T) {
	const tenantID = "prompt-tenant"
	assembler := PromptAssembler{}
	rawDefaultPrompt := assembler.AssembleSystemPrompt(dao.GetMemoryTypeHuman(int64(dao.MemoryTypeRaw)))
	factsDefaultPrompt := assembler.AssembleSystemPrompt(dao.GetMemoryTypeHuman(int64(dao.MemoryTypeRaw | dao.MemoryTypeFacts)))
	if rawDefaultPrompt == factsDefaultPrompt {
		t.Fatalf("raw and facts default prompts are equal: %q", rawDefaultPrompt)
	}
	ptr := func(value string) *string { return &value }

	seed := func(t *testing.T, memoryType int64, prompt string) (*MemoryService, string) {
		t.Helper()
		setupMemoryMessageTestDB(t)
		if err := dao.DB.Create(&entity.Memory{
			ID: "mem-prompt", Name: "prompt", UserID: tenantID, TenantID: tenantID,
			MemoryType: memoryType, StorageType: "table", Permissions: "me",
			MemorySize: MemorySizeLimit, LLMID: "llm", EmbdID: "embd",
			SystemPrompt: ptr(prompt),
		}).Error; err != nil {
			t.Fatalf("seed memory: %v", err)
		}
		svc := NewMemoryService(dao.DB, &cascadeRecordingDocEngine{rows: map[string]map[string]any{}})
		return svc, tenantID
	}

	cases := []struct {
		name          string
		initialType   int64
		initialPrompt string
		req           UpdateMemoryRequest
		wantPrompt    string
	}{
		{
			name:          "type change preserves custom prompt",
			initialType:   dao.MemoryTypeRaw,
			initialPrompt: "custom prompt",
			req:           UpdateMemoryRequest{MemoryType: []string{"memory_facts"}},
			wantPrompt:    "custom prompt",
		},
		{
			name:          "same type preserves custom prompt",
			initialType:   dao.MemoryTypeRaw | dao.MemoryTypeFacts,
			initialPrompt: "custom prompt",
			req:           UpdateMemoryRequest{MemoryType: []string{"memory_facts"}},
			wantPrompt:    "custom prompt",
		},
		{
			name:          "default prompt regenerates when type changes",
			initialType:   dao.MemoryTypeRaw,
			initialPrompt: rawDefaultPrompt,
			req:           UpdateMemoryRequest{MemoryType: []string{"memory_facts"}},
			wantPrompt:    factsDefaultPrompt,
		},
		{
			name:          "default prompt stays when type is unchanged",
			initialType:   dao.MemoryTypeRaw | dao.MemoryTypeFacts,
			initialPrompt: factsDefaultPrompt,
			req:           UpdateMemoryRequest{MemoryType: []string{"memory_facts"}},
			wantPrompt:    factsDefaultPrompt,
		},
		{
			name:          "explicit prompt wins over regeneration",
			initialType:   dao.MemoryTypeRaw,
			initialPrompt: "custom prompt",
			req:           UpdateMemoryRequest{MemoryType: []string{"memory_facts"}, SystemPrompt: ptr("explicit prompt")},
			wantPrompt:    "explicit prompt",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, tenant := seed(t, tc.initialType, tc.initialPrompt)
			resp, err := svc.UpdateMemory(serviceTestContext(t, tenant, tenant), "mem-prompt", &tc.req)
			if err != nil {
				t.Fatalf("UpdateMemory: %v", err)
			}
			if resp == nil || resp.SystemPrompt == nil {
				t.Fatalf("UpdateMemory response has no system_prompt: %+v", resp)
			}
			if *resp.SystemPrompt != tc.wantPrompt {
				t.Fatalf("system_prompt = %q, want %q", *resp.SystemPrompt, tc.wantPrompt)
			}
		})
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
		{MessageType: "memory_facts", Content: "The capital of France is Paris."},
		{MessageType: "memory_facts", Content: "  the capital of france is paris.  "},
		{MessageType: "observation", Content: "The capital of France is Paris."},
		{MessageType: "memory_facts", Content: "   "},
		{MessageType: "memory_facts", Content: "x"},
	}
	got := dedupeExtractedFacts(items)
	if len(got) != 2 {
		t.Fatalf("dedupeExtractedFacts() kept %d items, want 2: %+v", len(got), got)
	}
	if got[0].Content != "The capital of France is Paris." {
		t.Errorf("content not trimmed/preserved: %q", got[0].Content)
	}
	if got[1].MessageType != "observation" {
		t.Errorf("type-specific repeat must survive: %+v", got[1])
	}
}

func TestFactKeyIsStableAcrossSpelling(t *testing.T) {
	// Ingest only drops rows that are byte-identical after normalisation; the
	// semantic duplicate of a stored fact is consolidation's job, so the key
	// must not be so loose that ingest loses a restatement.
	first := factKey("memory_facts", " water   boils at 100c. ")
	second := factKey("memory_facts", "Water boils at 100C.")
	if first != second {
		t.Fatalf("factKey() must normalise whitespace and case: %q vs %q", first, second)
	}
	if first == factKey("observation", "Water boils at 100C.") {
		t.Fatal("factKey() must keep the row type in the identity")
	}
}

// TestMemoryFactRowKeepsTheHindsightShape pins the fact row against the write pipeline it
// is modelled on: the searchable text is "what | When: ... | Where: ... | Involving: ... | why"
// (hindsight stores the same shape in its `text` column and builds both the embedding and the
// lexical index from it), fact_type is the merge axis, entities feed the entity network, and
// the evidence quote stays in meta.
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
	}, time.Time{}, "")
	if !ok {
		t.Fatal("a fact row was dropped")
	}
	if item.MessageType != "memory_facts" {
		t.Fatalf("fact row = %+v", item)
	}
	want := "Alice Zhang leads the infrastructure team at Acme since March 2026" +
		" | When: since March 2026 | Involving: Acme, Alice Zhang, infrastructure"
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
	// fact_kind is kept on purpose: the extractor's event/preference decision is
	// what makes an undated row diagnosable at recall time. The other prompt
	// facets stay out of meta, since the row text already carries them.
	if item.Meta.FactKind != "conversation" {
		t.Fatalf("meta fact_kind = %q, want conversation", item.Meta.FactKind)
	}
	encoded := encodeMemoryRowMeta(item.Meta)
	for _, retired := range []string{"\"when\"", "\"where\"", "\"who\"", "\"why\"", "occurred_end"} {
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
	if want := "Alice moved to Berlin | When: 2026-03-01 | Where: Berlin | Involving: Alice, Berlin | a new role"; first != want {
		t.Fatalf("fact text = %q, want %q", first, want)
	}
	bare := memoryFactText("nothing else", map[string]any{"where": "N/A", "why": "-"}, nil)
	if bare != "nothing else" {
		t.Fatalf("empty facets leaked into the text: %q", bare)
	}
}

// TestMemoryFactRowKeepsTheEventWindow pins the three time facts apart: valid_at
// anchors the as-of read, the occurrence window answers "when did it happen", and
// invalid_at belongs to consolidation alone. An ended event is still a true
// statement about the past, so extraction must not close the row.
func TestMemoryFactRowKeepsTheEventWindow(t *testing.T) {
	item, ok := memoryFactRow(map[string]any{
		"name":           "Alice visited Paris in February 2026",
		"fact_kind":      "event",
		"fact_type":      "world",
		"occurred_start": "2026-02-01T00:00:00",
		"occurred_end":   "2026-02-28T23:59:59",
	}, time.Time{}, "")
	if !ok {
		t.Fatal("an event fact was dropped")
	}
	if item.ValidAt != "2026-02-01 00:00:00" {
		t.Fatalf("valid_at = %q, want the occurred_start", item.ValidAt)
	}
	if item.OccurredStart != "2026-02-01 00:00:00" || item.OccurredEnd != "2026-02-28 23:59:59" {
		t.Fatalf("occurred window = %q..%q, want the template's window", item.OccurredStart, item.OccurredEnd)
	}
	if item.InvalidAt != "" {
		t.Fatalf("invalid_at = %q, want empty: only consolidation closes a row", item.InvalidAt)
	}
	if _, ok := memoryFactRow(map[string]any{"description": "evidence only"}, time.Time{}, ""); ok {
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
		// The template calls an experience "assistant", the row stores
		// "experience"; both spellings must land in one partition.
		{"memory_facts", "assistant", "experience:statement"},
		{"memory_facts", "experience", "experience:statement"},
		{"memory_facts", "EXPERIENCE", "experience:statement"},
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

// TestMemoryTemplatePromptsCarrySpecificsAndCoverage pins the two extraction
// rules a lost specific or a folded claim depends on: neither the field rule nor
// the global rules may drop them, because a fact that was never written cannot be
// recovered by any retrieval.
func TestMemoryTemplatePromptsCarrySpecificsAndCoverage(t *testing.T) {
	template, err := builtinMemoryTemplate("memory_facts")
	if err != nil {
		t.Fatalf("builtin memory template: %v", err)
	}
	cfg := map[string]any(template.Config)
	prompt, _ := structure.HypergraphPrompts(cfg, "")
	for _, want := range []string{
		"Every specific inside a kept claim",
		"dropping a specific",
		"One row per claim",
		"each claim that passes the test below as its own row",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("extraction prompt is missing %q", want)
		}
	}
}

func TestFactTypesOf(t *testing.T) {
	got := factTypesOf([]extractedMemory{
		{MessageType: "memory_facts"},
		{MessageType: "MEMORY_FACTS"},
		{MessageType: "observation"},
		{MessageType: ""},
	})
	if strings.Join(got, ",") != "memory_facts,observation" {
		t.Fatalf("factTypesOf() = %v, want [memory_facts observation]", got)
	}
}

// TestMemoryFactRowInfersAnUndatedEventFromItsText pins the write-side fallback:
// the template asks the model to resolve relative dates, and a model that skips
// occurred_start leaves an event undated — which no reader can repair later,
// because the turn it was relative to is gone. hindsight fills it from the row's
// own text; so does the row builder.
func TestMemoryFactRowInfersAnUndatedEventFromItsText(t *testing.T) {
	turn := time.Date(2024, 4, 25, 18, 30, 0, 0, time.UTC)
	item, ok := memoryFactRow(map[string]any{
		"name":      "The user deployed the billing export yesterday",
		"fact_kind": "event",
		"fact_type": "world",
	}, turn, "")
	if !ok {
		t.Fatal("an event fact was dropped")
	}
	if item.OccurredStart != "2024-04-24 00:00:00" {
		t.Fatalf("occurred_start = %q, want the day before the turn", item.OccurredStart)
	}
	// A point event spans the instant it happened, so the window closes on the
	// same date the model named only a start for.
	if item.OccurredEnd != item.OccurredStart {
		t.Fatalf("occurred_end = %q, want the inferred start", item.OccurredEnd)
	}
	if item.ValidAt != item.OccurredStart {
		t.Fatalf("valid_at = %q, want the event's own date", item.ValidAt)
	}
	// The kind survives the write: without it a recall cannot tell an event
	// whose window is missing from a preference that never had one.
	if item.Meta.FactKind != "event" {
		t.Fatalf("meta fact_kind = %q, want event", item.Meta.FactKind)
	}
}

// TestMemoryFactRowLeavesAnUndatedEventUndated pins the negative half: no
// relative expression means no date. The fallback must not invent one.
func TestMemoryFactRowLeavesAnUndatedEventUndated(t *testing.T) {
	turn := time.Date(2024, 4, 25, 18, 30, 0, 0, time.UTC)
	item, ok := memoryFactRow(map[string]any{
		"name":      "The user deployed the billing export",
		"fact_kind": "event",
		"fact_type": "world",
	}, turn, "")
	if !ok {
		t.Fatal("an event fact was dropped")
	}
	if item.OccurredStart != "" || item.OccurredEnd != "" {
		t.Fatalf("occurred window = %q..%q, want it empty", item.OccurredStart, item.OccurredEnd)
	}
}

// TestMemoryFactRowDoesNotDateAConversationFact pins the fact_kind gate. A
// preference or a trait is not an occurrence: giving it a date would let
// "yesterday" in a quoted sentence rewrite its timeline.
func TestMemoryFactRowDoesNotDateAConversationFact(t *testing.T) {
	turn := time.Date(2024, 4, 25, 18, 30, 0, 0, time.UTC)
	item, ok := memoryFactRow(map[string]any{
		"name":      "The user prefers dark mode since yesterday",
		"fact_kind": "conversation",
		"fact_type": "world",
	}, turn, "")
	if !ok {
		t.Fatal("a conversation fact was dropped")
	}
	if item.OccurredStart != "" || item.OccurredEnd != "" {
		t.Fatalf("occurred window = %q..%q, want none for a non-event", item.OccurredStart, item.OccurredEnd)
	}
	if item.Meta.FactKind != "conversation" {
		t.Fatalf("meta fact_kind = %q, want conversation", item.Meta.FactKind)
	}
}

// TestProjectMemoryRowReturnsTheFactKind pins the read half: the classification
// the extractor used to decide on a date comes back with the row, so a caller
// can tell an undated event from a statement that is not an event at all.
func TestProjectMemoryRowReturnsTheFactKind(t *testing.T) {
	entry := &memoryFusionScore{Row: map[string]interface{}{
		"content":      "The user deployed the billing export",
		"message_type": "memory_facts",
		"meta":         `{"fact_kind":"event","fact_type":"world"}`,
	}}
	if got := projectMemoryRow(entry)["fact_kind"]; got != "event" {
		t.Fatalf("projected fact_kind = %v", got)
	}

	without := &memoryFusionScore{Row: map[string]interface{}{
		"content":      "The user prefers dark mode",
		"message_type": "memory_facts",
	}}
	if _, present := projectMemoryRow(without)["fact_kind"]; present {
		t.Fatal("fact_kind must stay out of the response when the row carries none")
	}
}

// TestMemoryFactRowKeepsAnExplicitWindowOverInference pins precedence: what the
// model read from the conversation outranks a phrase match.
func TestMemoryFactRowKeepsAnExplicitWindowOverInference(t *testing.T) {
	turn := time.Date(2024, 4, 25, 18, 30, 0, 0, time.UTC)
	item, ok := memoryFactRow(map[string]any{
		"name":           "The user deployed the billing export yesterday",
		"fact_kind":      "event",
		"fact_type":      "world",
		"occurred_start": "2024-04-20 09:00:00",
	}, turn, "")
	if !ok {
		t.Fatal("an event fact was dropped")
	}
	if item.OccurredStart != "2024-04-20 09:00:00" {
		t.Fatalf("occurred_start = %q, want the model's window", item.OccurredStart)
	}
}

func TestMemoryFactRowRejectsYearZeroAndFallsBackToInference(t *testing.T) {
	turn := time.Date(2024, 4, 25, 18, 30, 0, 0, time.UTC)

	withRelative, ok := memoryFactRow(map[string]any{
		"name":           "The user deployed the billing export yesterday",
		"fact_kind":      "event",
		"fact_type":      "world",
		"occurred_start": "0000-04-24",
		"occurred_end":   "0000-04-24",
	}, turn, "")
	if !ok {
		t.Fatal("an event fact was dropped")
	}
	if withRelative.OccurredStart != "2024-04-24 00:00:00" || withRelative.OccurredEnd != "2024-04-24 00:00:00" {
		t.Fatalf("occurred window = %q..%q, want inferred yesterday", withRelative.OccurredStart, withRelative.OccurredEnd)
	}
	if withRelative.ValidAt != "2024-04-24 00:00:00" {
		t.Fatalf("valid_at = %q, want inferred yesterday", withRelative.ValidAt)
	}

	// A year-less placeholder is rejected as a date, and the row's own stated day
	// then fills the window: the model wrote "July 16" into `when` while padding
	// occurred_start with a zero year, so the stated-day reader anchors it to the
	// turn's year (2024) rather than storing an invalid "0000" date.
	withoutYear, ok := memoryFactRow(map[string]any{
		"name":           "The user's birthday is on July 16",
		"when":           "July 16",
		"fact_kind":      "event",
		"fact_type":      "world",
		"occurred_start": "0000-07-16",
		"occurred_end":   "0000-07-16",
	}, turn, "")
	if !ok {
		t.Fatal("a year-less event fact was dropped")
	}
	if withoutYear.OccurredStart != "2024-07-16 00:00:00" || withoutYear.OccurredEnd != "2024-07-16 00:00:00" ||
		withoutYear.ValidAt != "2024-07-16 00:00:00" {
		t.Fatalf("year-less event window = %q..%q (valid_at %q), want the stated day in the turn's year",
			withoutYear.OccurredStart, withoutYear.OccurredEnd, withoutYear.ValidAt)
	}
	if withoutYear.Meta.TimeSource != memoryTimeSourceStated {
		t.Fatalf("time_source = %q, want the stated-day reader", withoutYear.Meta.TimeSource)
	}
}

// TestMemoryConversationChunksCarryTheScope pins the request-side half of the
// row context: every window reaches the extractor with the memory's own scope,
// the way hindsight's retain message carries `Context: ...` ahead of the chunk.
func TestMemoryConversationChunksCarryTheScope(t *testing.T) {
	conversation := "User Input: what next?\nAgent Response: ship the export"
	scoped := component.BuildMemoryPromptChunks("src", []string{conversation}, "", "Alice's budget tracker project")
	if len(scoped) != 1 {
		t.Fatalf("chunks = %d, want 1", len(scoped))
	}
	if !strings.HasPrefix(scoped[0].Text, "Context: Alice's budget tracker project") {
		t.Fatalf("chunk text = %q, want the scope first", scoped[0].Text)
	}
	plain := component.BuildMemoryPromptChunks("src", []string{conversation}, "", "")
	if strings.Contains(plain[0].Text, "Context: ") {
		t.Fatalf("chunk text = %q, want no scope line when the memory has none", plain[0].Text)
	}
}

// TestMemoryFactRowStampsTheScopeContext pins the stored half: the scope rides
// in meta, so a recalled row can say which project it belongs to without being
// re-embedded or re-read.
func TestMemoryFactRowStampsTheScopeContext(t *testing.T) {
	item, ok := memoryFactRow(map[string]any{
		"name":      "The user shipped the billing export",
		"fact_kind": "conversation",
	}, time.Time{}, "Alice's budget tracker project")
	if !ok {
		t.Fatal("a fact row was dropped")
	}
	if item.Meta.Context != "Alice's budget tracker project" {
		t.Fatalf("meta.context = %q, want the memory's scope", item.Meta.Context)
	}
	// The scope is not part of the indexed text: it is the same string on every
	// row, so embedding it would make every row look alike.
	if strings.Contains(item.Content, "budget tracker") {
		t.Fatalf("content = %q, want the scope kept out of the searchable text", item.Content)
	}
}

// TestProjectMemoryRowReturnsTheScopeContext pins the read half: the scope comes
// back as its own field, so a caller can render it beside the row instead of
// guessing what "the app" refers to.
func TestProjectMemoryRowReturnsTheScopeContext(t *testing.T) {
	entry := &memoryFusionScore{Row: map[string]interface{}{
		"content":      "The user shipped the billing export",
		"message_type": "memory_facts",
		"meta":         `{"context":"Alice's budget tracker project"}`,
	}}
	projected := projectMemoryRow(entry)
	if got := projected["context"]; got != "Alice's budget tracker project" {
		t.Fatalf("projected context = %v", got)
	}

	without := &memoryFusionScore{Row: map[string]interface{}{
		"content":      "The user shipped the billing export",
		"message_type": "memory_facts",
	}}
	if _, present := projectMemoryRow(without)["context"]; present {
		t.Fatal("context must stay out of the response when the row carries none")
	}
}
