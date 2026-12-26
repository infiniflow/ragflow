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

// Package knowledge_compiler implements the KnowledgeCompiler ingestion
// component: a single runtime.Component that dispatches to one of the
// knowledge-compile variants (structure / wiki / tree / mindmap) based on the
// `variant` param.
package knowledge_compiler

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"ragflow/internal/agent/runtime"
	clog "ragflow/internal/common"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/ingestion/component/globals"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/mindmap"
	"ragflow/internal/ingestion/component/knowledge_compiler/structure"
	"ragflow/internal/ingestion/component/knowledge_compiler/tree"
	"ragflow/internal/ingestion/component/knowledge_compiler/wiki"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/llmcache"
	"ragflow/internal/tokenizer"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// chunkerOutputs mirrors chunker.ChunkerOutputs so this component's registered
// output schema is byte-for-byte identical to the upstream TokenChunker's. It is
// declared locally (rather than importing the chunker package) to keep the
// knowledge_compiler package free of the chunker's CGO-native dependencies.
var chunkerOutputs = map[string]string{
	"chunks":    "list[object]: per-chunk map (text + optional meta keys).",
	"name":      "Source document name, carried forward from upstream (pass-through) when present — Tokenizer consumes it for title embedding.",
	"tenant_id": "Carried forward from upstream (pass-through) when present — Tokenizer consumes it to resolve the embedding model.",
	"kb_id":     "Carried forward from upstream (pass-through) when present — Tokenizer consumes it to resolve the embedding model.",
	"_ERROR":    "Set only on validation failure.",
}

// componentNameCompiler is the canonical, unified component name for the
// knowledge-compilation flow. It matches the side
// ( registers component_name = "Compiler"), so a
// canvas saved by the frontend and Go's built-in ingestion templates
// both reference the node as "Compiler" and resolve to the same component.
// The value itself lives in common and is re-exported by the schema package so
// the pipeline layer references the same identity.
const componentNameCompiler = schema.ComponentNameCompiler

type datasetEmbeddingModelContextKey struct{}

// WithDatasetEmbeddingModel attaches the dataset's embedding model to one
// ingestion run so the compiler can resolve it even after intermediate
// components narrow their output maps.
func WithDatasetEmbeddingModel(ctx context.Context, modelID string) context.Context {
	return context.WithValue(ctx, datasetEmbeddingModelContextKey{}, strings.TrimSpace(modelID))
}

func datasetEmbeddingModelFromContext(ctx context.Context) string {
	modelID, _ := ctx.Value(datasetEmbeddingModelContextKey{}).(string)
	return modelID
}

// KnowledgeCompilerComponent is the runtime.Component surface. Param is set at
// construction from the DSL; per-call overrides flow through the inputs map.
type KnowledgeCompilerComponent struct {
	Param common.Param
}

// NewKnowledgeCompilerComponent builds the component from a DSL params map.
// The name argument matches the runtime.ComponentFactory signature (ignored
// here; the component is registered under a single fixed name).
func NewKnowledgeCompilerComponent(name string, params map[string]any) (runtime.Component, error) {
	p, err := common.ParseParam(params)
	if err != nil {
		return nil, err
	}
	return &KnowledgeCompilerComponent{Param: p}, nil
}

// Inputs documents the component's input surface for the catalog.
func (c *KnowledgeCompilerComponent) Inputs() map[string]string {
	return map[string]string{
		"chunks":                "List of map[string]any from upstream chunker/parser; each must carry id + text.",
		"historical_candidates": "Optional []common.Candidate override for historical dedup (test/offline).",
	}
}

// Outputs documents the component's output surface. It is intentionally
// identical to the upstream chunker's output schema: the compiled knowledge
// units are expressed as chunks (schema-aligned to conf/infinity_mapping.json)
// and merged into the upstream input chunks, so downstream components (e.g. the
// Tokenizer) consume them exactly as they would normal chunks.
func (c *KnowledgeCompilerComponent) Outputs() map[string]string {
	return chunkerOutputs
}

// Invoke resolves deps, builds Inputs, and dispatches to the variant Run. The
// variant returns its compiled knowledge units as internal Product rows; those
// are converted to chunk-aligned docs (conf/infinity_mapping.json schema) and
// merged with the upstream input chunks. The result is the chunker-shaped map
func (c *KnowledgeCompilerComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	_ = db
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cacheBefore := llmcache.Snapshot()
	defer func() {
		delta := llmcache.Snapshot().Sub(cacheBefore)
		if delta.Hits+delta.Misses+delta.Writes+delta.WriteErrors+delta.LookupErrors > 0 {
			clog.Info("knowledge_compiler: LLM cache stats",
				zap.Int64("hits", delta.Hits), zap.Int64("misses", delta.Misses),
				zap.Int64("writes", delta.Writes), zap.Int64("write_errors", delta.WriteErrors),
				zap.Int64("lookup_errors", delta.LookupErrors), zap.Int64("evictions", delta.Evictions))
		}
	}()
	param := c.Param
	// Resolve the run-level tenant scope from the shared CanvasState.Globals
	// bag first (seeded by the pipeline at run start), falling back to the
	// component's own input map. Mirrors parser.go: it keeps the tenant id from
	// being lost when the upstream output map narrows it, which would otherwise
	// leave the template-group lookup with an empty tenant and fail loudly.
	tenantID := globals.GlobalOrInput(ctx, inputs, "tenant_id", "")
	// The ingestion pipeline seeds kb_id (not dataset_id) into the canvas
	// globals/inputs. In RAGFlow the knowledge base id IS the dataset id, so
	// fall back to kb_id when dataset_id is absent. This keeps the compiler's
	// dataset-scoped writes (merged wiki_page rows, wiki graph) keyed to the
	// correct dataset instead of an empty string.
	datasetID := globals.GlobalOrInput(ctx, inputs, "dataset_id", "")
	if datasetID == "" {
		datasetID = globals.GlobalOrInput(ctx, inputs, "kb_id", "")
	}

	// Resolve the compilation template spec(s) and narrow their field types.
	// Priority: builtin_compiler_id > compilation_template_id >
	// compilation_template_group_id. The variant is derived from each
	// template's kind (see common.KindToVariant), not from the DSL.
	specs, err := resolveTemplateSpecs(ctx, db, tenantID, param)
	if err != nil {
		return nil, err
	}

	for _, spec := range specs {
		if err := common.RequireCompilationFeature(spec.Kind); err != nil {
			return nil, err
		}
	}

	// The eino wiring does not auto-merge run-level metadata into every
	// component's input map, so doc_id may arrive only via CanvasState.Globals
	// (seeded by the pipeline at run start) rather than inputs["doc_id"].
	// Mirror the dataset_id/kb_id resolution above: fall back to globals so the
	// compiler (and its wiki sub-logs) see the real doc_id instead of "unknown".
	if d, ok := inputs["doc_id"].(string); !ok || d == "" {
		if g := globals.GlobalOrInput(ctx, inputs, "doc_id", ""); g != "" {
			inputs["doc_id"] = g
		}
	}

	in, err := buildInputs(inputs, param)
	if err != nil {
		return nil, err
	}

	// Each spec compiles independently; products are stamped with the producing
	// template's id and kind. All products are buffered (no streaming sink), so
	// the post-run loop below covers every row (M1).
	var out common.Outputs
	for specIndex, spec := range specs {
		variant, err := common.KindToVariant(spec.Kind)
		if err != nil {
			return nil, err
		}

		// Per-spec Param: variant + resolved template config, with scalar config
		// overrides (language, similarity, workers, dedup, llm/embedding) layered
		// on top of the DSL params and Extra. This is how the template's stored
		// "content" drives the compile without the caller passing variant-specific
		// params inline.
		specParam := param
		specParam.Variant = variant
		specParam.TemplateID = spec.ID
		specParam.TemplateConfig = spec.Config
		if err := overlayTemplateConfig(&specParam, spec.Config); err != nil {
			return nil, err
		}
		if specParam.EmbeddingModel == "" {
			specParam.EmbeddingModel = datasetEmbeddingModelFromContext(ctx)
		}

		deps, err := common.ResolveDeps(ctx, tenantID, specParam.LLMID, specParam.EmbeddingModel)
		if err != nil {
			return nil, err
		}
		deps.Chat = common.WithChatSettings(deps.Chat, specParam.ChatSettings)
		if maxTokens := specParam.ChatSettings.MaxTokens; maxTokens != nil && (deps.ModelMaxOutput <= 0 || *maxTokens < deps.ModelMaxOutput) {
			deps.ModelMaxOutput = *maxTokens
		}
		deps.TenantID = tenantID
		deps.DatasetID = datasetID
		// Reserve 1% for converting and merging all products.
		deps.Progress = (progress.Window{Span: 0.99}).Sub(specIndex, len(specs))

		// Per-spec Inputs copy: each spec must get its own VariantSpecific map,
		// otherwise specIn.VariantSpecific below would mutate the shared map and
		// let a later template inherit the previous template's parser_config
		// (a template with an empty config would then run with the wrong parser
		// behavior). Copy the map (and preserve an empty map when nil).
		specIn := in
		specIn.VariantSpecific = make(map[string]any, len(in.VariantSpecific)+1)
		for k, v := range in.VariantSpecific {
			specIn.VariantSpecific[k] = v
		}
		// Structure and wiki read the flat template config as parser_config.
		// Only overwrite when the template actually carries a config: an empty
		// template config (e.g. a resolver stub) must not clobber a parser_config
		// the caller already supplied on the inputs.
		if len(spec.Config) > 0 {
			specIn.VariantSpecific["parser_config"] = spec.Config
		}

		var o common.Outputs
		switch variant {
		case common.VariantStructure:
			o, err = structure.Run(ctx, deps, specParam, specIn)
		case common.VariantWiki:
			o, err = wiki.Run(ctx, deps, specParam, specIn)
		case common.VariantTree:
			o, err = tree.Run(ctx, deps, specParam, specIn)
		case common.VariantMindmap:
			o, err = mindmap.Run(ctx, deps, specParam, specIn)
		default:
			return nil, fmt.Errorf("%w: %q", common.ErrUnknownVariant, variant)
		}
		if err != nil {
			return nil, err
		}

		if err := ctx.Err(); err != nil {
			return nil, err
		}
		deps.Progress.Report(ctx, 1)
		for i := range o.Products {
			if o.Products[i].Meta == nil {
				o.Products[i].Meta = map[string]any{}
			}
			o.Products[i].Meta["compilation_template_ids"] = []string{spec.ID}
			// The effective model version: what a reader needs to tell a
			// currently-valid assertion from one the published model no longer
			// supports. 0 = never published (the working config was in force).
			o.Products[i].Meta["compilation_template_version"] = spec.Version
			o.Products[i].Kind = spec.Kind
			o.Products[i].TemplateID = spec.ID
			o.Products[i].Variant = variant
		}
		out.Products = append(out.Products, o.Products...)
		out.AffectedPageSlugs = append(out.AffectedPageSlugs, o.AffectedPageSlugs...)
		out.RemovedPageSlugs = append(out.RemovedPageSlugs, o.RemovedPageSlugs...)
		out.WikiActiveStates = append(out.WikiActiveStates, o.WikiActiveStates...)
	}

	// Convert the compiled products into chunk-aligned docs (matching
	// conf/infinity_mapping.json) and merge them into the upstream input
	// chunks. The component stays DB-independent and no longer routes through a
	// separate writer seam: its output is plain chunks.
	// Compiled rows share the dataset's chunk table with the parsed chunks and
	// are retrieved by the same queries, so they tokenize with the dataset
	// language the Tokenizer component uses.
	language := globals.GlobalOrInput(ctx, inputs, "lang", "English")
	compiled, err := productsToChunkDocs(out.Products, language)
	if err != nil {
		return nil, err
	}
	// Per-doc telemetry: confirm how many compiled rows (and specifically
	// wiki_page wiki sections vs pages) this single document produced, so a
	// missing dataset-level wiki_page can be traced to "never generated" vs
	// "generated then dropped".
	var pageCount, sectionCount, entityCount, relationCount int
	for _, p := range out.Products {
		switch {
		case p.Variant == common.VariantWiki && common.MetaString(p.Meta, "kind") == "page":
			pageCount++
		case p.Variant == common.VariantWiki && common.MetaString(p.Meta, "kind") == "section":
			sectionCount++
		case p.Variant == common.VariantWiki && common.MetaString(p.Meta, "kind") == "entity":
			entityCount++
		case p.Variant == common.VariantWiki && common.MetaString(p.Meta, "kind") == "relation":
			relationCount++
		}
	}
	clog.Info("knowledge_compiler: per-doc products generated",
		zap.String("doc_id", in.DocID),
		zap.Int("total_products", len(out.Products)),
		zap.Int("wiki_page", pageCount),
		zap.Int("wiki_section", sectionCount),
		zap.Int("wiki_entity", entityCount),
		zap.Int("wiki_relation", relationCount),
		zap.Int("chunk_docs", len(compiled)),
	)
	result := mergeChunks(inputs, compiled)
	if len(out.AffectedPageSlugs) > 0 {
		affected := clog.DeduplicateTrimmed(out.AffectedPageSlugs)
		sort.Strings(affected)
		result["wiki_affected_slugs"] = affected
	}
	if len(out.RemovedPageSlugs) > 0 {
		removed := clog.DeduplicateTrimmed(out.RemovedPageSlugs)
		sort.Strings(removed)
		result["wiki_removed_slugs"] = removed
	}
	if len(out.WikiActiveStates) > 0 {
		result["wiki_active_map_states"] = wikiActiveStateValues(out.WikiActiveStates)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	(progress.Window{Span: 1}).Report(ctx, 1)
	return result, nil
}

// wikiActiveStateValues keeps the component output checkpoint-safe. Pipeline
// node outputs cross an eino serialization boundary, so package-specific Go
// structs must not escape in map[string]any values.
func wikiActiveStateValues(states []common.WikiMapActiveState) []map[string]any {
	values := make([]map[string]any, 0, len(states))
	for _, state := range states {
		values = append(values, map[string]any{
			"key":         state.Key,
			"tenant_id":   state.TenantID,
			"dataset_id":  state.DatasetID,
			"document_id": state.DocumentID,
			"payload":     string(state.Payload),
		})
	}
	return values
}

// resolveTemplateSpecs resolves the configured compilation template spec(s) to
// their TemplateInfo rows, then narrows their entity/relation field types to the
// ones this run asked for. Priority: builtin_compiler_id >
// compilation_template_id > compilation_template_group_id. The builtin path
// resolves against the shipped compiler definitions only; the group path
// resolves the group to its child template ids and then loads each template.
func resolveTemplateSpecs(ctx context.Context, db *gorm.DB, tenantID string, param common.Param) ([]common.TemplateInfo, error) {
	specs, err := loadTemplateSpecs(ctx, db, tenantID, param)
	if err != nil {
		return nil, err
	}
	return narrowSpecs(specs, param)
}

// loadTemplateSpecs dispatches on the configured selector. It is separate from
// resolveTemplateSpecs so the narrowing step runs on every selector path
// instead of being repeated in each branch.
func loadTemplateSpecs(ctx context.Context, db *gorm.DB, tenantID string, param common.Param) ([]common.TemplateInfo, error) {
	if param.BuiltinCompilerID != "" {
		info, err := common.ResolveBuiltinCompiler(ctx, param.BuiltinCompilerID)
		if err != nil {
			return nil, err
		}
		return []common.TemplateInfo{info}, nil
	}
	if param.CompilationTemplateID != "" {
		info, err := common.ResolveTemplate(ctx, db, tenantID, param.CompilationTemplateID)
		if err != nil {
			return nil, err
		}
		return []common.TemplateInfo{info}, nil
	}
	if param.CompilationTemplateGroupID != "" {
		ids, err := common.ResolveGroupTemplateIDs(ctx, db, tenantID, []string{param.CompilationTemplateGroupID})
		if err != nil {
			return nil, err
		}
		specs := make([]common.TemplateInfo, 0, len(ids))
		for _, id := range ids {
			info, err := common.ResolveTemplate(ctx, db, tenantID, id)
			if err != nil {
				return nil, err
			}
			specs = append(specs, info)
		}
		return specs, nil
	}
	return nil, fmt.Errorf("knowledge_compiler: one of builtin_compiler_id, compilation_template_id or compilation_template_group_id is required")
}

// narrowSpecs applies the per-run fields / relation_fields narrowing to each
// resolved template config. The narrowed config is what the variant receives as
// parser_config and what the scalar overlay reads, so one pass here covers both.
func narrowSpecs(specs []common.TemplateInfo, param common.Param) ([]common.TemplateInfo, error) {
	if param.Fields == nil && param.RelationFields == nil {
		return specs, nil
	}
	out := make([]common.TemplateInfo, 0, len(specs))
	for _, spec := range specs {
		cfg, err := structure.FilterConfigFields(spec.Config, param.Fields, param.RelationFields)
		if err != nil {
			return nil, fmt.Errorf("knowledge_compiler: template %q: %w", spec.ID, err)
		}
		spec.Config = cfg
		out = append(out, spec)
	}
	return out, nil
}

// overlayTemplateConfig layers scalar fields from the resolved template config
// (the template "content") onto the param. For self-documenting defaults
// (language, similarity_threshold, enable_historical_dedup) the config value
// wins when the param is unset. For llm_id / embedding_model, the caller's
// per-call override always wins; the config only fills them in when the caller
// left them empty.
//
// Wiki mode is a single boolean: entity mode = no plan (false), topic mode =
// plan (true). The template's `mode` field maps onto Plan.
func overlayTemplateConfig(param *common.Param, cfg map[string]any) error {
	if cfg == nil {
		return nil
	}
	if v, ok := cfg["language"].(string); ok && v != "" {
		param.Language = v
	}
	if v, ok := cfg["similarity_threshold"].(float64); ok && v > 0 {
		param.SimilarityThreshold = v
	}
	if v, ok := cfg["enable_historical_dedup"].(bool); ok {
		param.EnableHistoricalDedup = v
	}
	modePlan, err := templateModePlan(cfg)
	if err != nil {
		return err
	}
	param.Plan = modePlan
	// llm_id / embedding_model are optional per-call overrides documented on
	// Invoke. The template config supplies defaults, so only apply them when
	// the caller has not already provided an explicit value (the caller wins).
	if v, ok := cfg["llm_id"].(string); ok && v != "" && param.LLMID == "" {
		param.LLMID = v
	}
	if v, ok := cfg["embedding_model"].(string); ok && v != "" && param.EmbeddingModel == "" {
		param.EmbeddingModel = v
	}
	return nil
}

// templateModePlan maps the template's `mode` (entity/topic) onto the plan
// boolean. Absent or empty mode means no plan (entity).
func templateModePlan(cfg map[string]any) (bool, error) {
	raw, ok := cfg["mode"]
	if !ok || raw == nil {
		return false, nil
	}
	value, isString := raw.(string)
	if !isString {
		return false, fmt.Errorf("knowledge_compiler: template mode must be a string")
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "entity":
		return false, nil
	case "topic":
		return true, nil
	default:
		return false, fmt.Errorf("knowledge_compiler: unsupported wiki mode %q (expected entity or topic)", value)
	}
}

// kindOrVariant returns the producing template kind, or the execution variant
// when a product has no template kind.
func kindOrVariant(p common.Product) string {
	if p.Kind != "" {
		return p.Kind
	}
	return string(p.Variant)
}

// productsToChunkDocs converts the internal compiled Product rows into
// schema.ChunkDoc values aligned to conf/infinity_mapping.json. Product.Meta is
// not persisted: only engine columns are written, because Infinity rejects an
// insert naming an unknown column.
func productsToChunkDocs(products []common.Product, language string) ([]schema.ChunkDoc, error) {
	tok := tokenizer.New(language)
	docs := make([]schema.ChunkDoc, 0, len(products))
	for _, p := range products {
		doc := schema.ChunkDoc{
			Text: p.Content,
		}
		// Populate content_ltks / content_sm_ltks the same way the chunker
		// components do (see chunker/tag.go, chunker/qa.go): coarse tokenize
		// the content, then fine-grained tokenize the coarse tokens. Errors
		// are ignored (tokenizer pool may be uninitialised in no-CGo tests),
		// leaving the fields empty — matching the chunker's graceful-degrade
		// behaviour.
		//
		// Structure rows tokenize the FLATTENED PAYLOAD DESCRIPTION, not the
		// raw JSON: indexes
		// _tokenize_for_search(_struct_payload_description(payload)), so
		// tokenizing p.Content here would feed JSON keys/brackets and opaque
		// chunk ids into the inverted index.
		indexText := p.Content
		if p.Variant == common.VariantStructure {
			if d := structure.IndexText(p.Content); strings.TrimSpace(d) != "" {
				indexText = d
			}
		}
		if ltks, err := tok.Tokenize(indexText); err == nil && ltks != "" {
			doc.ContentLtks = ltks
			if sm, err := tok.FineGrainedTokenize(ltks); err == nil && sm != "" {
				doc.ContentSmLtks = sm
			}
		}
		// Common identity columns.
		if err := doc.SetExtraValue("id", p.ID); err != nil {
			return nil, err
		}
		if p.DocID != "" {
			if err := doc.SetExtraValue("doc_id", p.DocID); err != nil {
				return nil, err
			}
		}
		compileKWD := enginetypes.CanonicalCompilationKind(kindOrVariant(p))
		if err := doc.SetExtraValue("compile_kwd", compileKWD); err != nil {
			return nil, err
		}
		// scope_kwd marks doc/dataset-level rows (B8/O1=B). A doc-level compiled
		// product is always a per-document (scope="doc") input to the dataset-level
		// merge; the consumer rewrites dataset-level rows with scope_kwd="dataset".
		// This is the dataset-level writer-layer discriminator, not a doc-level
		// compile-internal concern.
		if err := doc.SetExtraValue("scope_kwd", "doc"); err != nil {
			return nil, err
		}
		if p.ParentID != "" {
			if err := doc.SetExtraValue("parent_kwd", p.ParentID); err != nil {
				return nil, err
			}
		}
		if len(p.Vector) > 0 {
			if err := doc.SetExtraValue(clog.VectorColumnName(len(p.Vector)), p.Vector); err != nil {
				return nil, err
			}
			if p.EmbeddedModel != "" && p.EmbeddedText != "" {
				if err := doc.SetExtraValue(schema.PrecomputedVectorModelKey, p.EmbeddedModel); err != nil {
					return nil, err
				}
				if err := doc.SetExtraValue(schema.PrecomputedVectorTextKey, p.EmbeddedText); err != nil {
					return nil, err
				}
			}
		}
		// Provenance columns shared by all compiled rows.
		if ids := common.MetaStringSlice(p.Meta, "source_chunk_ids"); len(ids) > 0 {
			if err := doc.SetExtraValue("source_chunk_ids", ids); err != nil {
				return nil, err
			}
		}
		if ids := common.MetaStringSlice(p.Meta, "source_doc_ids"); len(ids) > 0 {
			if err := doc.SetExtraValue("source_doc_ids", ids); err != nil {
				return nil, err
			}
		}
		// compilation_template_ids: the resolved template ids that produced
		// this row ( stamps one per row from the active template; the
		// document-structure endpoint groups rows by this column).
		if ids := common.MetaStringSlice(p.Meta, "compilation_template_ids"); len(ids) > 0 {
			if err := doc.SetExtraValue("compilation_template_ids", ids); err != nil {
				return nil, err
			}
		}
		// compilation_template_version_int: the published model version that
		// produced this row. Left unwritten for version 0 (never published), so
		// "unversioned" is one state everywhere downstream rather than two.
		if v, ok := common.MetaInt(p.Meta, "compilation_template_version"); ok && v > 0 {
			if err := doc.SetExtraValue("compilation_template_version_int", v); err != nil {
				return nil, err
			}
		}
		// Per-variant fine-grained columns (conf/infinity_mapping.json §45–97).
		if err := applyVariantColumns(&doc, p, tok); err != nil {
			return nil, err
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

// applyVariantColumns emits the compile-specific columns defined in
// conf/infinity_mapping.json lines 45–77, driven by Product.Meta keys that
// each variant's build site populates. Unknown/absent keys are skipped.
func applyVariantColumns(doc *schema.ChunkDoc, p common.Product, tok tokenizer.Tokenizer) error {
	kind := common.MetaString(p.Meta, "kind")

	switch p.Variant {
	case common.VariantStructure:
		// type_kwd: "entity" | "relation" | "graph".
		return applyStructureGraphColumns(doc, p, kind)

	case common.VariantWiki:
		if kind != "" {
			if err := doc.SetExtraValue("type_kwd", "wiki_"+kind); err != nil {
				return err
			}
		}
		// Page and section roles reuse the same
		// page-level columns so retrieval-side filters work uniformly.
		// Match the writer contract ( slug_kwd)
		// slug_kwd stores the full "<page_type>/<slug>" form, so retrieval
		// filters (GetWikiPage) can reconstruct it directly. page_type is also
		// stored separately for topic grouping.
		if pageType := common.MetaString(p.Meta, "page_type"); pageType != "" {
			if slug := common.MetaString(p.Meta, "slug"); slug != "" {
				// Normalize to the full "<page_type>/<slug>" form ( writer
				// contract). Idempotent: a slug that already carries the prefix
				// (some producers emit pageType/slug directly) is left as-is.
				fullSlug := slug
				if !strings.Contains(slug, "/") {
					fullSlug = pageType + "/" + slug
				}
				if err := doc.SetExtraValue("slug_kwd", fullSlug); err != nil {
					return err
				}
			}
		}
		if v := common.MetaString(p.Meta, "title"); v != "" {
			if err := doc.SetExtraValue("title_kwd", v); err != nil {
				return err
			}
			setTitleTokens(doc, v, tok)
		}
		if v := common.MetaString(p.Meta, "page_type"); v != "" {
			if err := doc.SetExtraValue("entity_type_kwd", v); err != nil {
				return err
			}
		}
		if v := common.MetaString(p.Meta, "topic"); v != "" {
			if err := doc.SetExtraValue("topic_kwd", v); err != nil {
				return err
			}
		}
		if v := common.MetaString(p.Meta, "summary"); v != "" {
			if err := doc.SetExtraValue("summary_with_weight", v); err != nil {
				return err
			}
		}
		// Section depth goes to depth_int; there is no section_level_int column.
		if v, ok := common.MetaInt(p.Meta, "section_level"); ok {
			if err := doc.SetExtraValue("depth_int", v); err != nil {
				return err
			}
		}
		if v := common.MetaStringSlice(p.Meta, "entity_names"); len(v) > 0 {
			if err := doc.SetExtraValue("entity_names_kwd", v); err != nil {
				return err
			}
		}
		if v := common.MetaStringSlice(p.Meta, "outlinks"); len(v) > 0 {
			if err := doc.SetExtraValue("outlinks_kwd", v); err != nil {
				return err
			}
			if err := doc.SetExtraValue("outlinks_int", len(v)); err != nil {
				return err
			}
		}
		if v := common.MetaStringSlice(p.Meta, "related_kb_pages"); len(v) > 0 {
			if err := doc.SetExtraValue("related_kb_pages_kwd", v); err != nil {
				return err
			}
		}

	case common.VariantTree:
		switch kind {
		case "entity", "relation", "graph":
			// The tree is also projected onto the structure-graph shape (
			// raptor_tree_to_graph + _struct_upsert_tree_graph_rows): entity /
			// relation rows carry type_kwd and the compact graph blob
			// (kind "graph") is the /structure/graph discovery row. This is the
			// same storage contract as the structure variant, so both share
			// applyStructureGraphColumns.
			return applyStructureGraphColumns(doc, p, kind)
		case "claim":
			// Claim rows are searchable on their own (global KNN) but are NOT
			// part of the structure graph: they carry no relation, and a
			// relation-less row would be rendered as a root in the artifacts
			// tree. So they deliberately skip type_kwd, which keeps
			// them out of the artifacts query (it filters
			// type_kwd=["entity","relation"]) without a frontend
			// change. mirrors this in _struct_upsert_tree_claim_rows
			if v := common.MetaString(p.Meta, "name"); v != "" {
				if err := doc.SetExtraValue("name_kwd", strings.ToLower(v)); err != nil {
					return err
				}
			}
			if v := common.MetaString(p.Meta, "entity_type"); v != "" {
				if err := doc.SetExtraValue("entity_type_kwd", v); err != nil {
					return err
				}
			}
			if v, ok := common.MetaInt(p.Meta, "mention_count"); ok {
				if err := doc.SetExtraValue("mention_count_int", v); err != nil {
					return err
				}
			}
			return nil
		default:
			// RAPTOR summary/root rows: raptor_kwd tags the node kind;
			// raptor_layer_int records tree depth.
			if kind != "" {
				if err := doc.SetExtraValue("raptor_kwd", kind); err != nil {
					return err
				}
			}
			if v, ok := common.MetaInt(p.Meta, "level"); ok {
				if err := doc.SetExtraValue("raptor_layer_int", v); err != nil {
					return err
				}
				if err := doc.SetExtraValue("depth_int", v); err != nil {
					return err
				}
			}
			if v := common.MetaStringSlice(p.Meta, "children"); len(v) > 0 {
				if err := doc.SetExtraValue("children_kwd", v); err != nil {
					return err
				}
			}
		}

	case common.VariantMindmap:
		// Mindmap emits entity/relation rows so it participates in dataset-level
		// merge exactly like graph: each node is an entity, each parent→child edge
		// is a relation. Reuse the shared structure-graph column contract
		// (type_kwd + from/to_entity_kwd + name_kwd + entity_type_kwd +
		// mention_count_int). The relation type lives in the
		// content_with_weight payload ({"from","to","type"}), matching
		// NOT a dedicated relation_type_kwd column.
		return applyStructureGraphColumns(doc, p, kind)
	}

	return nil
}

// applyStructureGraphColumns emits the structure-graph row columns shared by the
// structure and tree variants (_struct_to_doc_storage_doc contract):
//   - type_kwd: "entity" | "relation" | "held" |
//     "hyperedge" | "hypernode"
//   - relations: from_entity_kwd / to_entity_kwd / prop_kwd /
//     from_type_kwd / to_type_kwd
//   - entities: name_kwd (lowercased) / entity_type_kwd
//   - held: held_kind_kwd / held_reason_kwd (the detail stays in content)
//   - mention_count_int
//
// Keeping this in one helper prevents the two variants' storage contracts from
// diverging.
func applyStructureGraphColumns(doc *schema.ChunkDoc, p common.Product, kind string) error {
	if kind != "" {
		if err := doc.SetExtraValue("type_kwd", kind); err != nil {
			return err
		}
	}
	if kind == "held" {
		if v := common.MetaString(p.Meta, "held_kind"); v != "" {
			if err := doc.SetExtraValue("held_kind_kwd", v); err != nil {
				return err
			}
		}
		if v := common.MetaString(p.Meta, "held_reason"); v != "" {
			if err := doc.SetExtraValue("held_reason_kwd", v); err != nil {
				return err
			}
		}
	}
	// A held assertion carries the same endpoint columns as the relation it
	// would have been: the quality panel lists what was rejected exactly the way
	// it lists what survived.
	if kind == "relation" || kind == "held" {
		if v := common.MetaString(p.Meta, "from"); v != "" {
			if err := doc.SetExtraValue("from_entity_kwd", v); err != nil {
				return err
			}
		}
		if v := common.MetaString(p.Meta, "to"); v != "" {
			if err := doc.SetExtraValue("to_entity_kwd", v); err != nil {
				return err
			}
		}
		// prop_kwd is the ontology property name; from_type_kwd / to_type_kwd are
		// the endpoint classes. The three of them are the whole input the
		// class-level ontology model graph is drawn and counted from, which is
		// why they are columns and not payload-only fields. Property and class
		// names are values here — never column names.
		if v := common.MetaString(p.Meta, "relation_type"); v != "" {
			if err := doc.SetExtraValue("prop_kwd", v); err != nil {
				return err
			}
		}
		if v := common.MetaString(p.Meta, "from_type"); v != "" {
			if err := doc.SetExtraValue("from_type_kwd", v); err != nil {
				return err
			}
		}
		if v := common.MetaString(p.Meta, "to_type"); v != "" {
			if err := doc.SetExtraValue("to_type_kwd", v); err != nil {
				return err
			}
		}
	}
	if kind == "entity" {
		if v := common.MetaString(p.Meta, "name"); v != "" {
			if err := doc.SetExtraValue("name_kwd", strings.ToLower(v)); err != nil {
				return err
			}
		}
		// attr carries the entity's declared datatype attributes as one JSON
		// object, so a property's value is filterable by name, by value and by
		// range without a column per property (clog.md §4.6). It is read
		// from Product.Meta rather than derived here because this layer has no
		// template config; buildRows already resolved the declared attribute set
		// for the entity's class, inheritance included.
		if v, ok := p.Meta["attr"]; ok && v != nil {
			if err := doc.SetExtraValue("attr", v); err != nil {
				return err
			}
		}
		if v := common.MetaString(p.Meta, "entity_type"); v != "" {
			if err := doc.SetExtraValue("entity_type_kwd", v); err != nil {
				return err
			}
		}
		// The execution contract of an action. It is a json column plus a
		// projection of it: the json holds the six values with their quotes, the
		// keyword array lists which are unfilled so "which actions lack
		// authorization" is a filter instead of a scan. They are written together
		// or not at all — the two are the same data seen twice.
		if raw, ok := p.Meta["contract"]; ok {
			if action, isContract := raw.(clog.ActionContract); isContract && !action.IsEmpty() {
				if err := doc.SetExtraValue("contract", action); err != nil {
					return err
				}
				if err := doc.SetExtraValue("contract_missing_kwd", clog.ContractMissingFields(action)); err != nil {
					return err
				}
			}
		}
	}
	if kind == "hyperedge" {
		// A hyperedge is one flattened factual block. name_kwd / entity_type_kwd
		// carry its ROOT and are written lowercased, matching the entity rows'
		// name_kwd (see the entity branch above) — that shared spelling is the
		// only join between the hypergraph layer and the typed graph, and the two
		// sides disagreeing would silently break it (clog.md §4.7).
		if v := common.MetaString(p.Meta, "name"); v != "" {
			if err := doc.SetExtraValue("name_kwd", strings.ToLower(v)); err != nil {
				return err
			}
		}
		if v := common.MetaString(p.Meta, "entity_type"); v != "" {
			if err := doc.SetExtraValue("entity_type_kwd", v); err != nil {
				return err
			}
		}
	}
	if kind == "hypernode" {
		// node_role_kwd splits the two halves of one hypernode, so each retrieval
		// leg can filter to its own half; path_kwd is the mechanical attribute
		// path and prop_kwd its leaf attribute name.
		//
		// Deliberately NO name_kwd / entity_type_kwd here: a hypernode is keyed
		// on (path, value) alone and can belong to several roots, so a single
		// root name would be wrong rather than merely redundant (clog.md
		// §4.2).
		if v := common.MetaString(p.Meta, "node_role"); v != "" {
			if err := doc.SetExtraValue("node_role_kwd", v); err != nil {
				return err
			}
		}
		if v := common.MetaString(p.Meta, "path"); v != "" {
			if err := doc.SetExtraValue("path_kwd", v); err != nil {
				return err
			}
		}
		if v := common.MetaString(p.Meta, "prop"); v != "" {
			if err := doc.SetExtraValue("prop_kwd", v); err != nil {
				return err
			}
		}
		// node_value_kwd is the slot's value in exact spelling. It is written on
		// both halves because a key row's payload holds the attribute path, not
		// the value: without this column a key row cannot be joined to its value
		// row, and matching an entity's name node would fall back to full text.
		if v := common.MetaString(p.Meta, "node_value"); v != "" {
			if err := doc.SetExtraValue("node_value_kwd", v); err != nil {
				return err
			}
		}
		// hyperedge_ids is the membership relation (E(n) in the paper): every
		// hyperedge this hypernode belongs to. An array, because the same
		// hypernode is shared by every block whose path reaches it.
		if v, ok := p.Meta["hyperedge_ids"]; ok && v != nil {
			if err := doc.SetExtraValue("hyperedge_ids", v); err != nil {
				return err
			}
		}
	}
	if v, ok := common.MetaInt(p.Meta, "depth"); ok && (kind == "hyperedge" || kind == "hypernode") {
		if err := doc.SetExtraValue("depth_int", v); err != nil {
			return err
		}
	}
	if v, ok := common.MetaInt(p.Meta, "mention_count"); ok {
		if err := doc.SetExtraValue("mention_count_int", v); err != nil {
			return err
		}
	}
	return nil
}

// setTitleTokens populates ChunkDoc.title_tks. page row has no
// title_sm_tks, and the Infinity writer folds title_kwd / title_sm_tks into
// `docnm`, so the twin would make docnm map-order dependent.
func setTitleTokens(doc *schema.ChunkDoc, title string, tok tokenizer.Tokenizer) {
	if title == "" {
		return
	}
	if tks, err := tok.Tokenize(title); err == nil && tks != "" {
		doc.TitleTks = tks
	}
}

// mergeChunks returns the canonical chunker-shaped output: the upstream input
// chunks followed by the freshly compiled chunk docs, all under the "chunks"
// byte-for-byte identical to the upstream chunker's, including the pass-through
// envelope (name / tenant_id / kb_id) the advertised contract promises. In a
// full pipeline those identity keys also live in CanvasState.Globals, but
// headless / manual chaining reads them from the component output map, so they
// must be forwarded when present.
func mergeChunks(inputs map[string]any, compiled []schema.ChunkDoc) map[string]any {
	// Accept the []any and []map[string]any chunk carriers verbatim (the
	// legacy chunker emits the latter; buildInputs already handles both). The
	// default arm accepts the typed []ChunkDoc carrier via GetChunks, which
	// also bridges legacy forms, so the upstream chunks are never silently
	// dropped on a type mismatch.
	var raw []any
	switch v := inputs["chunks"].(type) {
	case []any:
		raw = v
	case []map[string]any:
		raw = make([]any, 0, len(v))
		for _, m := range v {
			raw = append(raw, m)
		}
	default:
		if typed, ok := schema.GetChunks(inputs); ok {
			for _, c := range typed {
				raw = append(raw, c.ToMap())
			}
		} else {
			clog.Warn("knowledge_compiler: mergeChunks: unexpected chunks type", zap.String("type", fmt.Sprintf("%T", inputs["chunks"])))
		}
	}
	merged := make([]any, 0, len(raw)+len(compiled))
	for _, r := range raw {
		merged = append(merged, r)
	}
	for _, c := range compiled {
		merged = append(merged, c.ToMap())
	}
	out := map[string]any{
		"chunks": merged,
	}
	// Forward the chunker-shaped pass-through envelope so downstream
	// components (e.g. Tokenizer) see the same top-level identity keys the
	// upstream chunker would carry. Only present keys are forwarded.
	for _, k := range []string{"name", "tenant_id", "kb_id"} {
		if v, ok := inputs[k]; ok {
			out[k] = v
		}
	}
	return out
}

// buildInputs converts the runtime inputs map into a typed common.Inputs.
// It is necessary because the pipeline passes components a generic
// map[string]any contract while every variant Run consumes a strongly-typed
// common.Inputs: this function is the single translation seam that decouples
// the dependency-light common package (and thus the variants) from the raw
// serialization shape, and the one place where inputs are validated, defaulted,
// and enriched (e.g. extracting each chunk's pre-computed embedding) before any
// LLM/embedding work begins.
// mapKeys returns the sorted keys of m, for diagnostics logging.
func mapKeys(m map[string]any) []string {
	return slices.Sorted(maps.Keys(m))
}

func buildInputs(inputs map[string]any, param common.Param) (common.Inputs, error) {
	in := common.Inputs{
		LLMID:           param.LLMID,
		EmbeddingModel:  param.EmbeddingModel,
		VariantSpecific: map[string]any{},
	}
	if d, ok := inputs["doc_id"].(string); ok && d != "" {
		in.DocID = d
	}
	// The upstream pipeline hands chunks over as a []any of map[string]any in
	// some paths and as a []map[string]any in others (the chunker emits the
	// latter). Accept both so the knowledge compiler never silently drops the
	// whole upstream output on a type mismatch. The typed []ChunkDoc carrier is
	// handled via GetChunks, which also bridges the legacy forms.
	var raw []map[string]any
	switch v := inputs["chunks"].(type) {
	case []any:
		raw = make([]map[string]any, 0, len(v))
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			raw = append(raw, m)
		}
	case []map[string]any:
		raw = v
	default:
		if typed, ok := schema.GetChunks(inputs); ok {
			raw = schema.ChunkDocsToMaps(typed)
		} else {
			clog.Warn("knowledge_compiler: buildInputs: unexpected chunks type", zap.String("type", fmt.Sprintf("%T", inputs["chunks"])))
		}
	}
	clog.Info("knowledge_compiler: buildInputs: accepted chunks from inputs[chunks]", zap.Int("chunks", len(raw)))
	for _, m := range raw {
		ch := common.Chunk{Meta: m}
		if id, ok := m["id"].(string); ok {
			ch.ID = id
		}
		if t, ok := m["text"].(string); ok {
			ch.Text = t
			ch.Content = t
		}
		// Reuse the embedding the upstream pipeline already computed on the
		// chunk (stored under q_<dim>_vec); variants fall back to embedding
		// on demand when it is absent. A chunk must carry exactly one vector.
		if vec, err := common.VectorFromChunkMap(m, 0); err == nil {
			ch.Vector = vec
		}
		in.Chunks = append(in.Chunks, ch)
	}
	if hc, ok := inputs["historical_candidates"].([]common.Candidate); ok {
		in.HistoricalCandidates = hc
	}
	known := map[string]bool{
		"doc_id": true, "chunks": true, "historical_candidates": true,
		"llm_id": true, "embedding_model": true, "tenant_id": true, "dataset_id": true,
	}
	for k, v := range inputs {
		if !known[k] {
			in.VariantSpecific[k] = v
		}
	}
	return in, nil
}

func init() {
	// Register under the single unified name "Compiler" (matching the
	// side) so both -saved canvases and Go's built-in ingestion templates
	// resolve to the same component without name translation.
	meta := runtime.Metadata{
		Version: "0.1.0",
		Inputs: map[string]string{
			"chunks":                "Upstream chunker/parser output chunks (id + text).",
			"historical_candidates": "Optional historical dedup candidates for offline/test runs.",
		},
		Outputs: chunkerOutputs,
	}
	runtime.MustRegister(componentNameCompiler, runtime.CategoryIngestion,
		NewKnowledgeCompilerComponent, meta)
}
