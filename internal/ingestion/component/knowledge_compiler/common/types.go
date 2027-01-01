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

// Package common holds the shared, dependency-light foundation for the
// KnowledgeCompiler component: parameter/IO types, the in-memory product
// store, tokenization/batching helpers, the LLM chat seam, and the
// concurrency pool.
//
// It deliberately imports only the standard library plus a stable-hash
// dependency, so it (and the M1 unit tests) build without the CGO native
// libraries that other ingestion paths require.
package common

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	appcommon "ragflow/internal/common"
)

// Variant identifies which knowledge-compile strategy to run.
type Variant string

const (
	VariantStructure Variant = "structure"
	VariantWiki      Variant = "wiki"
	VariantTree      Variant = "tree"
	VariantMindmap   Variant = "mindmap"
)

// Task type labels are the values exposed by the pipeline operation log API.
// They intentionally preserve the frontend categories instead of collapsing
// every structure-based template into the internal structure variant.
const (
	TaskTypeWiki      = "Wiki"
	TaskTypeTree      = "Tree"
	TaskTypeGraph     = "Graph"
	TaskTypeMindmap   = "Mindmap"
	TaskTypePageIndex = "PageIndex"
)

// Sentinel errors.
var (
	ErrUnknownVariant = errors.New("knowledge_compiler: unknown variant")
	ErrNotImplemented = errors.New("knowledge_compiler: variant not yet implemented")
)

// Param is built from the DSL params map. The component is driven by a
// compilation template (or template group); the variant is NOT taken from the
// DSL — it is derived from the resolved template's kind at Invoke time (see
// KindToVariant).
type Param struct {
	// CompilationTemplateID selects a single compilation template directly.
	// CompilationTemplateGroupID selects a compilation-template group, which
	// resolves to one or more templates. When both are non-empty,
	// CompilationTemplateID wins (priority: id > group_id).
	CompilationTemplateID      string
	CompilationTemplateGroupID string
	// BuiltinCompilerID selects one of the compiler definitions shipped with
	// the product (the YAML files under
	// internal/ingestion/knowledge_compile/templates, named by their file stem
	// without the edition suffix).
	// It resolves through the built-in compiler seam only — never through the
	// tenant's compilation_template table — so the same id compiles the same way
	// for every tenant and cannot be shadowed by a user template of the same
	// name. Priority: builtin > template id > group id.
	BuiltinCompilerID string
	// Fields and RelationFields narrow the resolved template's entity and
	// relation field types for this run. nil keeps the section unchanged; a
	// non-nil empty list removes it; a type the template does not declare is an
	// error rather than a silently empty section. They are what lets one
	// template describe several extraction shapes while a run compiles only one
	// of them.
	Fields         []string
	RelationFields []string

	LLMID          string
	EmbeddingModel string
	ChatSettings   ChatSettings
	Language       string
	// ChunksPerBatch caps how many chunks one extraction call may carry.
	// 0 keeps the window-packed default (a batch is as large as the model
	// window allows). A caller that feeds one document section per chunk and
	// wants each section extracted on its own — memory facts, where a batch of
	// eighty windows makes the model summarise instead of extract — sets 1.
	ChunksPerBatch int
	// SimilarityThreshold defaults to 0.99 when not provided (see Defaults).
	SimilarityThreshold   float64
	EnableHistoricalDedup bool
	// Plan is the wiki mode flag derived from the template's `mode` setting:
	// entity mode means no plan (false), topic mode means plan (true).
	Plan bool
	// Extra carries arbitrary caller-provided overrides merged into the
	// resolved template config.
	Extra map[string]any

	// The following fields are resolved at runtime (not part of the DSL
	// surface) and are set by the component before dispatching to a variant:
	//
	// Variant is derived from the resolved template's kind (see KindToVariant),
	// not from the DSL.
	Variant Variant
	// TemplateID is the resolved compilation template id for the current spec
	// (the id path uses it directly; the group path resolves each child). It is
	// plumbed to the variant for stamping compilation_template_ids.
	TemplateID string
	// TemplateConfig is the resolved template's config blob (the template
	// "content"), plumbed to the variant for prompt/structure extraction.
	TemplateConfig map[string]any
	// ResolvedTemplate, when set by a run-level override, bypasses resolver
	// lookup and drives this run with the supplied template spec directly.
	ResolvedTemplate *TemplateInfo
	// MapCheckpointAttempt varies the memory MAP checkpoint key on an empty
	// extraction re-read so the retry calls the model again.
	MapCheckpointAttempt int
	// EmitCompiledProducts returns the raw compiled products alongside the
	// normal chunk output (used by the memory extraction pipeline).
	EmitCompiledProducts bool
}

// Defaults returns a Param populated with safe production fallbacks.
func (p Param) Defaults() Param {
	p.SimilarityThreshold = 0.99
	p.Extra = map[string]any{}
	return p
}

// Candidate is a historical product vector used for cross-run dedup.
type Candidate struct {
	ID     string
	Vector []float32
}

// Chunk is one upstream chunk fed to the component.
type Chunk struct {
	ID      string
	Text    string // "text" field from upstream
	Content string // "content_with_weight" field from upstream
	// Vector is the pre-computed embedding of the chunk, when the caller has
	// already embedded it. Variants reuse it instead of re-embedding; a nil
	// Vector means "not embedded yet" and the variant computes one on demand.
	Vector []float32
	Meta   map[string]any
}

// Inputs is the resolved input set passed to a variant Run.
type Inputs struct {
	Chunks               []Chunk
	DocID                string // owning document id (defaults to DatasetID when empty)
	LLMID                string
	EmbeddingModel       string
	VariantSpecific      map[string]any
	HistoricalCandidates []Candidate // optional override path (test/offline)
}

// Product is one compiled output row (schema_version=1).
type Product struct {
	ID       string
	DocID    string
	TenantID string
	Variant  Variant
	// Kind identifies the producing template's knowledge compilation kind.
	Kind string
	// TemplateID is the compilation template that produced this row.
	TemplateID string
	Content    string
	Vector     []float32
	// EmbeddedModel and EmbeddedText record the exact embedding model ID and
	// input text used to produce Vector so a downstream Tokenizer can safely
	// reuse the content vector without re-embedding identical text.
	EmbeddedModel string
	EmbeddedText  string
	ParentID      string
	Meta          map[string]any
	// Merged marks rows that already went through dataset-level dedup
	// (available_int=1, doc_id=kb). The consumer distinguishes these from the
	// per-document compiled rows (doc_id=<source doc>, available_int=0) so it can
	// KNN against only the merged set instead of re-deduping the whole KB.
	Merged bool
}

// Outputs is the result of a variant Run. All compiled products are buffered
// here; the component merges them into the upstream chunk stream.
type Outputs struct {
	Products          []Product
	DuplicatesDropped int
	AffectedPageSlugs []string
	RemovedPageSlugs  []string
	WikiActiveStates  []WikiMapActiveState
}

// ParseParam builds a Param from the DSL params map. The variant is NOT taken
// from the DSL — it is derived from the resolved template's kind at Invoke time
// via KindToVariant. At least one of builtin_compiler_id /
// compilation_template_id / compilation_template_group_id is required.
func ParseParam(m map[string]any) (Param, error) {
	p := Param{}.Defaults()
	if m == nil {
		return p, fmt.Errorf("knowledge_compiler: params required (builtin_compiler_id or compilation_template_id missing)")
	}
	if v, ok := m["compilation_template_id"].(string); ok && strings.TrimSpace(v) != "" {
		p.CompilationTemplateID = strings.TrimSpace(v)
	}
	if v, ok := m["compilation_template_group_id"].(string); ok && strings.TrimSpace(v) != "" {
		p.CompilationTemplateGroupID = strings.TrimSpace(v)
	}
	if v, ok := m["builtin_compiler_id"].(string); ok && strings.TrimSpace(v) != "" {
		p.BuiltinCompilerID = strings.TrimSpace(v)
	}
	if v, ok, err := stringListSetting(m, "fields"); err != nil {
		return p, err
	} else if ok {
		p.Fields = v
	}
	if v, ok, err := stringListSetting(m, "relation_fields"); err != nil {
		return p, err
	} else if ok {
		p.RelationFields = v
	}
	if p.BuiltinCompilerID == "" && p.CompilationTemplateID == "" && p.CompilationTemplateGroupID == "" {
		return p, fmt.Errorf("knowledge_compiler: one of 'builtin_compiler_id', 'compilation_template_id' or 'compilation_template_group_id' is required")
	}
	if v, ok := m["llm_id"].(string); ok {
		p.LLMID = v
	}
	var err error
	if p.ChatSettings.Temperature, err = optionalFloatSetting(m, "temperature", "temperatureEnabled"); err != nil {
		return p, err
	}
	if p.ChatSettings.TopP, err = optionalFloatSetting(m, "top_p", "topPEnabled"); err != nil {
		return p, err
	}
	if p.ChatSettings.PresencePenalty, err = optionalFloatSetting(m, "presence_penalty", "presencePenaltyEnabled"); err != nil {
		return p, err
	}
	if p.ChatSettings.FrequencyPenalty, err = optionalFloatSetting(m, "frequency_penalty", "frequencyPenaltyEnabled"); err != nil {
		return p, err
	}
	if p.ChatSettings.MaxTokens, err = optionalIntSetting(m, "max_tokens", "maxTokensEnabled"); err != nil {
		return p, err
	}
	if raw, ok := m["thinking"]; ok && raw != nil {
		thinking, valid := raw.(string)
		if !valid {
			return p, fmt.Errorf("knowledge_compiler: thinking must be a string")
		}
		switch strings.TrimSpace(thinking) {
		case "enabled":
			p.ChatSettings.Thinking = new(true)
			p.ChatSettings.ThinkingSet = true
		case "", "default", "disabled":
			p.ChatSettings.Thinking = new(false)
			p.ChatSettings.ThinkingSet = true
		default:
			return p, fmt.Errorf("knowledge_compiler: unsupported thinking setting %q", thinking)
		}
	}
	if v, ok := m["embedding_model"].(string); ok {
		p.EmbeddingModel = v
	}
	if v, ok := m["language"].(string); ok {
		p.Language = v
	}
	if v, ok := m["similarity_threshold"].(float64); ok {
		p.SimilarityThreshold = v
	}
	if v, ok := m["enable_historical_dedup"].(bool); ok {
		p.EnableHistoricalDedup = v
	}
	if raw, ok := m["extra"].(map[string]any); ok {
		p.Extra = raw
	}
	if raw, ok := m["chunks_per_batch"]; ok && raw != nil {
		value, ok := numericValue(raw)
		if !ok || value < 0 || math.Trunc(value) != value {
			return p, fmt.Errorf("knowledge_compiler: chunks_per_batch must be a non-negative integer")
		}
		p.ChunksPerBatch = int(value)
	}
	if raw, ok := m["map_checkpoint_attempt"]; ok && raw != nil {
		value, ok := numericValue(raw)
		if !ok || value < 0 || math.Trunc(value) != value {
			return p, fmt.Errorf("knowledge_compiler: map_checkpoint_attempt must be a non-negative integer")
		}
		p.MapCheckpointAttempt = int(value)
	}
	if v, ok := m["emit_compiled_products"].(bool); ok {
		p.EmitCompiledProducts = v
	}
	if raw, ok := m["resolved_template"]; ok && raw != nil {
		switch value := raw.(type) {
		case TemplateInfo:
			copied := value
			p.ResolvedTemplate = &copied
		case *TemplateInfo:
			if value != nil {
				copied := *value
				p.ResolvedTemplate = &copied
			}
		}
	}
	return p, nil
}

func optionalFloatSetting(params map[string]any, key, enabledKey string) (*float64, error) {
	if !settingEnabled(params, enabledKey) {
		return nil, nil
	}
	raw, ok := params[key]
	if !ok {
		return nil, nil
	}
	value, ok := numericValue(raw)
	if !ok {
		return nil, fmt.Errorf("knowledge_compiler: %s must be numeric", key)
	}
	return &value, nil
}

func optionalIntSetting(params map[string]any, key, enabledKey string) (*int, error) {
	if !settingEnabled(params, enabledKey) {
		return nil, nil
	}
	raw, ok := params[key]
	if !ok {
		return nil, nil
	}
	value, ok := numericValue(raw)
	maxInt := int(^uint(0) >> 1)
	if !ok || math.Trunc(value) != value || value <= 0 || value >= float64(maxInt) {
		return nil, fmt.Errorf("knowledge_compiler: %s must be a positive integer", key)
	}
	intValue := int(value)
	return &intValue, nil
}

// stringListSetting reads a string-list DSL setting such as fields /
// relation_fields. The boolean reports whether the key was configured at all,
// because "absent" (leave the template section alone) and "an empty list"
// (remove the section) are different instructions. A single string is accepted
// as a one-element list; a blank string means "not configured" so an emptied
// form input does not silently delete a section.
func stringListSetting(params map[string]any, key string) ([]string, bool, error) {
	raw, exists := params[key]
	if !exists || raw == nil {
		return nil, false, nil
	}
	switch v := raw.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return nil, false, nil
		}
		return []string{trimmed}, true, nil
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out, true, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, false, fmt.Errorf("knowledge_compiler: %s entries must be strings", key)
			}
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out, true, nil
	default:
		return nil, false, fmt.Errorf("knowledge_compiler: %s must be a list of strings", key)
	}
}

func settingEnabled(params map[string]any, enabledKey string) bool {
	raw, exists := params[enabledKey]
	if !exists {
		return true
	}
	enabled, ok := raw.(bool)
	return ok && enabled
}

func numericValue(value any) (float64, bool) {
	switch value := value.(type) {
	case float64:
		return value, true
	case float32:
		return float64(value), true
	case int:
		return float64(value), true
	case int64:
		return float64(value), true
	case int32:
		return float64(value), true
	case json.Number:
		parsed, err := value.Float64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

// KindOntology is the compilation-template kind that declares a domain
// ontology — the model layer the compiled assertions are held to.
const KindOntology = "ontology"

// IsOntologyKind reports whether a compilation-template kind names an ontology
// template.
//
// The comparison is spelled once here because four layers ask the same question
// of a raw kind string — template validation, the structure variant's prompt and
// hypergraph selection, retrieval's structure filter, and the artifacts graph.
// When any two of them disagree, an ontology template that passes validation
// quietly stops narrowing retrieval or stops compiling as a hypergraph, and
// nothing on screen says which layer disagreed. Kind is matched
// case-insensitively after trimming, since it reaches these call sites both from
// a stored config and from a request payload.
func IsOntologyKind(kind string) bool {
	return strings.EqualFold(strings.TrimSpace(kind), KindOntology)
}

// KindToVariant maps a compilation_template.kind to the Go compiler Variant.
//
// The model uses richer kind values (mind_map, page_index
// memory_facts, knowledge_graph, tree, wiki); the
// Go port collapses them onto its variants. Per the agreed mapping:
//
//	tree                            -> tree
//	mind_map                        -> mindmap
//	wiki                            -> wiki
//	page_index / session_essence /  -> structure (the graph/knowledge-graph path)
//	session_graph / memory_facts /  ->
//	knowledge_graph / ontology      ->
//
// The canonical variant names are also accepted as identity (so a template kind
// may equal the variant). Unknown kinds return ErrUnknownVariant; the caller
// turns that into a hard failure rather than silently emitting uncompiled rows.
//
// Note: "datasetnav"/"dataset_nav" intentionally has NO mapping here — dataset
// navigation is not an independent compile kind; it is a by-product written
// after tree/page_index compilation via internal/service/nav.
func KindToVariant(kind string) (Variant, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "tree":
		return VariantTree, nil
	case "mind_map", "mindmap":
		return VariantMindmap, nil
	case "wiki":
		return VariantWiki, nil
	case "page_index", "session_essence", "session_graph",
		"memory_facts", "knowledge_graph", "ontology", "structure", "knowledgegraph", "graph":
		return VariantStructure, nil
	default:
		if _, ok := additionalKindTaskTypes[strings.ToLower(strings.TrimSpace(kind))]; ok {
			return VariantStructure, nil
		}
		return "", fmt.Errorf("%w: %q", ErrUnknownVariant, kind)
	}
}

// KindToTaskType maps the original compilation template kind to the category
// shown in pipeline operation logs. Unlike KindToVariant, this mapping keeps
// structure sub-kinds distinct so graph and page-index logs are not
// mislabeled as the same task.
func KindToTaskType(kind string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "wiki":
		return TaskTypeWiki, nil
	case "tree":
		return TaskTypeTree, nil
	case "knowledge_graph", "knowledgegraph", "graph", "ontology":
		return TaskTypeGraph, nil
	case "mind_map", "mindmap":
		return TaskTypeMindmap, nil
	case "page_index":
		return TaskTypePageIndex, nil
	default:
		if taskType, ok := additionalKindTaskTypes[strings.ToLower(strings.TrimSpace(kind))]; ok {
			return taskType, nil
		}
		return "", fmt.Errorf("%w: %q", ErrUnknownVariant, kind)
	}
}

// VariantToTaskType provides the best category available when reading legacy
// rows that do not retain the original template kind.
func VariantToTaskType(variant Variant) string {
	switch variant {
	case VariantWiki:
		return TaskTypeWiki
	case VariantTree:
		return TaskTypeTree
	case VariantMindmap:
		return TaskTypeMindmap
	case VariantStructure:
		return TaskTypeGraph
	default:
		return ""
	}
}

// FirstNonEmpty returns the first string that is non-empty after trimming,
// trimmed. It delegates to the generic helper in internal/common so the
// knowledge_compiler package shares one implementation with the rest of the
// codebase (the generic component layer no longer needs to reach into this
// package for a meta-agnostic string helper). The trimmed return value preserves
// the historical contract of the wiki pipeline's local helper.
func FirstNonEmpty(vals ...string) string {
	return appcommon.FirstNonEmpty(vals...)
}

// MetaString returns the string value of a product metadata field.
func MetaString(meta map[string]any, key string) string {
	value, _ := meta[key].(string)
	return value
}

// MetaInt reads an integer from document engine values, JSON numbers or
// numeric strings. It returns (0, false) for missing or invalid values.
func MetaInt(meta map[string]any, key string) (int64, bool) {
	switch v := meta[key].(type) {
	case int64:
		return v, true
	case int32:
		return int64(v), true
	case int:
		return int64(v), true
	case float64:
		return int64(v), true
	case string:
		var n int64
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			return n, true
		}
	}
	return 0, false
}

// MetaStringSlice reads a []string (or []any) Product.Meta key, keeping
// non-empty strings and dropping empties. Both the []string and []any branches
// filter empties so the result is independent of how the value was boxed (the
// engine/JSON round-trip does not guarantee a single type). Returns nil when no
// strings are present; a present but empty key yields a non-nil empty slice.
func MetaStringSlice(meta map[string]any, key string) []string {
	switch v := meta[key].(type) {
	case []string:
		out := make([]string, 0, len(v))
		for _, e := range v {
			if e != "" {
				out = append(out, e)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// VectorFromChunkMap extracts a pre-computed embedding from a chunk map. The
// upstream pipeline (and the knowledge-compile store) carry the vector under a
// dimension-specific column key "q_<dim>_vec" — set by the tokenizer via
// SetField and flattened into the map by ChunkDoc.ToMap. Typed and boxed
// float slices are normalised to []float32. A nil result means the chunk has
// no embedding yet.
//
// dim selects the exact "q_<dim>_vec" key when the embedding dimension is known
// (dim > 0); otherwise every "q_*_vec" key is considered. A chunk must carry at
// most one embedding vector: multiple q_*_vec fields signal mixed embedding
// models, and because Go map iteration order is nondeterministic, picking among
// them would be unstable across runs — such chunks are rejected with an error.
func VectorFromChunkMap(m map[string]any, dim int) ([]float32, error) {
	if dim > 0 {
		if v, ok := m[appcommon.VectorColumnName(dim)]; ok && v != nil {
			return toFloat32Slice(v), nil
		}
	}
	var keys []string
	for k, v := range m {
		if v != nil && appcommon.IsVectorColumn(k) {
			keys = append(keys, k)
		}
	}
	switch len(keys) {
	case 0:
		return nil, nil
	case 1:
		return toFloat32Slice(m[keys[0]]), nil
	default:
		return nil, fmt.Errorf("knowledge_compiler: chunk carries %d embedding vectors %v; expected exactly one", len(keys), keys)
	}
}

func toFloat32Slice(v any) []float32 {
	switch arr := v.(type) {
	case []float32:
		return arr
	case []float64:
		out := make([]float32, len(arr))
		for i, x := range arr {
			out[i] = float32(x)
		}
		return out
	case []any:
		out := make([]float32, 0, len(arr))
		for _, e := range arr {
			switch f := e.(type) {
			case float32:
				out = append(out, f)
			case float64:
				out = append(out, float32(f))
			}
		}
		return out
	}
	return nil
}
