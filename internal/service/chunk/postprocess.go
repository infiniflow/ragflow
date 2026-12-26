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

package chunk

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/pipeline"
	"ragflow/internal/service"

	"gorm.io/gorm"
)

// This file is the shared "post-chunker" stage used by both the API server's
// asynchronous chunk edit/add path and the ingestor pipeline. It resolves the
// nodes downstream of a document's chunker from the pipeline DSL, runs them in
// order (Extractor -> Tokenizer, Compiler deliberately excluded), and merges
// the produced derived fields back into the engine rows. Keeping this logic in
// one place is what makes the two callers agree on field names and ordering.

// PostChunkNode is one resolved post-chunker node to execute.
type PostChunkNode struct {
	ID     string // component instance id in the DSL (cpnID), e.g. Extractor:AutoExtractDefault
	Name   string
	Params map[string]any
}

// PostChunkRequest carries the inputs shared by API and ingestor callers.
type PostChunkRequest struct {
	DSL       entity.JSONMap
	TenantID  string
	DatasetID string
	DocName   string
	Language  string
	// ComponentParams carries the document's effective per-component params
	// (DSL defaults overlaid with doc.ParserConfig), keyed by cpnID. When nil,
	// the DSL node params are used as-is.
	ComponentParams entity.JSONMap
}

type postChunkComponentFactory func(name string, params map[string]any) (runtime.Component, error)

type dslComponent struct {
	Upstream   []string `json:"upstream"`
	Downstream []string `json:"downstream"`
	Obj        struct {
		ComponentName string         `json:"component_name"`
		Params        map[string]any `json:"params"`
	} `json:"obj"`
}

type parsedDSL struct {
	Components map[string]dslComponent `json:"components"`
}

// ResolvePostChunkNodes parses the pipeline DSL and returns the nodes that run
// after the chunker, in execution order. Compiler nodes are never returned:
// wiki compilation is a separate, asynchronous concern and must not run here.
func ResolvePostChunkNodes(dsl entity.JSONMap) ([]PostChunkNode, error) {
	if len(dsl) == 0 {
		return nil, fmt.Errorf("post-process: empty pipeline DSL")
	}
	raw, err := json.Marshal(dsl)
	if err != nil {
		return nil, fmt.Errorf("post-process: encode DSL: %w", err)
	}
	var parsed parsedDSL
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("post-process: decode DSL: %w", err)
	}
	if len(parsed.Components) == 0 {
		return nil, fmt.Errorf("post-process: DSL has no components")
	}

	// Locate the chunker node: the one whose component name is a chunker and
	// that has a downstream edge. Walking downstream from it keeps the order
	// authored in the pipeline rather than Go map iteration order.
	var start string
	for id, comp := range parsed.Components {
		if common.IsComponentKey(id) && isChunkerName(comp.Obj.ComponentName) && len(comp.Downstream) > 0 {
			start = id
			break
		}
	}
	if start == "" {
		return nil, fmt.Errorf("post-process: DSL has no chunker with downstream nodes")
	}

	// Collect nodes reachable from the chunker (Compiler is traversed but not
	// executed). Only reachable nodes are valid post-chunker stages; an
	// unconnected Tokenizer is a broken pipeline, not something to run via a
	// map-order fallback.
	// BFS discovery order is the authored downstream order. Keep it in a slice
	// as well as the map: ranging the map directly made node order depend on Go's
	// randomized map iteration, so the same pipeline could derive different
	// fields across runs.
	reachable := map[string]dslComponent{}
	order := make([]string, 0, 2)
	visited := map[string]bool{start: true}
	queue := append([]string(nil), parsed.Components[start].Downstream...)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if visited[id] {
			continue
		}
		visited[id] = true
		comp, ok := parsed.Components[id]
		if !ok {
			continue
		}
		reachable[id] = comp
		order = append(order, id)
		queue = append(queue, comp.Downstream...)
	}

	// Emit Extractors first, then Tokenizers. The Tokenizer's embedding input
	// can depend on fields the Extractor produces, so declaration order in the
	// Downstream list must not let a Tokenizer run before its Extractor. Within
	// each group, keep the authored BFS discovery order.
	nodes := make([]PostChunkNode, 0, len(order))
	for _, wantExtractor := range []bool{true, false} {
		for _, id := range order {
			comp := reachable[id]
			isExtractor := comp.Obj.ComponentName == common.ComponentNameExtractor
			isTokenizer := comp.Obj.ComponentName == common.ComponentNameTokenizer
			if wantExtractor != isExtractor {
				continue
			}
			if !isExtractor && !isTokenizer {
				continue
			}
			nodes = append(nodes, PostChunkNode{ID: id, Name: comp.Obj.ComponentName, Params: copyParams(comp.Obj.Params)})
		}
	}
	if !containsNode(nodes, common.ComponentNameTokenizer) {
		return nil, fmt.Errorf("post-process: DSL has no reachable Tokenizer node")
	}
	return nodes, nil
}

// checkChunkEditableDSL verifies that a document's pipeline can run the
// post-chunker derivation a manual add/edit needs. A manual write resolves the
// DSL and runs its Extractor/Tokenizer chain; with no reachable Tokenizer the
// background write would fail deterministically after the request was already
// acknowledged. The precheck calls this so the rejection reaches the caller
// synchronously. It loads the DSL through the same seam and entry point used
// by deriveFieldsFromDSL, keeping the foreground and background views aligned.
func (s *ChunkService) checkChunkEditableDSL(ctx context.Context, doc *entity.Document) error {
	if doc == nil {
		return fmt.Errorf("post-process: document is nil")
	}
	loadDSL := s.loadPipelineDSLFunc
	if loadDSL == nil {
		loadDSL = service.LoadPipelineDSL
	}
	selection := service.CurrentSelection(doc.ParserID, doc.PipelineID)
	var dslJSON []byte
	var err error
	if selection.IsPipeline() {
		pid := selection.PipelineID
		dslJSON, err = loadDSL(ctx, true, doc.ParserID, &pid, doc.PipelineVersionID)
	} else {
		dslJSON, err = loadDSL(ctx, false, doc.ParserID, nil, nil)
	}
	if err != nil {
		return fmt.Errorf("post-process: load DSL: %w", err)
	}
	dsl := make(entity.JSONMap)
	if err := json.Unmarshal(dslJSON, &dsl); err != nil {
		return fmt.Errorf("post-process: decode DSL: %w", err)
	}
	if _, err := ResolvePostChunkNodes(dsl); err != nil {
		return err
	}
	return nil
}

func isChunkerName(name string) bool {
	return strings.HasSuffix(name, "Chunker")
}

func containsNode(nodes []PostChunkNode, name string) bool {
	for _, n := range nodes {
		if n.Name == name {
			return true
		}
	}
	return false
}

func copyParams(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// ProjectEngineRowToChunk converts an engine row into the shape a component
// expects: "text" carries the body, "keywords"/"questions" carry the stored
// term lists. Engine-only columns that
// the components do not consume are dropped: the engine stores some of them
// in shapes (e.g. scalar top_int) that ChunkDoc cannot decode, so carrying
// them into a component would fail the input decode. Engine fields are
// preserved on the original row and restored by MergeChunkIntoEngineRow.
func ProjectEngineRowToChunk(row map[string]any) map[string]any {
	out := make(map[string]any, 8)
	// Identity and content the components need.
	for k, v := range row {
		if componentInputField(k) {
			out[k] = v
		}
	}
	out["text"] = engineText(row)
	if id := entity.SourceImageID(row); id != "" {
		extra := cloneChunkExtra(row["extra"])
		extra["source_image_id"] = id
		out["extra"] = extra
	}
	// The Extractor's skip check looks for the keys themselves, so only feed
	// keywords/questions the caller explicitly supplied. A stale stored value
	// must not trip the skip check and block re-derivation from the new body;
	// equally, setting the key to nil would also trip it, so omit the key
	// entirely when the field is absent.
	if v, ok := row["important_kwd"]; ok {
		out["keywords"] = stringListValue(v)
	}
	if v, ok := row["question_kwd"]; ok {
		out["questions"] = stringListValue(v)
	}
	return out
}

func cloneChunkExtra(value any) map[string]any {
	var extra map[string]any
	switch value := value.(type) {
	case map[string]any:
		extra = value
	case entity.JSONMap:
		extra = map[string]any(value)
	case string:
		_ = json.Unmarshal([]byte(value), &extra)
	case []byte:
		_ = json.Unmarshal(value, &extra)
	}
	if extra == nil {
		return map[string]any{}
	}
	return maps.Clone(extra)
}

// componentInputField reports whether an engine column is safe and useful to
// hand to an ingestion component. Geometry/ordering/visibility columns are
// engine-owned (see isEngineOwned) and are excluded; so are stale derived
// columns that the components recompute.
func componentInputField(key string) bool {
	switch key {
	case "id", "docnm_kwd", "doc_type_kwd", "img_id",
		"summary", "extra", "content_ltks", "content_sm_ltks",
		"title_tks", "title_sm_tks":
		return true
	}
	// Vector columns are re-derived by the Tokenizer. An engine vector is not
	// component input (and in ES can be a string that ChunkDoc cannot decode),
	// so it is deliberately excluded here. isDerivedColumn still recognizes
	// vector fields so the freshly computed vector is written back.
	return false
}

func engineText(row map[string]any) string {
	if s, ok := row["content_with_weight"].(string); ok {
		return s
	}
	if s, ok := row["text"].(string); ok {
		return s
	}
	return ""
}

func stringListValue(v any) []string {
	switch typed := v.(type) {
	case []string:
		out := make([]string, len(typed))
		copy(out, typed)
		return out
	case []interface{}:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// MergeChunkIntoEngineRow applies the derived fields a component produced onto
// the original engine row. Engine-owned columns (identity, scope, ordering,
// geometry, visibility, timing) are deliberately NOT copied from the component
// output, even when present there, so a component can never overwrite them.
func MergeChunkIntoEngineRow(original, processed map[string]any) map[string]any {
	out := make(map[string]any, len(original)+len(processed))
	for k, v := range original {
		// Vectors are always re-derived by the Tokenizer. Carrying an engine
		// vector over from the original would leave stale text/vector pairs
		// when the current pipeline does not embed.
		if common.IsVectorColumn(k) {
			continue
		}
		out[k] = v
	}
	for k, v := range processed {
		if isEngineOwned(k) {
			continue
		}
		if k == "text" {
			out["content_with_weight"] = v
			continue
		}
		out[k] = v
	}
	return out
}

func isEngineOwned(key string) bool {
	switch key {
	case "id", "doc_id", "kb_id", "chunk_order_int", "position_int", "page_num_int",
		"top_int", "available_int", "create_time", "create_timestamp_flt", "img_id",
		"doc_type_kwd", "pagerank_fea", "tag_kwd", "docnm_kwd":
		return true
	}
	return false
}

// runPostChunkNodes executes the resolved nodes over the given engine rows.
// Each node receives the previous node's output chunks, so an Extractor's
// produced fields (keywords/questions/summary) are visible to the Tokenizer's
// embedding input. The factory is injected so both callers share one code path
// while tests can substitute stubs.
func runPostChunkNodes(
	ctx context.Context,
	db *gorm.DB,
	req PostChunkRequest,
	rows []map[string]any,
	factory postChunkComponentFactory,
	direct component.PostChunkDirectFunc,
) ([]map[string]any, error) {
	if len(rows) == 0 {
		return rows, nil
	}
	nodes, err := ResolvePostChunkNodes(req.DSL)
	if err != nil {
		return nil, err
	}
	// Apply the document's effective component params (DSL defaults overlaid
	// with doc.ParserConfig) so an edit honors the same settings as a parse.
	if req.ComponentParams != nil {
		for i := range nodes {
			if over, ok := req.ComponentParams[nodes[i].ID].(map[string]any); ok {
				merged := make(map[string]any, len(nodes[i].Params)+len(over))
				for k, v := range nodes[i].Params {
					merged[k] = v
				}
				for k, v := range over {
					merged[k] = v
				}
				nodes[i].Params = merged
			}
		}
	}

	chunks := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		chunks = append(chunks, ProjectEngineRowToChunk(row))
	}

	inputs := map[string]any{
		"tenant_id":     req.TenantID,
		"kb_id":         req.DatasetID,
		"name":          req.DocName,
		"lang":          req.Language,
		"output_format": "chunks",
		"chunks":        chunks,
	}

	for _, node := range nodes {
		var out map[string]any
		if node.Name == common.ComponentNameExtractor {
			// Extractor runs through the explicit-param executor: TenantID,
			// LLMID and DSL params travel as named fields, never hidden in a
			// CanvasState on the context (the bug that made real LLM-backed
			// extraction silently fail). No progress windows / cache warmup.
			llmID, _ := node.Params["llm_id"].(string)
			out, err = direct(ctx, component.PostChunkDirectRequest{
				DB:              db,
				TenantID:        req.TenantID,
				LLMID:           llmID,
				Lang:            req.Language,
				ExtractorParams: node.Params,
				Chunks:          chunks,
			})
			if err != nil {
				return nil, fmt.Errorf("post-process: %s: %w", node.Name, err)
			}
		} else {
			comp, buildErr := factory(node.Name, node.Params)
			if buildErr != nil {
				return nil, fmt.Errorf("post-process: build %s: %w", node.Name, buildErr)
			}
			if tokenizer, ok := comp.(*component.TokenizerComponent); ok {
				out, err = tokenizer.InvokeForEdit(ctx, inputs)
			} else {
				out, err = comp.Invoke(ctx, db, inputs)
			}
			if err != nil {
				return nil, fmt.Errorf("post-process: %s: %w", node.Name, err)
			}
		}
		outChunks, ok := chunkOutput(out)
		if !ok {
			return nil, fmt.Errorf("post-process: %s returned no chunks", node.Name)
		}
		if len(outChunks) != len(chunks) {
			return nil, fmt.Errorf("post-process: %s returned %d chunks, want %d", node.Name, len(outChunks), len(chunks))
		}
		next := make([]map[string]any, 0, len(chunks))
		for i := range chunks {
			next = append(next, mergeComponentChunk(chunks[i], outChunks[i]))
		}
		chunks = next
		inputs["chunks"] = chunks
	}

	result := make([]map[string]any, 0, len(rows))
	for i, row := range rows {
		result = append(result, MergeChunkIntoEngineRow(row, chunks[i]))
	}
	return result, nil
}

func chunkOutput(out map[string]any) ([]map[string]any, bool) {
	if out == nil {
		return nil, false
	}
	raw, ok := out["chunks"]
	if !ok {
		return nil, false
	}
	switch typed := raw.(type) {
	case []map[string]any:
		return typed, true
	case []any:
		result := make([]map[string]any, 0, len(typed))
		for _, item := range typed {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, false
			}
			result = append(result, m)
		}
		return result, true
	default:
		return nil, false
	}
}

func mergeComponentChunk(previous, produced map[string]any) map[string]any {
	out := make(map[string]any, len(previous)+len(produced))
	for k, v := range previous {
		out[k] = v
	}
	for k, v := range produced {
		out[k] = v
	}
	return out
}

// defaultPostChunkComponentFactory resolves a component from the shared runtime
// registry — the same factory the ingestor canvas uses. This is the seam that
// makes API and ingestor run identical Extractor/Tokenizer implementations.
func defaultPostChunkComponentFactory(name string, params map[string]any) (runtime.Component, error) {
	factory, _, _, ok := runtime.DefaultRegistry.Lookup(name)
	if !ok {
		return nil, fmt.Errorf("post-process: component %q is not registered", name)
	}
	return factory(name, params)
}

// deriveFieldsFromDSL is the production implementation of the derived-field
// seam. It runs the document's post-chunker node chain (the same logic the
// ingestor uses) on the row being written and copies the derived columns back
// into the update dict. Both BuiltIn (parser_id) and custom-canvas
// (pipeline_id) documents are supported through the shared LoadPipelineDSL
// entry point, so an edit re-derives fields the same way the parse did.
func (s *ChunkService) deriveFieldsFromDSL(
	ctx context.Context,
	doc *entity.Document,
	kb *entity.Knowledgebase,
	language string,
	d, existing map[string]interface{},
) error {
	if doc == nil {
		return fmt.Errorf("post-process: document is nil")
	}
	if kb == nil {
		return fmt.Errorf("post-process: knowledgebase is nil")
	}

	// Load the DSL through the same entry point the ingestion pipeline uses:
	// BuiltIn documents carry a parser_id (embedded DSL), custom-canvas ones a
	// pipeline_id (canvas DSL), optionally pinned to a specific version.
	loadDSL := s.loadPipelineDSLFunc
	if loadDSL == nil {
		loadDSL = service.LoadPipelineDSL
	}
	selection := service.CurrentSelection(doc.ParserID, doc.PipelineID)
	var dslJSON []byte
	var err error
	if selection.IsPipeline() {
		pid := selection.PipelineID
		dslJSON, err = loadDSL(ctx, true, doc.ParserID, &pid, doc.PipelineVersionID)
	} else {
		dslJSON, err = loadDSL(ctx, false, doc.ParserID, nil, nil)
	}
	if err != nil {
		return fmt.Errorf("post-process: load DSL: %w", err)
	}
	dsl := make(entity.JSONMap)
	if err := json.Unmarshal(dslJSON, &dsl); err != nil {
		return fmt.Errorf("post-process: decode DSL: %w", err)
	}
	factory := s.postChunkFactoryFunc
	if factory == nil {
		factory = defaultPostChunkComponentFactory
	}
	direct := s.postChunkDirectFunc
	if direct == nil {
		direct = component.RunPostChunkDirect
	}

	// Merge the document's component-scoped overrides onto the DSL defaults,
	// exactly as the parse path does, so edits honor customized settings.
	var componentParams entity.JSONMap
	if len(doc.ParserConfig) > 0 {
		merged, err := pipeline.BuildParserConfig(dslJSON, doc.ParserConfig)
		if err != nil {
			return fmt.Errorf("post-process: merge component params: %w", err)
		}
		componentParams = merged
	}

	docName := ""
	if doc.Name != nil {
		docName = *doc.Name
	}
	// Build the engine-shaped row from the stored row overlaid with the pending
	// update. When the body changed, stored derived columns are dropped so the
	// pipeline re-derives them from the new content; feeding the old values
	// would trip the Extractor's skip checks and freeze the pre-edit terms.
	// On a metadata-only edit the body is untouched, so those stored fields
	// stay as extractor input: their skip checks short-circuit, avoiding a
	// needless LLM call and a chat error failing the edit. Derived columns the
	// user explicitly edited (in d) are overlaid below and always win. Only
	// derived columns are copied back; engine-owned fields stay put.
	bodyChanged := chunkContentChanged(existing, d)
	if !bodyChanged {
		// No body change and no explicitly edited derived field: the stored
		// derived values (keywords/questions/summary/tags/tokens/vector) are
		// still valid. Skip the post-chunker entirely — running it would make a
		// needless LLM call, and the tagger (which has no skip check) could
		// overwrite a previously manual tag edit. Engine-owned fields such as
		// content_with_weight (always present), available_int, position_int and
		// tag_kwd are not derived columns and do not require re-derivation.
		needsDerive := false
		for k := range d {
			if isDerivedColumn(k) {
				needsDerive = true
				break
			}
		}
		if !needsDerive {
			return nil
		}
	}
	row := make(map[string]any, len(existing)+len(d))
	for k, v := range existing {
		if bodyChanged && isDerivedColumn(k) {
			if k == "extra" && entity.SourceImageID(existing) != "" {
				row[k] = v
			}
			continue
		}
		row[k] = v
	}
	for k, v := range d {
		row[k] = v
	}
	if !bodyChanged {
		// An unchanged body must not re-extract. A stored derived column can be
		// absent entirely (an earlier empty extraction wrote no column), and a
		// missing key would trip the Extractor's skip check into a needless LLM
		// call — a chat error there would reject the edit.
		for _, key := range []string{"important_kwd", "question_kwd", "summary"} {
			if _, exists := row[key]; !exists {
				row[key] = "" // stringListValue("") -> []; "" skips summary too
			}
		}
	}
	updated, err := runPostChunkNodes(ctx, dao.DB, PostChunkRequest{
		DSL: dsl, TenantID: kb.TenantID, DatasetID: kb.ID, DocName: docName, Language: language,
		ComponentParams: componentParams,
	}, []map[string]any{row}, factory, direct)
	if err != nil {
		return err
	}
	if len(updated) != 1 {
		return fmt.Errorf("post-process: unexpected row count %d", len(updated))
	}
	// A metadata edit may finish after another server changed the text.
	// Only write tokens for submitted terms and vectors that use those
	// terms. In particular, Infinity also maps content_ltks to the body.
	_, keywords := d["important_kwd"]
	_, questions := d["question_kwd"]
	// A configuration change can remove an input from the new tokenizer
	// while the stored vector still represents that input.
	embedTerms := !bodyChanged && (keywords || questions) &&
		(embeddingUsesEditedTerms(existing["extra"], keywords, questions) ||
			embeddingUsesEditedTerms(updated[0]["extra"], keywords, questions))
	for key, value := range updated[0] {
		if !isDerivedColumn(key) {
			continue
		}
		if !bodyChanged {
			termTokens := (keywords && key == "important_tks") || (questions && key == "question_tks")
			termVector := embedTerms && (key == "extra" || common.IsVectorColumn(key))
			if !termTokens && !termVector {
				continue
			}
		}
		// d is assembled only from fields the caller explicitly submitted.
		// A derived column already in d is a user edit, not a stale value to
		// be recomputed from the pipeline; copying the derived value over it
		// would silently revert what the user just saved.
		if _, edited := d[key]; edited {
			continue
		}
		d[key] = value
	}
	// On a body change the stored derived columns were dropped from the input
	// row. If the pipeline then produced no replacement for one of them, the
	// partial engine update would otherwise keep the stale stored value. Clear
	// those fields explicitly so search fields follow the new body. Fields the
	// user explicitly edited (already in d), successful extractions, and term
	// fields whose extraction phase is disabled (or has no Extractor node at
	// all) win — a disabled phase never re-derived them, so their stored values
	// are still the user's current values and must be preserved. A summary and
	// full-text tokens describe the old body, so clear them whenever the
	// pipeline produces no replacement, including when the text was cleared.
	if bodyChanged {
		disabled, err := extractorDisabledFields(dsl, componentParams)
		if err != nil {
			return err
		}
		for _, field := range []struct {
			key   string
			empty any
		}{
			{"important_kwd", []string{}},
			{"question_kwd", []string{}},
			{"summary", ""},
			{"content_ltks", ""},
			{"content_sm_ltks", ""},
			{common.TAG_FLD, map[string]float64{}},
		} {
			if _, edited := d[field.key]; edited {
				continue
			}
			if field.key != "summary" && disabled[field.key] {
				continue
			}
			if _, fresh := updated[0][field.key]; !fresh {
				d[field.key] = field.empty
			}
		}
	}
	// The Tokenizer emits no *_tks column for no terms. Whenever a list field
	// ends up present-but-empty (user-cleared or cleared above), clear its token
	// column too; otherwise the deleted terms keep ranking for the chunk.
	for _, field := range []struct{ list, tokens string }{
		{"important_kwd", "important_tks"},
		{"question_kwd", "question_tks"},
	} {
		if raw, ok := d[field.list]; ok && len(stringListValue(raw)) == 0 {
			d[field.tokens] = ""
		}
	}
	// Clearing the text or the last embedded term can leave nothing to
	// embed. A partial update must explicitly retire the old vector. The
	// engine vector lives in existing (the stored row), not in d (the edit
	// dict), so iterate existing and write an explicit null clear — ES rejects
	// [] for dense_vector (dimension 0 vs N) but accepts null.
	if bodyChanged || embedTerms {
		for key := range existing {
			if !common.IsVectorColumn(key) {
				continue
			}
			if _, fresh := updated[0][key]; !fresh {
				d[key] = nil
			}
		}
	}
	return nil
}

// extractorDisabledFields reports which derived fields no enabled Extractor
// phase is responsible for. Such fields must not be cleared on a body change:
// the phase never re-derived them, so their stored values remain current.
// When the pipeline has no Extractor node at all (e.g. QA/table pipelines),
// every field is disabled. Enabled-state resolution is delegated to the
// component's own constructor so it stays identical to the runtime Extractor
// (including the legacy top_n>0 fallback for phases without an explicit
// "enabled" key).
func extractorDisabledFields(dsl, componentParams entity.JSONMap) (map[string]bool, error) {
	all := map[string]bool{
		"important_kwd": true,
		"question_kwd":  true,
		"summary":       true,
		common.TAG_FLD:  true,
	}
	nodes, err := ResolvePostChunkNodes(dsl)
	if err != nil {
		return nil, err
	}
	var extractorParams map[string]any
	for _, node := range nodes {
		if !common.IsExtractorComponentID(node.ID) {
			continue
		}
		extractorParams = node.Params
		if componentParams != nil {
			if over, ok := componentParams[node.ID].(map[string]any); ok {
				merged := make(map[string]any, len(extractorParams)+len(over))
				for k, v := range extractorParams {
					merged[k] = v
				}
				for k, v := range over {
					merged[k] = v
				}
				extractorParams = merged
			}
		}
		break
	}
	if extractorParams == nil {
		return all, nil
	}
	ext, err := component.NewExtractorForEdit(extractorParams)
	if err != nil {
		return nil, err
	}
	p := ext.Param
	return map[string]bool{
		"important_kwd": !p.Keywords.Enabled,
		"question_kwd":  !p.Questions.Enabled,
		"summary":       !p.Summary.Enabled,
		common.TAG_FLD:  !p.Tags.Enabled,
	}, nil
}

// A tokenizer records its input fields alongside a newly generated vector.
// An edit to a question or keyword does not replace a text-only embedding.
func embeddingUsesEditedTerms(extra any, keywords, questions bool) bool {
	input, err := types.ReadChunkEmbeddingInput(extra)
	if err != nil || input == nil {
		return false
	}
	for _, field := range input.Fields {
		if (keywords && field == "keywords") || (questions && field == "questions") {
			return true
		}
	}
	return false
}

func isDerivedColumn(key string) bool {
	switch key {
	case "content_ltks", "content_sm_ltks", "title_tks", "title_sm_tks",
		"important_tks", "question_tks", "summary", "important_kwd", "question_kwd",
		"extra", common.TAG_FLD:
		return true
	}
	return common.IsVectorColumn(key)
}
