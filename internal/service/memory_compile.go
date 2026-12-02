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

// memory_compile.go — memory extraction runs the knowledge-compilation
// pipelines.
//
// There is no memory-specific extractor: a memory type is one of the built-in
// compilation templates that ship YAML next to the other kinds
// (internal/ingestion/knowledge_compile/templates/):
//
//	memory_notes  — three shapes in one template, one row per item, each row
//	                labelled with the shape it was extracted as: semantic
//	                (time-invariant knowledge), episodic (time-bound events) and
//	                procedural (a repeatable way of doing something). This is
//	                what the former three distinct types extracted; they differed
//	                only in prompt wording and cost one call each, so they are one
//	                call now, narrowed per run to the shapes the memory selected.
//	memory_facts  — one row per durable statement, classified by fact_type
//	                (world | assistant) and fact_kind (event | conversation),
//	                carrying when/where/who/why, an occurrence window for events
//	                and the entities the statement names. This is the
//	                hindsight-style fact graph and is independent of the notes
//	                pipeline.
//
// The conversation is fed as a single chunk into structure.Run, so everything
// the compiler already knows (batching, evidence gating, LLM-judged merge of
// duplicate rows, entity aliasing, relation rewriting) applies to memory too.

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/structure"
	"ragflow/internal/ingestion/component/progress"
)

// MemoryCompileKinds lists the built-in pipelines the memory feature runs, in
// canonical order. "raw" is not here: it stores the conversation and needs no
// compile.
var MemoryCompileKinds = []string{"memory_notes", "memory_facts"}

// resolveMemoryCompileKinds maps configured memory types to compile kinds.
//
// nil means "the caller did not choose": an omitted memory_type runs every
// built-in pipeline. semantic/episodic/procedural resolve to memory_notes, the
// pipeline that extracts all three (see dao.MemoryTypeAliases); how much of it
// runs is decided by memoryNoteSections. An explicit raw-only selection runs
// nothing, which is the historical "store raw messages only" behaviour.
func resolveMemoryCompileKinds(memoryTypes []string) []string {
	if memoryTypes == nil {
		return append([]string(nil), MemoryCompileKinds...)
	}
	wanted := make(map[string]struct{}, len(memoryTypes))
	for _, name := range memoryTypes {
		kind := strings.ToLower(strings.TrimSpace(name))
		if canonical, ok := dao.MemoryTypeAliases[kind]; ok {
			kind = canonical
		}
		if kind == "" || kind == "raw" {
			continue
		}
		wanted[kind] = struct{}{}
	}
	out := make([]string, 0, len(wanted))
	for _, kind := range MemoryCompileKinds {
		if _, ok := wanted[kind]; ok {
			out = append(out, kind)
		}
	}
	return out
}

// memoryNoteShape is the template entity type behind a row's message type: the
// procedure shape stores "procedural" rows, the other two keep their name.
func memoryNoteShape(messageType string) string {
	if messageType == "procedural" {
		return "procedure"
	}
	return messageType
}

// memoryShapeWanted reports whether a row belongs to the shapes this run asked
// for. A nil/empty selection means the whole pipeline, so every shape is wanted;
// memory_facts has a single shape and is never narrowed.
func memoryShapeWanted(kind string, sections []string, messageType string) bool {
	if kind != "memory_notes" || len(sections) == 0 {
		return true
	}
	shape := memoryNoteShape(messageType)
	for _, section := range sections {
		if section == shape {
			return true
		}
	}
	return false
}

// memoryNoteSections maps a memory's selection onto the entity types the
// memory_notes template can emit, so the chosen subset is all the model is asked
// to produce. nil keeps every section: "memory_notes" means the whole pipeline,
// and so does a selection that names none of the three shapes.
func memoryNoteSections(memoryTypes []string) []string {
	all := false
	selected := make(map[string]struct{}, 3)
	for _, name := range memoryTypes {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "memory_notes":
			all = true
		case "semantic":
			selected["semantic"] = struct{}{}
		case "episodic":
			selected["episodic"] = struct{}{}
		case "procedural":
			selected["procedure"] = struct{}{}
		}
	}
	if all || len(selected) == 0 {
		return nil
	}
	out := make([]string, 0, len(selected))
	for _, section := range []string{"semantic", "episodic", "procedure"} {
		if _, ok := selected[section]; ok {
			out = append(out, section)
		}
	}
	return out
}

// builtinMemoryTemplate returns the built-in compilation template for a memory
// kind.
func builtinMemoryTemplate(kind string) (*BuiltinTemplate, error) {
	templates, err := memoryTemplates()
	if err != nil {
		return nil, err
	}
	for _, template := range templates {
		if template != nil && strings.EqualFold(template.Kind, kind) {
			return template, nil
		}
	}
	return nil, fmt.Errorf("built-in memory template %q not found", kind)
}

// memoryTemplates loads the built-in compilation templates, resolving the
// template directory from the working directory or one of its ancestors. The
// shared loader assumes the process runs at the repository root; tests and
// desktop runs do not, and a missing template would silently disable every
// memory pipeline.
func memoryTemplates() ([]*BuiltinTemplate, error) {
	dir, err := findMemoryTemplateDir()
	if err != nil {
		return loadBuiltinTemplates()
	}
	templates, err := loadBuiltinTemplatesFromFS(os.DirFS(dir))
	if err != nil {
		return nil, err
	}
	return templates, nil
}

func findMemoryTemplateDir() (string, error) {
	relative := filepath.Join("internal", "ingestion", "knowledge_compile", "templates")
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for depth := 0; depth < 8; depth++ {
		candidate := filepath.Join(dir, relative)
		if info, statErr := os.Stat(candidate); statErr == nil && info.IsDir() {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("memory template directory not found above %q", relative)
}

// memscope names the compile scope of one memory. The compiler keys its
// dataset-scoped stores (wiki pages, navigation) by dataset id; memory rows are
// not a dataset, so the memory id gives the compile a stable private scope.
func memoryCompileScope(memoryID string) string {
	return "memory:" + memoryID
}

// withObservationTime pins a template config to the moment the conversation
// happened. The structure prompt renders guideline.rules_for_time with this
// value, and falls back to the wall clock when it is absent — which turns every
// "March 29" in an imported 2024 conversation into a 2026 date.
func withObservationTime(config map[string]any, at time.Time) map[string]any {
	pinned := make(map[string]any, len(config)+1)
	for key, value := range config {
		pinned[key] = value
	}
	options := make(map[string]any)
	if existing, ok := config["options"].(map[string]any); ok {
		for key, value := range existing {
			options[key] = value
		}
	}
	options["observation_time"] = at.Format("2006-01-02")
	pinned["options"] = options
	return pinned
}

// compileMemoryKind runs one memory pipeline over one conversation.
func (s *MemoryMessageService) compileMemoryKind(ctx context.Context, mem *CreateMemoryResponse, kind string, sections []string, conversation, llmRef, sourceID, taskID string, conversationAt time.Time) ([]extractedMemory, error) {
	template, err := builtinMemoryTemplate(kind)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPermanentMemoryTask, err)
	}
	templateConfig := map[string]any(template.Config)
	// memory_notes carries three shapes in one template. A memory that selected
	// only some of them compiles only those, so the selection still decides what
	// the model is asked to produce instead of being a label on the same output.
	// Narrowing happens on the config itself because this path hands the variant
	// its parser_config directly instead of resolving it from a template record.
	if kind == "memory_notes" && len(sections) > 0 {
		narrowed, err := structure.FilterConfigFields(templateConfig, sections, nil)
		if err != nil {
			return nil, fmt.Errorf("%w: narrow %s to %v: %w", errPermanentMemoryTask, kind, sections, err)
		}
		templateConfig = narrowed
	}
	templateConfig = withObservationTime(templateConfig, conversationAt)

	deps, err := kccommon.ResolveDeps(ctx, mem.TenantID, llmRef, mem.EmbdID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w: resolve compile deps: %w", errPermanentMemoryTask, errModelConfigUnavailable, err)
	}
	deps.TenantID = mem.TenantID
	deps.DatasetID = memoryCompileScope(mem.ID)
	deps.Progress = progress.Window{Span: 1}

	param := kccommon.Param{
		LLMID:          llmRef,
		EmbeddingModel: mem.EmbdID,
		TemplateID:     template.ID,
		TemplateConfig: templateConfig,
		Variant:        kccommon.VariantStructure,
	}.Defaults()

	inputs := kccommon.Inputs{
		Chunks: []kccommon.Chunk{{
			ID:   sourceID,
			Text: conversation,
		}},
		DocID:          sourceID,
		LLMID:          llmRef,
		EmbeddingModel: mem.EmbdID,
		VariantSpecific: map[string]any{
			"parser_config": templateConfig,
		},
	}

	outputs, err := structure.Run(ctx, deps, param, inputs)
	if err != nil {
		return nil, fmt.Errorf("%w: pipeline %s: %w", errMemoryChatCall, kind, err)
	}
	return memoryItemsFromProducts(outputs.Products, kind, sections, sourceID, taskID), nil
}

// memoryItemsFromProducts turns compiled rows into memory items.
//
// Both pipelines share the compiler's output shape (a `name`, a `description` and the
// template's output_fields), so reading a row is one function per pipeline. When the
// memory narrowed memory_notes to some of its shapes, a row of a shape nobody asked
// for is dropped here: the prompt already asks for the subset, and a model that
// answers with more must not widen what the memory stores.
func memoryItemsFromProducts(products []kccommon.Product, kind string, sections []string, sourceID, taskID string) []extractedMemory {
	items := make([]extractedMemory, 0, len(products))
	for _, product := range products {
		payload := map[string]any{}
		if err := json.Unmarshal([]byte(product.Content), &payload); err != nil || payload == nil {
			continue
		}
		item, ok := memoryRow(payload, kind)
		if ok && memoryShapeWanted(kind, sections, item.MessageType) {
			items = append(items, item)
		}
	}
	if len(items) > 0 {
		common.Info(fmt.Sprintf("memory: %s compiled %d item(s) from %s (task %s)", kind, len(items), sourceID, taskID))
	}
	return items
}

// memoryRow reads one compiled row into a memory item.
func memoryRow(payload map[string]any, kind string) (extractedMemory, bool) {
	if kind == "memory_facts" {
		return memoryFactRow(payload)
	}
	return memoryNoteRow(payload)
}

// memoryNoteRow reads one memory_notes row. The template emits three shapes and
// names the shape in `type`, so the shape becomes the row's message type: a
// client filtering on "semantic" gets semantic rows only, as it did when the
// three types were three pipelines.
func memoryNoteRow(payload map[string]any) (extractedMemory, bool) {
	switch strings.ToLower(strings.TrimSpace(anyStringValue(payload["type"]))) {
	case "semantic":
		return memoryNoteStatementRow(payload, "semantic")
	case "episodic":
		return memoryNoteStatementRow(payload, "episodic")
	case "relation":
		return extractedMemory{}, false
	default:
		// procedure, plus the rows an older template wrote without a type
		return memoryProcedureRow(payload)
	}
}

// memoryNoteStatementRow reads a semantic or episodic row: the statement itself
// plus the validity window the template asks for.
func memoryNoteStatementRow(payload map[string]any, messageType string) (extractedMemory, bool) {
	statement := strings.TrimSpace(anyStringValue(payload["name"]))
	if statement == "" {
		statement = strings.TrimSpace(anyStringValue(payload["what"]))
	}
	if statement == "" {
		return extractedMemory{}, false
	}
	return extractedMemory{
		MessageType: messageType,
		Content:     statement,
		ValidAt:     strings.TrimSpace(anyStringValue(payload["valid_at"])),
		InvalidAt:   strings.TrimSpace(anyStringValue(payload["invalid_at"])),
		Meta: memoryRowMeta{
			Evidence:   strings.TrimSpace(anyStringValue(payload["description"])),
			Supersedes: anyStringList(payload["supersedes"]),
		},
	}, true
}

// memoryFactRow reads one fact: `name` is the statement, and the temporal and
// classification fields are the template's output_fields.
//
// The row's searchable text is built the way hindsight stores a fact:
// "what | when | where | who | why", followed by the entity names. Both the
// embedding and the full-text index are produced from this one string by the
// tokenizer, so dropping when/where/who/why would leave a query that names a
// time, a place or a participant unable to reach the row. fact_kind stays prompt
// scaffolding: it only decides whether the window is parsed. occurred_end ends
// the row's validity, so it lands in invalid_at instead of a meta key of its own.
// `description` (the source-grounded evidence) stays in meta: hindsight keeps it
// out of the indexed text as well.
func memoryFactRow(payload map[string]any) (extractedMemory, bool) {
	statement := strings.TrimSpace(anyStringValue(payload["name"]))
	if statement == "" {
		statement = strings.TrimSpace(anyStringValue(payload["what"]))
	}
	if statement == "" {
		return extractedMemory{}, false
	}
	factType := strings.ToLower(strings.TrimSpace(anyStringValue(payload["fact_type"])))
	invalidAt := strings.TrimSpace(anyStringValue(payload["invalid_at"]))
	if invalidAt == "" {
		invalidAt = strings.TrimSpace(anyStringValue(payload["occurred_end"]))
	}
	entities := anyStringList(payload["entities"])
	return extractedMemory{
		MessageType: "memory_facts",
		Content:     memoryFactText(statement, payload, entities),
		ValidAt:     strings.TrimSpace(anyStringValue(payload["occurred_start"])),
		InvalidAt:   invalidAt,
		Meta: memoryRowMeta{
			FactType:   factType,
			Entities:   entities,
			Evidence:   strings.TrimSpace(anyStringValue(payload["description"])),
			EntityKeys: entityKeysOf(entities),
			Supersedes: anyStringList(payload["supersedes"]),
			CausedBy:   anyStringList(payload["caused_by"]),
		},
	}, true
}

// memoryFactText renders the searchable text of one fact: the statement, then
// the when/where/who/why facets, then the entity names in brackets. The shape is
// hindsight's `what | when | where | who | why` plus its `[entities]` suffix,
// because the same string feeds the embedding and the lexical index. Empty and
// "N/A" facets are skipped so they do not become noise tokens.
func memoryFactText(statement string, payload map[string]any, entities []string) string {
	parts := []string{statement}
	for _, field := range []string{"when", "where", "who", "why"} {
		value := strings.TrimSpace(anyStringValue(payload[field]))
		if value == "" || strings.EqualFold(value, "n/a") || value == "-" {
			continue
		}
		parts = append(parts, value)
	}
	text := strings.Join(parts, " | ")
	if names := memoryFactEntityNames(entities); len(names) > 0 {
		text += " [" + strings.Join(names, ", ") + "]"
	}
	return text
}

// memoryFactEntityNames de-duplicates entity names by their canonical key while
// keeping the spelling the extractor used, sorted so the same fact always
// renders the same text (the embedding is content-addressed off it).
func memoryFactEntityNames(names []string) []string {
	seen := make(map[string]string, len(names))
	for _, name := range names {
		trimmed := strings.TrimSpace(name)
		key := entityKey(trimmed)
		if key == "" {
			continue
		}
		if _, duplicate := seen[key]; !duplicate {
			seen[key] = trimmed
		}
	}
	out := make([]string, 0, len(seen))
	for _, name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// memoryProcedureRow reads one procedure: a task label, the prose that carries its steps, and
// the structured prerequisites the template asked for.
func memoryProcedureRow(payload map[string]any) (extractedMemory, bool) {
	label := strings.TrimSpace(anyStringValue(payload["name"]))
	description := strings.TrimSpace(anyStringValue(payload["description"]))
	if label == "" {
		label, description = description, ""
	}
	if label == "" {
		return extractedMemory{}, false
	}
	lines := []string{label}
	if description != "" && description != label {
		lines = append(lines, description)
	}
	if goal := strings.TrimSpace(anyStringValue(payload["goal"])); goal != "" {
		lines = append(lines, "goal: "+goal)
	}
	if steps := anyStringList(payload["steps"]); len(steps) > 0 {
		lines = append(lines, "steps: "+strings.Join(steps, " -> "))
	}
	if preconditions := anyStringList(payload["preconditions"]); len(preconditions) > 0 {
		lines = append(lines, "preconditions: "+strings.Join(preconditions, "; "))
	}
	if tools := anyStringList(payload["tools"]); len(tools) > 0 {
		lines = append(lines, "tools: "+strings.Join(tools, ", "))
	}
	return extractedMemory{
		MessageType: "procedural",
		Content:     strings.Join(lines, "\n"),
		Meta: memoryRowMeta{
			Evidence:   strings.TrimSpace(anyStringValue(payload["description"])),
			Supersedes: anyStringList(payload["supersedes"]),
		},
	}, true
}

// normalizeFactText is the identity of a fact's content for dedupe: case and
// whitespace differences are not new knowledge.
func normalizeFactText(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(text)), " ")
}

// factKey identifies one stored fact: its type plus its normalised text.
func factKey(messageType, content string) string {
	return strings.ToLower(strings.TrimSpace(messageType)) + "\x00" + normalizeFactText(content)
}

// dedupeExtractedFacts drops degenerate items and repeats inside one
// extraction. Degenerate means the model returned whitespace or a one-character
// stub: it carries no statement and would only add a noisy row.
func dedupeExtractedFacts(items []extractedMemory) []extractedMemory {
	out := make([]extractedMemory, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if utf8.RuneCountInString(normalizeFactText(item.Content)) < 2 {
			continue
		}
		key := factKey(item.MessageType, item.Content)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		item.Content = strings.TrimSpace(item.Content)
		out = append(out, item)
	}
	return out
}

// factTypesOf returns the distinct message types an extraction produced, so the
// graph window below is read once per type instead of once per item.
func factTypesOf(items []extractedMemory) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		name := strings.ToLower(strings.TrimSpace(item.MessageType))
		if name == "" {
			continue
		}
		if _, duplicate := seen[name]; duplicate {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

// anyStringValue reads a string out of a decoded JSON payload.
func anyStringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	case float64:
		return fmt.Sprintf("%v", typed)
	}
	return ""
}

// anyStringList reads the non-empty strings of a decoded JSON list.
func anyStringList(value any) []string {
	var raw []any
	switch typed := value.(type) {
	case []any:
		raw = typed
	case []string:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if text := strings.TrimSpace(item); text != "" {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if text := strings.TrimSpace(anyStringValue(item)); text != "" {
			out = append(out, text)
		}
	}
	return out
}
