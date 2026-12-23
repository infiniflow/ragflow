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
// pipeline.
//
// There is no memory-specific extractor: a memory type is one of the built-in
// compilation templates that ship YAML next to the other kinds
// (internal/ingestion/knowledge_compile/templates/):
//
//	memory_facts  — one row per durable statement, classified by fact_type
//	                (world | assistant) and fact_kind (event | conversation),
//	                carrying when/where/who/why, an occurrence window for events
//	                and the entities the statement names. This is the
//	                hindsight-style fact graph.
//
// The conversation reaches structure.Run as a list of chunks — one per window —
// so the compiler's own batching, evidence gating, LLM-judged merge of duplicate
// rows, entity aliasing and relation rewriting apply across the whole
// conversation. Feeding one window per call (the previous shape) threw the
// cross-window merge away: two windows describing the same fact produced two
// unrelated rows that only the later consolidation pass could partially join.

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"ragflow/internal/common"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/structure"
	"ragflow/internal/ingestion/component/progress"
)

// MemoryCompileKinds lists the built-in pipelines the memory feature runs, in
// canonical order. "raw" is not here: it stores the conversation and needs no
// compile.
var MemoryCompileKinds = []string{"memory_facts"}

// resolveMemoryCompileKinds maps configured memory types to compile kinds.
//
// nil means "the caller did not choose": an omitted memory_type runs every
// built-in pipeline. An explicit raw-only selection runs nothing, which is the
// historical "store raw messages only" behaviour.
func resolveMemoryCompileKinds(memoryTypes []string) []string {
	if memoryTypes == nil {
		return append([]string(nil), MemoryCompileKinds...)
	}
	wanted := make(map[string]struct{}, len(memoryTypes))
	for _, name := range memoryTypes {
		kind := strings.ToLower(strings.TrimSpace(name))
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
	dir, err := resolveKnowledgeCompileTemplateDir(knowledgeCompileTemplateDirCandidates())
	if err != nil {
		return nil, err
	}
	templates, err := loadBuiltinTemplatesFromFS(os.DirFS(dir))
	if err != nil {
		return nil, err
	}
	return templates, nil
}

// memscope names the compile scope of one memory. The compiler keys its
// dataset-scoped stores (wiki pages, navigation) by dataset id; memory rows are
// not a dataset, so the memory id gives the compile a stable private scope.
// memoryScopeContext is the memory's own description: the caller-supplied scope
// its rows belong to ("what this bank is about"). It is hindsight's per-fact
// `context` in our shape — the answer to "which project is 'this project'".
func memoryScopeContext(mem *CreateMemoryResponse) string {
	if mem == nil || mem.Description == nil {
		return ""
	}
	return strings.TrimSpace(*mem.Description)
}

func memoryCompileScope(memoryID string) string {
	return "memory:" + memoryID
}

// withObservationTime pins a template config to the moment the conversation
// happened. The structure prompt renders guideline.rules_for_time with this
// value, and falls back to the wall clock when it is absent — which turns every
// "March 29" in an imported 2024 conversation into a 2026 date.
func withObservationTime(config map[string]any, clock memoryConversationClock) map[string]any {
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
	observationTime := clock.original
	if observationTime == "" {
		observationTime = clock.at.Format(time.DateOnly)
	}
	options["observation_time"] = observationTime
	pinned["options"] = options
	return pinned
}

// withMemoryPromptOverrides carries the prompts saved on the memory into the
// extraction.
//
// system_prompt and user_prompt are editable on the memory and documented as the
// extraction prompts, but extraction reads the compilation template — so a saved
// customization used to be stored, returned by the API, and never sent to the
// model. A customized system_prompt rides as an extra instruction section below
// the template's rules (the template keeps owning the JSON contract); a
// user_prompt is appended to the user message. The default system prompt is the
// template's own text and adds nothing.
func withMemoryPromptOverrides(config map[string]any, mem *CreateMemoryResponse) map[string]any {
	if mem == nil {
		return config
	}
	customSystem := ""
	if mem.SystemPrompt != nil {
		saved := strings.TrimSpace(*mem.SystemPrompt)
		if saved != "" && saved != strings.TrimSpace(PromptAssembler{}.AssembleSystemPrompt(mem.MemoryType)) {
			customSystem = saved
		}
	}
	userPrompt := ""
	if mem.UserPrompt != nil {
		userPrompt = strings.TrimSpace(*mem.UserPrompt)
	}
	if customSystem == "" && userPrompt == "" {
		return config
	}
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
	if customSystem != "" {
		options["memory_system_prompt"] = customSystem
	}
	if userPrompt != "" {
		options["memory_user_prompt"] = userPrompt
	}
	pinned["options"] = options
	return pinned
}

// compileMemoryKind runs one memory pipeline over the conversation's windows.
func (s *MemoryMessageService) compileMemoryKind(ctx context.Context, mem *CreateMemoryResponse, kind string, chunks []kccommon.Chunk, llmRef, taskID string, clock memoryConversationClock, windowSources map[string]memoryFactSource) ([]extractedMemory, error) {
	template, err := builtinMemoryTemplate(kind)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPermanentMemoryTask, err)
	}
	templateConfig := withObservationTime(map[string]any(template.Config), clock)
	kccommon.GetMap(templateConfig, "options")["temperature"] = mem.Temperature
	templateConfig = withMemoryPromptOverrides(templateConfig, mem)

	deps, err := kccommon.ResolveDeps(ctx, mem.TenantID, llmRef, mem.EmbdID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w: resolve compile deps: %w", errPermanentMemoryTask, errModelConfigUnavailable, err)
	}
	deps.TenantID = mem.TenantID
	deps.DatasetID = memoryCompileScope(mem.ID)
	deps.Progress = progress.Window{Span: 1}
	if s.kvrocksClient != nil {
		deps.MapCheckpoints = s.kvrocksClient
	}

	param := kccommon.Param{
		LLMID:          llmRef,
		EmbeddingModel: mem.EmbdID,
		TemplateID:     template.ID,
		TemplateConfig: templateConfig,
		Variant:        kccommon.VariantStructure,
		// One window per call. The windows are hindsight's 3000-character
		// retain chunks; handing the whole conversation over in one window-packed
		// batch makes the model summarise a hundred turns into a few dozen rows
		// instead of extracting each claim, and a fact that was never written
		// cannot be recalled later whatever the retrieval does.
		ChunksPerBatch: 1,
	}.Defaults()

	inputs := kccommon.Inputs{
		Chunks:         chunks,
		DocID:          taskID,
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
	items := memoryItemsFromProducts(outputs.Products, kind, taskID, clock.at, memoryScopeContext(mem), windowSources)
	if len(items) > 0 || !memoryChunksHaveSubstance(chunks) {
		return items, nil
	}
	// The extractor can answer with a valid but empty item list. The compiler
	// accepts that (the JSON parsed, there was no error), the task completes
	// with "No memory extracted from raw message.", and the window is then
	// unanswerable for the rest of the run whatever the retrieval does. Measured
	// on this box: the same window produced 8 facts on one call and 0 on the
	// next, so the empty answer is a sampling outcome, not a property of the
	// text. Re-reading the window is the only way to tell the two apart, and it
	// costs one call only for the windows that would otherwise be lost.
	//
	// Only memory windows are retried: an empty section is a normal answer for
	// tree/page_index/claim compilation (a heading chunk carries no claim), so
	// the expectation is declared here rather than in the shared compiler.
	for attempt := 1; attempt <= memoryEmptyExtractionRetries && len(items) == 0; attempt++ {
		deps.MapCheckpointAttempt = attempt
		common.Warn(fmt.Sprintf(
			"memory: %s extracted nothing from %s (%d rune(s), attempt %d/%d), re-reading the window",
			kind, taskID, memoryChunkRunes(chunks), attempt, memoryEmptyExtractionRetries,
		))
		outputs, err = structure.Run(ctx, deps, param, inputs)
		if err != nil {
			return nil, fmt.Errorf("%w: pipeline %s: %w", errMemoryChatCall, kind, err)
		}
		items = memoryItemsFromProducts(outputs.Products, kind, taskID, clock.at, memoryScopeContext(mem), windowSources)
	}
	return items, nil
}

const (
	// memoryEmptyExtractionRetries bounds the re-reads of one window whose
	// extraction came back empty. Two is enough to recover the measured cases
	// without turning a genuinely empty window into an unbounded loop.
	memoryEmptyExtractionRetries = 2
	// memoryWindowMinRunes is the amount of dialogue below which an empty
	// extraction is taken at face value. A greeting exchange carries nothing
	// worth remembering, and re-reading it would pay twice for the same answer.
	memoryWindowMinRunes = 200
)

// memoryChunkRunes is the dialogue volume of one window.
func memoryChunkRunes(chunks []kccommon.Chunk) int {
	total := 0
	for _, chunk := range chunks {
		total += utf8.RuneCountInString(strings.TrimSpace(memoryChunkText(chunk)))
	}
	return total
}

// memoryChunksHaveSubstance reports whether a window carries enough dialogue
// that an empty extraction is a miss rather than the correct answer.
func memoryChunksHaveSubstance(chunks []kccommon.Chunk) bool {
	return memoryChunkRunes(chunks) >= memoryWindowMinRunes
}

func memoryChunkText(chunk kccommon.Chunk) string {
	if text := strings.TrimSpace(chunk.Content); text != "" {
		return text
	}
	return chunk.Text
}

// memoryItemsFromProducts turns compiled rows into memory items.
func memoryItemsFromProducts(products []kccommon.Product, kind, taskID string, conversationAt time.Time, context string, windowSources map[string]memoryFactSource) []extractedMemory {
	items := make([]extractedMemory, 0, len(products))
	for _, product := range products {
		payload := map[string]any{}
		if err := json.Unmarshal([]byte(product.Content), &payload); err != nil || payload == nil {
			continue
		}
		if item, ok := memoryFactRow(payload, conversationAt, context); ok {
			for _, id := range kccommon.MetaStringSlice(product.Meta, "source_chunk_ids") {
				if source, exists := windowSources[id]; exists {
					// Only label the model's description as a quotation when it is
					// actually present in this window. The offsets always locate the
					// complete original window when the description is a paraphrase.
					if item.Meta.Evidence != "" && strings.Contains(source.windowText, item.Meta.Evidence) {
						source.Evidence = item.Meta.Evidence
						if strings.Count(source.windowText, item.Meta.Evidence) == 1 {
							start := source.StartByte + strings.Index(source.windowText, item.Meta.Evidence)
							end := start + len(item.Meta.Evidence)
							for _, turn := range source.turnSpans {
								if turn.start < end && start < turn.end {
									source.EvidenceTurnNumbers = append(source.EvidenceTurnNumbers, turn.number)
								}
							}
						}
					}
					source.windowText = ""
					source.turnSpans = nil
					item.Meta.Sources = append(item.Meta.Sources, source)
				}
			}
			items = append(items, item)
		}
	}
	if len(items) > 0 {
		common.Info(fmt.Sprintf("memory: %s compiled %d item(s) for task %s", kind, len(items), taskID))
	}
	return items
}

// memoryFactRow reads one fact: `name` is the statement, and the temporal and
// classification fields are the template's output_fields.
//
// The row's searchable text is built the way hindsight stores a fact:
// "what | When: ... | Where: ... | Involving: ... | why". Both the embedding and
// the full-text index are produced from this one string by the tokenizer, so
// dropping the when/where/participant facets would leave a query that names a
// time, a place or a participant unable to reach the row. fact_kind stays prompt
// scaffolding: it only decides whether the window is parsed.
//
// occurred_start/occurred_end are the event's own window and are stored as such;
// invalid_at belongs to the consolidation pass alone (a superseded statement),
// never to the extractor. `description` (the source-grounded evidence) stays in
// meta: hindsight keeps it out of the indexed text as well.
func memoryFactRow(payload map[string]any, conversationAt time.Time, context string) (extractedMemory, bool) {
	statement := strings.TrimSpace(anyStringValue(payload["name"]))
	if statement == "" {
		statement = strings.TrimSpace(anyStringValue(payload["what"]))
	}
	if statement == "" {
		return extractedMemory{}, false
	}
	factType := strings.ToLower(strings.TrimSpace(anyStringValue(payload["fact_type"])))
	factKind := strings.ToLower(strings.TrimSpace(anyStringValue(payload["fact_kind"])))
	occurredStart, _ := normalizeMemoryTime(anyStringValue(payload["occurred_start"]))
	occurredEnd, _ := normalizeMemoryTime(anyStringValue(payload["occurred_end"]))
	entities := anyStringList(payload["entities"])
	content := memoryFactText(statement, payload, entities)
	// A date the row itself states is a fact about when it happened, and the
	// model often writes it into `when` without filling occurred_start. Reading
	// it back deterministically keeps a "when did X happen" question reachable
	// when the model only described the day. It runs for any fact that names a
	// day; a preference with no date stays undated.
	timeSource := ""
	if occurredStart != "" {
		timeSource = memoryTimeSourceModel
	}
	if occurredStart == "" {
		if start, end, ok := parseMemoryStatedWindow(anyStringValue(payload["when"]), conversationAt); ok {
			occurredStart, occurredEnd = start, end
			timeSource = memoryTimeSourceStated
		}
	}
	// An event whose window the model left empty is not an event without a
	// date: hindsight fills it from the row's own text (relative expressions
	// against the turn's date) before storing, and a row with no window is
	// unreachable for every "when did this happen" question afterwards. The
	// inference only ever runs for fact_kind=event, so a preference or a trait
	// is never given a date it does not have.
	if factKind == "event" {
		if occurredStart == "" {
			if inferred := inferMemoryOccurredStart(content, conversationAt); inferred != "" {
				occurredStart = inferred
				timeSource = memoryTimeSourceRelative
			}
		}
		// A point event spans the instant it happened, so the window closes on
		// the same date when the model named only a start.
		if occurredEnd == "" && occurredStart != "" {
			occurredEnd = occurredStart
		}
	}
	return extractedMemory{
		MessageType:   "memory_facts",
		Content:       content,
		ValidAt:       occurredStart,
		OccurredStart: occurredStart,
		OccurredEnd:   occurredEnd,
		Meta: memoryRowMeta{
			Context:    context,
			FactType:   factType,
			FactKind:   factKind,
			Entities:   entities,
			Evidence:   strings.TrimSpace(anyStringValue(payload["description"])),
			EntityKeys: entityKeysOf(entities),
			CausedBy:   anyStringList(payload["caused_by"]),
			TimeSource: timeSource,
		},
	}, true
}

// memoryOccurredStartPatterns maps a relative expression to the day offset it
// stands for. It is hindsight's `_infer_temporal_date` list, kept in its order:
// the phrases are tried in this order, and the first match wins.
var memoryOccurredStartPatterns = []struct {
	pattern *regexp.Regexp
	days    int
}{
	{regexp.MustCompile(`\blast night\b`), -1},
	{regexp.MustCompile(`\byesterday\b`), -1},
	{regexp.MustCompile(`\btoday\b`), 0},
	{regexp.MustCompile(`\bthis morning\b`), 0},
	{regexp.MustCompile(`\bthis afternoon\b`), 0},
	{regexp.MustCompile(`\bthis evening\b`), 0},
	{regexp.MustCompile(`\btonigh?t\b`), 0},
	{regexp.MustCompile(`\btomorrow\b`), 1},
	{regexp.MustCompile(`\blast week\b`), -7},
	{regexp.MustCompile(`\bthis week\b`), 0},
	{regexp.MustCompile(`\bnext week\b`), 7},
	{regexp.MustCompile(`\blast month\b`), -30},
	{regexp.MustCompile(`\bthis month\b`), 0},
	{regexp.MustCompile(`\bnext month\b`), 30},
	{regexp.MustCompile(`昨晚`), -1},
	{regexp.MustCompile(`昨天`), -1},
	{regexp.MustCompile(`今天`), 0},
	{regexp.MustCompile(`今早`), 0},
	{regexp.MustCompile(`今晚`), 0},
	{regexp.MustCompile(`明天`), 1},
	{regexp.MustCompile(`上周`), -7},
	{regexp.MustCompile(`本周`), 0},
	{regexp.MustCompile(`下周`), 7},
	{regexp.MustCompile(`上个月`), -30},
	{regexp.MustCompile(`本月`), 0},
	{regexp.MustCompile(`下个月`), 30},
}

// inferMemoryOccurredStart fills an event's missing window from the row's own
// text: hindsight's `_infer_temporal_date`, which resolves a relative expression
// against the turn's date and stores midnight of that day.
//
// It exists because the template asks the model to resolve relative dates, and
// a model that skips the field leaves the row undated — which is not a gap the
// reader can repair, since the conversation it was relative to is gone. The
// result is a date only when the text names one; nothing is invented.
func inferMemoryOccurredStart(text string, conversationAt time.Time) string {
	if conversationAt.IsZero() || strings.TrimSpace(text) == "" {
		return ""
	}
	lower := strings.ToLower(text)
	for _, candidate := range memoryOccurredStartPatterns {
		if candidate.pattern.MatchString(lower) {
			day := conversationAt.AddDate(0, 0, candidate.days)
			return time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location()).Format(memoryTimeLayout)
		}
	}
	return ""
}

// memoryFactText renders the searchable text of one fact: the statement, then
// the labelled when/where/participant facets, then why. The shape is hindsight's
// `what | When: ... | Where: ... | Involving: ... | why`: the labels keep a
// facet from reading as part of the statement, and the participants ride in
// `Involving:` instead of a trailing `[names]` block, which the lexical index
// tokenised as one glued word. Empty and "N/A" facets are skipped so they do not
// become noise tokens.
func memoryFactText(statement string, payload map[string]any, entities []string) string {
	parts := []string{statement}
	for _, facet := range []struct {
		field string
		label string
	}{
		{"when", "When: "},
		{"where", "Where: "},
	} {
		value := strings.TrimSpace(anyStringValue(payload[facet.field]))
		if value == "" || strings.EqualFold(value, "n/a") || value == "-" {
			continue
		}
		parts = append(parts, facet.label+value)
	}
	// who names the participants with their relationship ("Emily (user's
	// roommate)"), entities name what the statement is about; the union keeps
	// both without repeating a name.
	var involved []string
	if who := strings.TrimSpace(anyStringValue(payload["who"])); who != "" && !strings.EqualFold(who, "n/a") && who != "-" {
		involved = append(involved, who)
	}
	involved = append(involved, entities...)
	if names := memoryFactEntityNames(involved); len(names) > 0 {
		parts = append(parts, "Involving: "+strings.Join(names, ", "))
	}
	if why := strings.TrimSpace(anyStringValue(payload["why"])); why != "" && !strings.EqualFold(why, "n/a") && why != "-" {
		parts = append(parts, why)
	}
	return strings.Join(parts, " | ")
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
	seen := make(map[string]int, len(items))
	for _, item := range items {
		if utf8.RuneCountInString(normalizeFactText(item.Content)) < 2 {
			continue
		}
		// The window is part of an event's identity: the same statement raised
		// on two dates ("standup on Monday" / "standup on Friday") is two rows,
		// and dropping the date from the key lost the second one.
		key := factKey(item.MessageType, item.Content) + "\x00" + item.OccurredStart + "\x00" + item.OccurredEnd
		if index, duplicate := seen[key]; duplicate {
			out[index].Meta.Sources = append(out[index].Meta.Sources, item.Meta.Sources...)
			continue
		}
		seen[key] = len(out)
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
