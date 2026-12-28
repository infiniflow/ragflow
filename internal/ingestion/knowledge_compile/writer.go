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

package knowledge_compile

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/cespare/xxhash/v2"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"

	"ragflow/internal/tokenizer"
)

// Writer persists dataset-level merged products and removes them on document
// deletion.
type Writer interface {
	// WriteMerged upserts the dataset-level merged products (available_int=1).
	WriteMerged(ctx context.Context, tenant, kb string, products []kccommon.Product) error
	// DeleteDocLevelForDocs drops every per-document (doc-level, available_int=0)
	// product of the deleted docs in a single DocEngine call. Dataset-level
	// merged rows are not targeted because their doc_id equals the kb, never a
	// deleted source doc id.
	DeleteDocLevelForDocs(ctx context.Context, tenant, kb string, deletedDocIDs []string) error
	// StripMergedSources removes deletedDocIDs from the source_doc_ids array of
	// every dataset-level (available_int=1) product for the dataset. It searches the
	// merged set once, rewrites the source array of every non-empty survivor in a
	// single update pass, and deletes (in one call) any product whose array
	// became empty.
	StripMergedSources(ctx context.Context, tenant, kb string, deletedDocIDs []string) error
	// ProjectWikiGraph reads every merged wiki_page product for the dataset and
	// re-materializes the wiki page graph (entities + relations) as
	// wiki_entity / wiki_relation compiled rows. It is a delete-then-insert
	// replacement: the DocEngine has no cross-delete/insert transaction boundary,
	// so the graph is rebuilt from a consistent read and the old graph is dropped
	// first. The graph is reconstructible, so the lack of atomicity is accepted.
	ProjectWikiGraph(ctx context.Context, tenant, kb string) error
	// DropWikiGraph deletes every wiki_entity / wiki_relation row for the dataset.
	DropWikiGraph(ctx context.Context, tenant, kb string) error
	// WriteMergedStructure writes the dataset-level structure merged rows
	// (scope_kwd="dataset") for a KB, one row per (name, type) bucket, carrying
	// the folded descriptions and the union of source docs/chunks (G1/G4).
	WriteMergedStructure(ctx context.Context, tenant, kb string, buckets []StructureBucket) error
	// DeleteStructureForDocs removes dataset-level structure rows (scope_kwd=
	// "dataset", compile_kwd="structure") that reference a deleted doc and no
	// longer have any remaining source doc (G3 ghost cleanup). Rows that still
	// have other source docs are kept; their source_doc_ids are NOT stripped here
	// (StripMergedSources handles the union-preserving edit).
	DeleteStructureForDocs(ctx context.Context, tenant, kb string, deletedDocIDs []string) error
	// DeleteMergedForVariant removes the dataset-level merged rows for a KB whose
	// compile type is in variants (B4): structure (scope_kwd="dataset"),
	// wiki (compile_kwd wiki_page/wiki_section), and nav (compile_kwd
	// dataset_nav) as applicable. A full rebuild clears every variant the
	// consumer manages (B1b: fixed full-set, empty set also clears all) so
	// removed-template ghosts cannot survive.
	DeleteMergedForVariant(ctx context.Context, tenant, kb string, variants []kccommon.Variant) error
	// DeleteMerged removes the dataset-level merged rows for a KB so an
	// incremental build can start from a clean slate. The structural filter
	// deletes only rows produced by the dataset-level merge — kb_id == kb AND
	// available_int == 1 AND compile_kwd is a wiki variant (wiki_page/
	// wiki_section). Per-document rows (doc_id == doc, available_int == 0) and
	// rows for other tenants / variants are untouched. The match_kwd guard is the
	// in-memory safety net; the structural filter is the source of truth.
	DeleteMerged(ctx context.Context, tenant, kb string) error
}

// StructureBucket is one dataset-level structure merge unit (G1/G4): a group of
// a structure entity (Name/Type) OR a relation (FromEntity/ToEntity) with its
// folded descriptions and the union of source docs/chunks. It is written as a
// scope_kwd="dataset" row. Relations carry FromEntity/ToEntity instead of Name.
type StructureBucket struct {
	Name           string
	Type           string
	Description    string   // folded entity descriptions
	SourceDocIDs   []string // union of source doc ids
	SourceChunkIDs []string // union of source chunk ids
	Vector         []float32
	VecCount       int // number of vectors folded into Vector (for true mean)
	// Attr is the union of the rows' declared datatype attributes, keyed by
	// attribute name, written to the row's `attr` json column (entity buckets
	// only). A dataset row IS the folded instance, so a reader asking at dataset
	// scope — the default scope of the instance views — must still see the
	// values the doc rows hold; without the fold the dataset row carries no
	// attributes at all and the class panel shows an empty attribute set.
	Attr map[string]any
	// Contract is the folded execution contract of an action bucket; the zero
	// value (all fields missing) for every other bucket. It is a column of its
	// own rather than an attribute because the two need opposite merge rules:
	// attributes let the newest extraction win, while a contract value is only
	// overwritten when the new extraction brought a quote for it.
	Contract   common.ActionContract
	FromEntity string // relation only
	ToEntity   string // relation only
	// FromType / ToType are the endpoint classes of a relation (from_type_kwd /
	// to_type_kwd). They are what the class-level ontology graph is drawn and
	// counted from, so a relation row without them cannot be placed on it.
	FromType string // relation only
	ToType   string // relation only
	// CompileKwd is the canonical knowledge compilation kind for this bucket:
	// structureCompileKind normalizes it through types.CanonicalCompilationKind,
	// so distinct spellings of one structure never collide in a dataset
	// namespace.
	CompileKwd string
	// TemplateID is the compilation template id (compilation_template_ids[0]) that
	// produced this bucket. Stamped on the dataset row so read/delete paths can
	// filter per template (mirror get_dataset_structure)
	TemplateID string
	// TemplateKind identifies the producing template and determines CompileKwd.
	TemplateKind string
	// TemplateVersion is the published model version that extracted the folded
	// rows (0 when the template was never published). It is what lets a reader
	// see that a dataset row predates the model version now in force.
	TemplateVersion int
	// RelationType is the relation type ("related" by default), persisted as
	// relation_type_kwd and part of the relation bucket/ID identity.
	RelationType string
	// MentionCount is the entity mention count (mention_count_int); 0 when unset.
	MentionCount int
}

// engineWriter persists dataset-level merged products through the injected
// DocEngine. The engine is wired by the server assembly point (see
// WithDocEngine); the storage schema lives behind the engine abstraction
// rather than in this package. A writer without an engine fails fast instead
// of silently reporting successful writes.
type engineWriter struct {
	eng engine.DocEngine
	db  *gorm.DB
	// pageVersionRecorder is the edition's wiki page history recorder. Nil lets
	// versionRecorder() ask the build; tests may inject a fake.
	pageVersionRecorder pageVersionRecorder
	// artifactVersionRecorder and artifactRemovalRecorder keep the history of the
	// dataset-level compiled rows a merge writes and retracts. Nil falls back to
	// the build's recorders (see artifact_version.go); tests may inject fakes.
	artifactVersionRecorder ArtifactVersionRecorder
	artifactRemovalRecorder ArtifactRemovalRecorder
	// resolveLanguage returns the dataset language the dataset-level rows are
	// tokenized with; nil reads it from the dataset row via db, defaulting to
	// English when db is nil.
	resolveLanguage func(ctx context.Context, datasetID string) (string, error)
}

// datasetTokenizer returns a tokenizer in kb's language. Dataset-level rows
// share the dataset's chunk table with the parsed chunks and are retrieved by
// the same queries, so they tokenize like them.
func (w engineWriter) datasetTokenizer(ctx context.Context, kb string) (tokenizer.Tokenizer, error) {
	resolveLanguage := w.resolveLanguage
	if resolveLanguage == nil {
		resolveLanguage = func(ctx context.Context, datasetID string) (string, error) {
			return datasetLanguageByID(ctx, w.db, datasetID)
		}
	}
	language, err := resolveLanguage(ctx, kb)
	if err != nil {
		return tokenizer.Tokenizer{}, fmt.Errorf("resolve dataset language: %w", err)
	}
	return tokenizer.New(language), nil
}

func (w engineWriter) DeleteMergedWikiPages(ctx context.Context, tenant, kb string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	// The pages are named before they go: a delete leaves nothing behind to say
	// which page it was. The enterprise page history records them first; the
	// community build has no recorder and skips this.
	if recorder := w.versionRecorder(); recorder != nil {
		recorder.RecordRemovals(ctx, tenant, kb, ids, pageRemovalByCompilation)
	}
	_, err := eng.DeleteChunks(ctx, map[string]interface{}{
		"id": ids, "kb_id": kb, "available_int": 1, "scope_kwd": "dataset", "type_kwd": compileKwdWikiPage,
	}, baseName, kb)
	return err
}

var wikiMarkdownLink = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)

// removeMergedWikiLinksToPages turns links to deleted dataset pages into plain
// text and removes the corresponding graph metadata from the surviving pages.
func (w engineWriter) removeMergedWikiLinksToPages(ctx context.Context, tenant, kb string, pages []kccommon.Product) error {
	if w.eng == nil {
		return errEngineNotConfigured
	}
	if len(pages) == 0 {
		return nil
	}
	deleted := make(map[string]struct{}, len(pages))
	for _, page := range pages {
		slug := strings.TrimSpace(kccommon.MetaString(page.Meta, "slug"))
		if slug != "" {
			slug = normalizeWikiLinkSlug(slug)
			deleted[slug] = struct{}{}
			if lastSlash := strings.LastIndexByte(slug, '/'); lastSlash >= 0 {
				deleted[slug[lastSlash+1:]] = struct{}{}
			}
		}
	}
	if len(deleted) == 0 {
		return nil
	}

	baseName := fmt.Sprintf("ragflow_%s", tenant)
	lexicalFields := kccommon.WikiPageUsesLexicalFields(w.eng)
	var tok tokenizer.Tokenizer
	if lexicalFields {
		var err error
		tok, err = w.datasetTokenizer(ctx, kb)
		if err != nil {
			return err
		}
	}
	targets := make([]string, 0, len(deleted))
	for slug := range deleted {
		targets = append(targets, slug)
	}
	sort.Strings(targets)
	selectFields := []string{
		"id", "slug_kwd", "title_kwd", "entity_type_kwd", "topic_kwd", "summary_with_weight",
		"entity_names_kwd", "source_doc_ids", "source_chunk_ids", "content_with_weight",
		"outlinks_kwd", "related_kb_pages_kwd",
	}
	if lexicalFields {
		selectFields = append(selectFields, "title_tks", "title_sm_tks", "content_ltks", "content_sm_ltks")
	}
	for _, field := range []string{"outlinks_kwd", "related_kb_pages_kwd"} {
		for {
			result, err := w.eng.Search(ctx, &types.SearchRequest{
				IndexNames: []string{baseName},
				KbIDs:      []string{kb},
				Filter: map[string]interface{}{
					"type_kwd":      compileKwdWikiPage,
					"available_int": 1,
					"kb_id":         kb,
					field:           targets,
				},
				SelectFields: selectFields,
				Limit:        1000,
			})
			if err != nil {
				return err
			}
			if result == nil || len(result.Chunks) == 0 {
				break
			}
			for _, row := range result.Chunks {
				id := kccommon.MetaString(row, "id")
				if id == "" {
					return fmt.Errorf("remove links to deleted Wiki page: matching row has no id")
				}
				update := make(map[string]interface{})
				if content := kccommon.MetaString(row, "content_with_weight"); content != "" {
					if rewritten := unlinkWikiMarkdown(content, kb, deleted); rewritten != content {
						update["content_with_weight"] = rewritten
					}
				}
				for _, linkField := range []string{"outlinks_kwd", "related_kb_pages_kwd"} {
					links := kccommon.MetaStringSlice(row, linkField)
					filtered := make([]string, 0, len(links))
					for _, link := range links {
						if _, isDeleted := deleted[normalizeWikiLinkSlug(link)]; !isDeleted {
							filtered = append(filtered, link)
						}
					}
					if len(filtered) != len(links) {
						update[linkField] = filtered
					}
				}
				if len(update) == 0 {
					return fmt.Errorf("remove links to deleted Wiki page: search matched %s but found no matching link", id)
				}
				if lexicalFields {
					sources := kccommon.WikiPageLexicalSources(update, row)
					if err := kccommon.PopulateWikiPageLexicalFields(tok, update, sources); err != nil {
						return err
					}
				}
				if err := w.eng.UpdateChunks(ctx, map[string]interface{}{"id": id, "kb_id": kb}, update, baseName, kb); err != nil {
					return fmt.Errorf("remove links to deleted Wiki page from %s: %w", id, err)
				}
				if recorder := w.versionRecorder(); recorder != nil {
					oldContent := kccommon.MetaString(row, "content_with_weight")
					newContent, _ := update["content_with_weight"].(string)
					if newContent == "" {
						newContent = oldContent
					}
					page := kccommon.Product{
						ID: id, DocID: kb, TenantID: tenant, Variant: kccommon.VariantWiki, Merged: true,
						Content: newContent,
						Meta: map[string]any{
							"kind":             "page",
							"slug":             kccommon.MetaString(row, "slug_kwd"),
							"title":            kccommon.MetaString(row, "title_kwd"),
							"page_type":        types.WikiPageCategory(row),
							"topic":            kccommon.MetaString(row, "topic_kwd"),
							"summary":          kccommon.MetaString(row, "summary_with_weight"),
							"entity_names":     kccommon.MetaStringSlice(row, "entity_names_kwd"),
							"source_doc_ids":   kccommon.MetaStringSlice(row, "source_doc_ids"),
							"source_chunk_ids": kccommon.MetaStringSlice(row, "source_chunk_ids"),
							"outlinks":         updateOrExisting(update, row, "outlinks_kwd"),
							"related_kb_pages": updateOrExisting(update, row, "related_kb_pages_kwd"),
						},
					}
					recorder.RecordGenerated(ctx, kb, []kccommon.Product{page}, map[string]string{id: oldContent})
				}
			}
		}
	}
	return nil
}

func updateOrExisting(update map[string]interface{}, row map[string]any, field string) any {
	if value, exists := update[field]; exists {
		return value
	}
	return row[field]
}

func unlinkWikiMarkdown(content, kb string, deleted map[string]struct{}) string {
	return wikiMarkdownLink.ReplaceAllStringFunc(content, func(match string) string {
		parts := wikiMarkdownLink.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		target := wikiArtifactTarget(parts[2], kb)
		if _, isDeleted := deleted[target]; isDeleted {
			return parts[1]
		}
		return match
	})
}

func wikiArtifactTarget(href, kb string) string {
	parsed, err := url.Parse(href)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.EscapedPath(), "/"), "/")
	if len(parts) < 4 || parts[0] != "artifact" || parts[1] != kb {
		return ""
	}
	target, err := url.PathUnescape(strings.Join(parts[2:], "/"))
	if err != nil {
		return ""
	}
	return normalizeWikiLinkSlug(target)
}

func normalizeWikiLinkSlug(slug string) string {
	slug = strings.Trim(strings.TrimSpace(slug), "/")
	slug = strings.ReplaceAll(slug, "_", "-")
	return strings.ToLower(slug)
}

// Comments put on the commits that record a page leaving the dataset. They are
// what tells a removal apart from an edit in the page history.
const (
	pageRemovalByCompilation = "Removed by artifact compilation"
	pageRemovalByDocDelete   = "Removed because its source document was deleted"
)

// datasetStructureSupported reports whether the running doc engine can filter
// the dataset-structure fields (type_kwd + scope_kwd + raw
// compile_kwd) this feature writes/deletes. Infinity, Elasticsearch, and
// OpenSearch support them today; OceanBase/SeekDB/SereneDB have explicit schemas that lack
// these filter keys and would reject the query or silently drop unknown fields.
// The guard is checked at every dataset-structure write/delete/rebuild entry so
// those engines never leave partial state or hit an unknown-filter error.
// It reads the engine injected via engineWriter.eng rather than the process
// global, so the dependency is explicit.
func (w engineWriter) datasetStructureSupported() bool {
	if w.eng == nil {
		// Engine not initialized (unit tests inject a fake engine directly via
		// engineWriter.eng). The guard is only meaningful against a real engine
		// type, so an empty type is treated as supported.
		return true
	}
	switch w.eng.GetType() {
	case "infinity", "elasticsearch", "opensearch", "":
		return true
	default:
		return false
	}
}

// errDatasetStructureUnsupported returns an error (not a silent no-op) naming
// the engine when a dataset-structure operation runs on an unsupported engine.
func (w engineWriter) errDatasetStructureUnsupported() error {
	engineType := ""
	if w.eng != nil {
		engineType = w.eng.GetType()
	}
	return fmt.Errorf("dataset structure graph unsupported on doc engine %q", engineType)
}

// writeMergedBatchSize bounds how many rows each parallel InsertChunks call
// carries, so the DocEngine write fan-out stays granular under the shared pool.
const writeMergedBatchSize = 200

func (w engineWriter) WriteMerged(ctx context.Context, tenant, kb string, products []kccommon.Product) error {
	if len(products) == 0 {
		return nil
	}
	var existingWikiPageContent map[string]string
	recorder := w.versionRecorder()
	if recorder != nil {
		var err error
		existingWikiPageContent, err = recorder.ExistingContent(ctx, tenant, kb, products)
		if err != nil {
			// The compiled page write must not fail because the audit lookup is
			// unavailable. Skip auditing this batch rather than recording an
			// incorrect add commit for a page whose old content is unknown.
			common.Warn("knowledge_compile: failed to load Wiki page content for version history",
				zap.String("kb_id", kb), zap.Error(err))
			recorder = nil
		}
	}
	// Dataset-level telemetry: break the merged set down by compile_kwd so a
	// missing wiki_page at query time can be traced to "WriteMerged never
	// received any wiki_page products" (generation/merge bug) rather than
	// "received then dropped" (downstream delete bug).
	byKwd := map[string]int{}
	hasWikiPage := false
	for _, p := range products {
		byKwd[compileKwdForVariant(p.Variant)]++
		hasWikiPage = hasWikiPage || wikiProductRowType(p) == compileKwdWikiPage
	}
	common.Info("knowledge_compile: WriteMerged dataset-level products",
		zap.String("kb_id", kb),
		zap.String("tenant_id", tenant),
		zap.Int("total", len(products)),
		zap.Any("by_compile_kwd", byKwd),
	)
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	// ES and OpenSearch index pre-tokenized fields. Infinity analyzes the raw
	// title and body itself and maps the logical title fields to one column.
	lexicalFields := hasWikiPage && kccommon.WikiPageUsesLexicalFields(eng)
	var tok tokenizer.Tokenizer
	if lexicalFields {
		var err error
		tok, err = w.datasetTokenizer(ctx, kb)
		if err != nil {
			return err
		}
	}
	// Source-tracing fields: one runID + inputHash + timestamp per WriteMerged
	// call, shared by every shard, so rows from the same execution share
	// plan_kwd and reruns of the same plan share input_hash_kwd.
	now := time.Now()
	runID := common.GenerateUUID()
	inputHash := mergedInputHash(products)
	// Diagnostics: before building merged rows, confirm the incoming products
	// actually carry an embedding. mergedChunkMap only writes q_<dim>_vec when
	// len(p.Vector)>0; if this reports 0 vectors while LoadDocProducts/dedup
	// audits reported vectors, the vector is being dropped somewhere between
	// dedup and WriteMerged.
	{
		vecCount, dims := 0, map[int]int{}
		for _, p := range products {
			if dim := len(p.Vector); dim > 0 {
				vecCount++
				dims[dim]++
			}
		}
		common.Info("knowledge_compile: WriteMerged vector audit",
			zap.String("kb_id", kb),
			zap.Int("products", len(products)),
			zap.Int("with_vector", vecCount),
			zap.Any("vector_dims", dims))
	}
	// Shard the rows and drive the inserts through the shared global pool
	// (docengine-bounded) instead of one monolithic InsertChunks call.
	jobs := make([]CompilerJob, 0, (len(products)+writeMergedBatchSize-1)/writeMergedBatchSize)
	// Build every shard before submitting inserts. A tokenizer failure is a
	// preparation error and must not leave sibling shards partly written.
	// Keep the prepared rows for the history recorder after all inserts succeed.
	written := make([][]map[string]interface{}, 0, cap(jobs))
	for start := 0; start < len(products); start += writeMergedBatchSize {
		end := start + writeMergedBatchSize
		if end > len(products) {
			end = len(products)
		}
		batch := products[start:end]
		chunks := make([]map[string]interface{}, 0, len(batch))
		for _, p := range batch {
			row := mergedChunkMap(tenant, kb, runID, inputHash, now, p)
			if lexicalFields && row["type_kwd"] == compileKwdWikiPage {
				if err := kccommon.PopulateWikiPageLexicalFields(tok, row, kccommon.WikiPageLexicalSources(row, nil)); err != nil {
					return err
				}
			}
			chunks = append(chunks, row)
		}
		written = append(written, chunks)
		jobs = append(jobs, func() error {
			// Telemetry: confirm the bytes actually handed to InsertChunks carry
			// compile_kwd=wiki_page (vs the WriteMerged stats that only reflect
			// the in-memory Variant). If this shows wiki_page but ES returns "",
			// the engine drops the field; if this shows "" too, the map is wrong.
			if len(chunks) > 0 {
				common.Info("knowledge_compile: WriteMerged chunk sample",
					zap.String("kb_id", kb),
					zap.String("compile_kwd", kccommon.MetaString(chunks[0], "compile_kwd")),
					zap.String("variant", string(batch[0].Variant)),
					zap.String("id", kccommon.MetaString(chunks[0], "id")),
				)
			}
			_, err := eng.InsertChunks(ctx, chunks, baseName, kb, "")
			return err
		})
	}
	if err := runCompilerJobs(ctx, jobs); err != nil {
		return err
	}
	if recorder != nil {
		recorder.RecordGenerated(ctx, kb, products, existingWikiPageContent)
	}
	// The merged rows are outside every document, so the chunk history that makes
	// a document restorable does not reach them. Record what this merge wrote, at
	// the version it belongs to, or a restore to this version has no way to know
	// the rows existed.
	for _, rows := range written {
		w.recordArtifactVersions(ctx, kb, rows)
	}
	return nil
}

// WriteMergedStructure writes the dataset-level structure merged rows for a KB
// (G1/G4). Each StructureBucket is a scope_kwd="dataset" row with a stable
// dataset-level id keyed on (template, name, raw compile kind), the folded
// description, the union of source docs/chunks, and the bucket vector. Rows are
// available_int=1 so the dataset-level structure index is searchable; the raw
// compile kind (timeline/graph/mindmap) is stamped on compile_kwd and the
// entity/relation discriminator on type_kwd.
func (w engineWriter) WriteMergedStructure(ctx context.Context, tenant, kb string, buckets []StructureBucket) error {
	if len(buckets) == 0 {
		return nil
	}
	if !w.datasetStructureSupported() {
		return w.errDatasetStructureUnsupported()
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	now := time.Now()
	staleIDs, err := mergeExistingStructureBuckets(ctx, eng, baseName, tenant, kb, buckets)
	if err != nil {
		return err
	}
	tok, err := w.datasetTokenizer(ctx, kb)
	if err != nil {
		return err
	}
	rows := make([]map[string]interface{}, 0, len(buckets))
	for _, b := range buckets {
		if !structureBucketWritable(b) {
			continue
		}
		desc := strings.TrimSpace(b.Description)
		template := structureTemplateIdentity(b.TemplateID, b.TemplateKind)
		bid := datasetLevelStructureID(tenant, kb, template, b)
		ckwd := b.CompileKwd
		if ckwd == "" {
			ckwd = compileKwdStructure
		}
		// content_with_weight is a JSON payload, matching (and the existing
		// wiki projection writer below): the structured fields (from/to/type for
		// relations, name/type for entities) live INSIDE the payload, while
		// from/to are also copied to from_entity_kwd/to_entity_kwd top-level
		// columns for filtering. There is NO relation_type_kwd column — the
		// relation type is carried only in the payload, exactly as does
		var payloadMap map[string]any
		if b.FromEntity != "" || b.ToEntity != "" {
			relType := b.RelationType
			if relType == "" {
				relType = "related"
			}
			payloadMap = map[string]any{
				"from":        b.FromEntity,
				"to":          b.ToEntity,
				"type":        relType,
				"description": desc,
			}
		} else {
			typ := b.Type
			if typ == "" {
				typ = "other"
			}
			payloadMap = map[string]any{
				"name":        b.Name,
				"type":        typ,
				"description": desc,
			}
		}
		payloadBytes, err := json.Marshal(payloadMap)
		if err != nil {
			return err
		}
		payload := string(payloadBytes)
		contentLTKS, contentSMLTKS := tokenizeWikiGraphContent(tok, "", kccommon.PayloadDescription(payloadMap, nil))
		row := map[string]interface{}{
			// Stable dataset-level id keyed on the template-scoped entity name or
			// relation identity plus the raw compile kind.
			"id":                   bid,
			"doc_id":               kb,
			"kb_id":                kb,
			"available_int":        1,
			"compile_kwd":          types.CanonicalCompilationKind(kccommon.FirstNonEmpty(b.TemplateKind, ckwd)),
			"scope_kwd":            "dataset",
			"content_with_weight":  payload,
			"content_ltks":         contentLTKS,
			"content_sm_ltks":      contentSMLTKS,
			"source_doc_ids":       b.SourceDocIDs,
			"source_chunk_ids":     b.SourceChunkIDs,
			"create_time":          now.Format("2006-01-02 15:04:05"),
			"create_timestamp_flt": float64(now.Unix()),
		}
		if b.TemplateID != "" {
			row["compilation_template_ids"] = []string{b.TemplateID}
		}
		if b.TemplateVersion > 0 {
			row["compilation_template_version_int"] = b.TemplateVersion
		}
		if b.FromEntity != "" || b.ToEntity != "" {
			// relation row: carries from/to entities; kind=relation, no name_kwd.
			row["type_kwd"] = "relation"
			row["from_entity_kwd"] = b.FromEntity
			row["to_entity_kwd"] = b.ToEntity
			// prop_kwd / from_type_kwd / to_type_kwd are the ontology view's
			// input: the property name and the endpoint classes. They are values
			// here, never column names, so the template vocabulary is free to
			// change without a schema change.
			if b.RelationType != "" {
				// Written verbatim (not through structureRelationType): the doc
				// rows carry the model's own spelling and the ontology view keys
				// its counts by it, so both levels must agree on the raw value.
				// Normalisation stays where it belongs — in the bucket identity.
				row["prop_kwd"] = b.RelationType
			}
			if b.FromType != "" {
				row["from_type_kwd"] = b.FromType
			}
			if b.ToType != "" {
				row["to_type_kwd"] = b.ToType
			}
		} else {
			row["type_kwd"] = "entity"
			row["name_kwd"] = strings.ToLower(b.Name)
			row["entity_type_kwd"] = b.Type
			if b.MentionCount > 0 {
				row["mention_count_int"] = b.MentionCount
			}
			// The folded datatype attributes: the same json column the doc
			// rows carry, so both scopes decode through one reader.
			if len(b.Attr) > 0 {
				row["attr"] = b.Attr
			}
			// An action's execution contract, plus the parallel array that makes
			// "which actions still lack authorization" one query. Both are
			// written from the same value so they cannot disagree; the reader
			// still treats an empty {"_v":1} as "all missing", because rows
			// compiled before the column existed have an empty array too.
			if !b.Contract.IsEmpty() {
				row["contract"] = b.Contract
				row["contract_missing_kwd"] = common.ContractMissingFields(b.Contract)
			}
		}
		if len(b.Vector) > 0 {
			row[common.VectorColumnName(len(b.Vector))] = f32ToF64Slice(b.Vector)
		}
		rows = append(rows, row)
	}
	// Write one kg_build_meta build-marker row per raw compile kind (the bucket
	// model is keyed by raw kind; template-id granularity is a follow-up when the
	// bucket key gains a template dimension). The marker is available_int=0 and
	// carries create_timestamp_flt as its timestamp (build_timestamp_flt is a
	// _META_ROW_KWD legacy field NOT present in the Infinity/ES/OS schemas
	// so writing it would fail with an undefined-column error). It is a
	// write/delete-side marker — GET discovery does NOT read it (it scans
	// type_kwd=["entity"] rows instead).
	seenKwd := map[string]bool{}
	for _, b := range buckets {
		ckwd := b.CompileKwd
		if ckwd == "" {
			ckwd = compileKwdStructure
		}
		if seenKwd[ckwd] {
			continue
		}
		seenKwd[ckwd] = true
		rows = append(rows, map[string]interface{}{
			"id":                   "dataset_build_meta_" + hashStr(tenant+"\x00"+kb+"\x00"+ckwd),
			"doc_id":               kb,
			"kb_id":                kb,
			"available_int":        0,
			"compile_kwd":          types.CanonicalCompilationKind(kccommon.FirstNonEmpty(b.TemplateKind, ckwd)),
			"scope_kwd":            "dataset",
			"type_kwd":             "kg_build_meta",
			"create_time":          now.Format("2006-01-02 15:04:05"),
			"create_timestamp_flt": float64(now.Unix()),
		})
	}
	if len(rows) == 0 {
		return nil
	}
	// A rebuilt fold replaces the whole row, so the verdict it carried has to be
	// handed back first. Every row here is template-stamped, and the stale
	// deletions below run after the inserts, so the old rows are still readable.
	kccommon.CarryOver(ctx, eng, baseName, kb, rows)
	// Insert in bounded batches, matching writeMergedBatchSize.
	jobs := make([]CompilerJob, 0, (len(rows)+writeMergedBatchSize-1)/writeMergedBatchSize)
	for start := 0; start < len(rows); start += writeMergedBatchSize {
		end := start + writeMergedBatchSize
		if end > len(rows) {
			end = len(rows)
		}
		batch := rows[start:end]
		jobs = append(jobs, func() error {
			_, err := eng.InsertChunks(ctx, batch, baseName, kb, "")
			return err
		})
	}
	if err := runCompilerJobs(ctx, jobs); err != nil {
		return err
	}
	if len(staleIDs) > 0 {
		if _, err := eng.DeleteChunks(ctx, map[string]interface{}{"id": staleIDs, "kb_id": kb}, baseName, kb); err != nil {
			return fmt.Errorf("structure merge remove superseded rows: %w", err)
		}
		// A superseded row re-keyed under a new id has to be retracted in the
		// history too, or a restore would bring the old key back alongside the new
		// one.
		w.recordArtifactRemovals(ctx, kb, staleIDs)
	}
	w.recordArtifactVersions(ctx, kb, rows)
	return nil
}

func mergeExistingStructureBuckets(ctx context.Context, eng engine.DocEngine, baseName, tenant, kb string, buckets []StructureBucket) ([]string, error) {
	byIdentity := make(map[string]int, len(buckets))
	// Class-agnostic lookup for existing rows that carry no class (see
	// structureBucketNameIdentity). It is only usable when one bucket owns the
	// name: with several classes there is no way to tell which one such a row
	// belonged to, and guessing would file its sources under the wrong class.
	byNameIdentity := make(map[string]int, len(buckets))
	nameIdentityAmbiguous := make(map[string]bool, 4)
	compileKinds := make([]string, 0, len(buckets))
	for i := range buckets {
		byIdentity[structureBucketIdentity(buckets[i])] = i
		nameIdentity := structureBucketNameIdentity(buckets[i])
		if _, seen := byNameIdentity[nameIdentity]; seen {
			nameIdentityAmbiguous[nameIdentity] = true
		} else {
			byNameIdentity[nameIdentity] = i
		}
		compileKinds = common.AppendUnique(compileKinds, []string{structureCompileKind(buckets[i].CompileKwd)})
	}
	if len(byIdentity) == 0 {
		return nil, nil
	}

	const pageSize = 500
	stale := map[string]bool{}
	for offset := 0; ; offset += pageSize {
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames: []string{baseName},
			KbIDs:      []string{kb},
			SelectFields: []string{
				"id", "compile_kwd", "compilation_template_ids",
				"type_kwd", "name_kwd", "entity_type_kwd", "from_entity_kwd", "to_entity_kwd",
				"prop_kwd", "from_type_kwd", "to_type_kwd",
				"content_with_weight", "kc_payload", "source_doc_ids", "source_chunk_ids",
				// The stored attributes are folded in below: a batch that
				// recompiles one document still has to keep the attribute values
				// the other documents contributed to the same instance.
				"attr",
				// Same reason for the contract, with a stricter rule: the stored
				// value wins unless this batch quotes the field again.
				"contract",
			},
			Filter: map[string]interface{}{
				"kb_id":       kb,
				"scope_kwd":   "dataset",
				"compile_kwd": compileKinds,
				"type_kwd":    []string{"entity", "relation"},
			},
			Offset: offset,
			Limit:  pageSize,
		})
		if err != nil {
			return nil, fmt.Errorf("structure merge load existing rows: %w", err)
		}
		for _, row := range res.Chunks {
			identity := structureRowIdentity(row)
			idx, ok := byIdentity[identity]
			if !ok {
				// The name-level fallback covers the two directions a class can be
				// missing: the stored row carries none (written before classes were
				// part of the identity) or this batch could not resolve one
				// (its endpoint entity was compiled in an earlier pass). Both mean
				// one side has no class to disagree about; a row and a bucket that
				// each state a different class must never be folded together.
				nameIdentity := structureRowNameIdentity(row)
				if candidate, seen := byNameIdentity[nameIdentity]; seen && !nameIdentityAmbiguous[nameIdentity] &&
					(structureRowClassless(row) || structureBucketClassless(buckets[candidate])) {
					idx, ok = candidate, true
				}
			}
			if !ok {
				continue
			}
			bucket := &buckets[idx]
			if !structureBucketWritable(*bucket) {
				continue
			}
			bucket.SourceDocIDs = common.AppendUnique(bucket.SourceDocIDs, firstStringSlice(row["source_doc_ids"]))
			bucket.SourceChunkIDs = common.AppendUnique(bucket.SourceChunkIDs, firstStringSlice(row["source_chunk_ids"]))
			bucket.Attr = mergeBucketAttrs(bucket.Attr, chunkJSONObject(row["attr"]))
			// The contract folds the other way round: the stored row is the base
			// and this batch may only overwrite the fields it quotes. That is the
			// whole protection an operator's edit needs — no origin column, no
			// manual-fields mask, no override table.
			bucket.Contract = common.ParseActionContract(row["contract"]).MergeExtracted(bucket.Contract)
			payload := structureRowPayload(row)
			if bucket.FromEntity == "" && bucket.ToEntity == "" {
				existingType := structureString(row["entity_type_kwd"])
				if existingType == "" {
					existingType = structureString(payload["type"])
				}
				bucket.Type = preferredStructureEntityType(existingType, bucket.Type)
			} else {
				// Relation bucket: keep the endpoint classes already stored when
				// this batch could not resolve them (its endpoint entity was
				// compiled in an earlier pass), so a partial rewrite never drops
				// a relation off the ontology graph.
				if bucket.FromType == "" {
					bucket.FromType = structureString(row["from_type_kwd"])
				}
				if bucket.ToType == "" {
					bucket.ToType = structureString(row["to_type_kwd"])
				}
			}
			id := structureString(row["id"])
			newID := datasetLevelStructureID(tenant, kb, structureTemplateIdentity(bucket.TemplateID, bucket.TemplateKind), *bucket)
			if id != "" && id != newID {
				stale[id] = true
			}
		}
		if len(res.Chunks) < pageSize {
			break
		}
	}
	ids := make([]string, 0, len(stale))
	for id := range stale {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, nil
}

func structureCompileKind(compileKwd string) string {
	if compileKwd = strings.TrimSpace(compileKwd); compileKwd != "" {
		return types.CanonicalCompilationKind(compileKwd)
	}
	return "graph"
}

func structureRelationType(value string) string {
	value = strings.ToLower(strings.Join(strings.Fields(value), " "))
	if value == "" {
		return "related"
	}
	return value
}

func structureBucketWritable(bucket StructureBucket) bool {
	return strings.TrimSpace(bucket.Name) != "" && strings.TrimSpace(bucket.Description) != ""
}

func structureBucketIdentity(bucket StructureBucket) string {
	template := structureTemplateIdentity(bucket.TemplateID, bucket.TemplateKind)
	compileKwd := structureCompileKind(bucket.CompileKwd)
	if bucket.FromEntity != "" || bucket.ToEntity != "" {
		return "relation\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(bucket.FromEntity) + "\x00" + structureEntityTypeKey(bucket.FromType) + "\x00" + structureRelationType(bucket.RelationType) + "\x00" + normalizedStructureEntityName(bucket.ToEntity) + "\x00" + structureEntityTypeKey(bucket.ToType)
	}
	return "entity\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(bucket.Name) + "\x00" + structureEntityTypeKey(bucket.Type)
}

func structureRowIdentity(row map[string]interface{}) string {
	templateID := ""
	if ids := firstStringSlice(row["compilation_template_ids"]); len(ids) > 0 {
		templateID = ids[0]
	}
	template := structureTemplateIdentity(templateID, types.CompilationKind(row))
	compileKwd := structureCompileKind(types.CompilationKind(row))
	payload := structureRowPayload(row)
	if strings.EqualFold(structureRowType(row), "relation") {
		from := structureString(row["from_entity_kwd"])
		to := structureString(row["to_entity_kwd"])
		if from == "" {
			from = structureString(payload["from"])
		}
		if to == "" {
			to = structureString(payload["to"])
		}
		return "relation\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(from) + "\x00" + structureEntityTypeKey(structureRowEndpointType(row, "from")) + "\x00" + structureRelationType(structureString(payload["type"])) + "\x00" + normalizedStructureEntityName(to) + "\x00" + structureEntityTypeKey(structureRowEndpointType(row, "to"))
	}
	name := structureString(row["name_kwd"])
	if name == "" {
		name = structureString(payload["name"])
	}
	typ := structureString(row["entity_type_kwd"])
	if typ == "" {
		typ = structureString(payload["type"])
	}
	return "entity\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(name) + "\x00" + structureEntityTypeKey(typ)
}

// structureRowEndpointType reads one endpoint class off a relation row, falling
// back to the payload the same way the other structure fields do.
func structureRowEndpointType(row map[string]interface{}, side string) string {
	if value := structureString(row[side+"_type_kwd"]); value != "" {
		return value
	}
	return structureString(structureRowPayload(row)[side+"_type"])
}

// structureBucketNameIdentity is structureBucketIdentity with the classes left
// out. It is the fallback lookup for rows whose class columns are empty: before
// classes were part of the identity, an instance the model could not classify
// ("other") was folded into the same row as its classified namesake, so those
// rows must still find that bucket instead of being deleted as superseded.
func structureBucketNameIdentity(bucket StructureBucket) string {
	template := structureTemplateIdentity(bucket.TemplateID, bucket.TemplateKind)
	compileKwd := structureCompileKind(bucket.CompileKwd)
	if bucket.FromEntity != "" || bucket.ToEntity != "" {
		return "relation\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(bucket.FromEntity) + "\x00" + structureRelationType(bucket.RelationType) + "\x00" + normalizedStructureEntityName(bucket.ToEntity)
	}
	return "entity\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(bucket.Name)
}

// structureRowNameIdentity is structureRowIdentity with the classes left out.
func structureRowNameIdentity(row map[string]interface{}) string {
	templateID := ""
	if ids := firstStringSlice(row["compilation_template_ids"]); len(ids) > 0 {
		templateID = ids[0]
	}
	template := structureTemplateIdentity(templateID, types.CompilationKind(row))
	compileKwd := structureCompileKind(types.CompilationKind(row))
	payload := structureRowPayload(row)
	if strings.EqualFold(structureRowType(row), "relation") {
		from := structureString(row["from_entity_kwd"])
		to := structureString(row["to_entity_kwd"])
		if from == "" {
			from = structureString(payload["from"])
		}
		if to == "" {
			to = structureString(payload["to"])
		}
		return "relation\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(from) + "\x00" + structureRelationType(structureString(payload["type"])) + "\x00" + normalizedStructureEntityName(to)
	}
	name := structureString(row["name_kwd"])
	if name == "" {
		name = structureString(payload["name"])
	}
	return "entity\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(name)
}

// structureBucketClassless reports whether an incoming bucket states no class at
// all. Only such a bucket may adopt a stored row that does state one: the classes
// the row carries are then copied into the bucket (see the endpoint-class copy in
// mergeExistingStructureBuckets), so the row that replaces it keeps them.
func structureBucketClassless(bucket StructureBucket) bool {
	if bucket.FromEntity != "" || bucket.ToEntity != "" {
		return structureEntityTypeKey(bucket.FromType) == "" && structureEntityTypeKey(bucket.ToType) == ""
	}
	return structureEntityTypeKey(bucket.Type) == ""
}

// structureRowClassless reports whether a stored row carries no class at all.
// Only such a row may fall back to the name-level lookup: a row that states a
// class must never be merged into a bucket of another class.
func structureRowClassless(row map[string]interface{}) bool {
	if strings.EqualFold(structureRowType(row), "relation") {
		return structureEntityTypeKey(structureRowEndpointType(row, "from")) == "" && structureEntityTypeKey(structureRowEndpointType(row, "to")) == ""
	}
	typ := structureString(row["entity_type_kwd"])
	if typ == "" {
		typ = structureString(structureRowPayload(row)["type"])
	}
	return structureEntityTypeKey(typ) == ""
}

func structureRowType(row map[string]interface{}) string {
	return structureString(row["type_kwd"])
}

func structureRowPayload(row map[string]interface{}) map[string]interface{} {
	// The payload is content_with_weight verbatim ( json.dumps's it there)
	// there is no separate payload column.
	if value := structureString(row["content_with_weight"]); value != "" {
		var payload map[string]interface{}
		if json.Unmarshal([]byte(value), &payload) == nil {
			return payload
		}
	}
	return map[string]interface{}{}
}

func structureString(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case []string:
		if len(typed) > 0 {
			return strings.TrimSpace(typed[0])
		}
	case []interface{}:
		if len(typed) > 0 {
			if text, ok := typed[0].(string); ok {
				return strings.TrimSpace(text)
			}
		}
	}
	return ""
}

// DeleteStructureForDocs removes dataset-level structure rows whose source docs
// are all gone (G3, mirroring dataset_structure_merger._cleanup_deleted_docs)
// A structure dataset row that still has any non-deleted source doc survives; a
// row whose source_doc_ids are a subset of the deleted set is a ghost and is
// removed. This is best-effort in the sense that rows without any source_doc_ids
// are untouched (they may predate source tracking).
func (w engineWriter) DeleteStructureForDocs(ctx context.Context, tenant, kb string, deletedDocIDs []string) error {
	if len(deletedDocIDs) == 0 {
		return nil
	}
	if !w.datasetStructureSupported() {
		return w.errDatasetStructureUnsupported()
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	deleted := make(map[string]bool, len(deletedDocIDs))
	for _, d := range deletedDocIDs {
		deleted[d] = true
	}
	// Page through structure dataset rows (mirroring StripMergedSources) so a
	// dataset with more than one page of rows does not leave ghosts past the cap
	// surviving silently.
	const pageSize = 500
	var ghostIDs []string
	// Raw compile kinds whose entity/relation rows were declared ghosts; used to
	// drop a now-empty kind's kg_build_meta build marker after cleanup.
	affectedKinds := map[string]bool{}
	for offset := 0; ; offset += pageSize {
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames:   []string{baseName},
			KbIDs:        []string{kb},
			SelectFields: []string{"id", "source_doc_ids", "compile_kwd"},
			// Match dataset-scope entity/relation rows across ALL structure kinds
			// (timeline/graph/memory_facts/mindmap), which now each stamp their
			// raw compile_kwd; type_kwd ∈ {entity,relation} + scope_kwd=dataset
			// is the kind-agnostic predicate: it selects those rows whichever
			// template produced them.
			Filter: map[string]interface{}{
				"kb_id":     kb,
				"scope_kwd": "dataset",
				"type_kwd":  []string{"entity", "relation"},
			},
			Offset: offset,
			Limit:  pageSize,
		})
		if err != nil {
			return fmt.Errorf("structure ghost scan: %w", err)
		}
		if len(res.Chunks) == 0 {
			break
		}
		for _, c := range res.Chunks {
			id, _ := c["id"].(string)
			if id == "" {
				continue
			}
			srcs := firstStringSlice(c["source_doc_ids"])
			if len(srcs) == 0 {
				continue // no source tracking; not safe to declare a ghost
			}
			allGone := true
			for _, s := range srcs {
				if !deleted[s] {
					allGone = false
					break
				}
			}
			if allGone {
				ghostIDs = append(ghostIDs, id)
				if ckwd, _ := c["compile_kwd"].(string); ckwd != "" {
					affectedKinds[ckwd] = true
				}
			}
		}
		if len(res.Chunks) < pageSize {
			break
		}
	}
	if len(ghostIDs) == 0 {
		return nil
	}
	if _, err := eng.DeleteChunks(ctx, map[string]interface{}{"id": ghostIDs, "kb_id": kb}, baseName, kb); err != nil {
		return fmt.Errorf("structure ghost cleanup: %w", err)
	}
	// The ghost rows are dataset-level artifacts: nothing in a document's chunk
	// history records them, so the retraction is stamped here or a restore brings
	// them back.
	w.recordArtifactRemovals(ctx, kb, ghostIDs)
	// Drop the kg_build_meta build marker for any raw kind that no longer has an
	// entity/relation row.
	for ckwd := range affectedKinds {
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames:   []string{baseName},
			KbIDs:        []string{kb},
			SelectFields: []string{"id"},
			Filter: map[string]interface{}{
				"kb_id":       kb,
				"scope_kwd":   "dataset",
				"compile_kwd": ckwd,
				"type_kwd":    []string{"entity", "relation"},
			},
			Limit: 1,
		})
		if err != nil {
			return fmt.Errorf("structure meta check (kind %s): %w", ckwd, err)
		}
		if len(res.Chunks) > 0 {
			continue // still has entity/relation rows; keep the marker
		}
		markerFilter := map[string]interface{}{
			"kb_id":       kb,
			"scope_kwd":   "dataset",
			"compile_kwd": ckwd,
			"type_kwd":    "kg_build_meta",
		}
		// The marker is a dataset-level row too: name it before it goes.
		markerIDs := w.datasetArtifactIDs(ctx, tenant, kb, markerFilter)
		if _, err := eng.DeleteChunks(ctx, markerFilter, baseName, kb); err != nil {
			return fmt.Errorf("structure meta cleanup (kind %s): %w", ckwd, err)
		}
		w.recordArtifactRemovals(ctx, kb, markerIDs)
	}
	return nil
}

// datasetLevelStructureID builds the stable dataset-level id for a structure
// bucket, keyed on template, name, class, compile kind, and relation type (plus
// the endpoint classes for relations). It must be deterministic so an
// incremental merge read-modify-writes the same row (and a rebuild clean removes
// it). Including the raw compile kind keeps timeline/graph/mindmap buckets from
// colliding in the same dataset namespace; including the relation type keeps two
// relation types between the same endpoints (e.g. "causes" vs "contradicts")
// from colliding into one id.
//
// The classes are part of the id for the same reason they are part of the fold
// key: a dataset row states one class, so two classes sharing a name must be two
// rows rather than one row that answers a class filter incorrectly.
func datasetLevelStructureID(tenant, kb, template string, b StructureBucket) string {
	identity := template + "\x00" + normalizedStructureEntityName(b.Name) + "\x00" + structureEntityTypeKey(b.Type) + "\x00" + structureCompileKind(b.CompileKwd)
	if b.RelationType != "" {
		identity += "\x00" + structureRelationType(b.RelationType) + "\x00" + structureEntityTypeKey(b.FromType) + "\x00" + structureEntityTypeKey(b.ToType)
	}
	return "dataset_structure_" + hashStr(tenant+"\x00"+kb+"\x00"+identity)
}

// f32ToF64Slice converts a float32 vector to float64 for the engine's dense
// vector column (the engine stores q_*_vec as float64).
func f32ToF64Slice(v []float32) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = float64(x)
	}
	return out
}

func wikiProductRowType(p kccommon.Product) string {
	if p.Variant != kccommon.VariantWiki {
		return ""
	}
	return "wiki_" + kccommon.FirstNonEmpty(kccommon.MetaString(p.Meta, "kind"), "page")
}

// mergedChunkMap builds the chunk-index document for a dataset-level merged
// product. It uses the dataset-level idempotency key as `id`, never the
// per-doc key, and is always available_int=1 (searchable).
//
// runID and inputHash carry the minimal source-tracing fields: runID is the
// execution identifier shared by every row of one WriteMerged call (plan_kwd),
// inputHash is the canonical input fingerprint shared by reruns of the same
// plan (input_hash_kwd), and now stamps both wall-clock audit fields. We
// deliberately do not write the full PLAN JSON into the engine.
func mergedChunkMap(tenant, kb, runID, inputHash string, now time.Time, p kccommon.Product) map[string]interface{} {
	srcDocIDs := kccommon.MetaStringSlice(p.Meta, "source_doc_ids")
	srcChunkIDs := kccommon.MetaStringSlice(p.Meta, "source_chunk_ids")
	m := map[string]interface{}{
		"id":            datasetLevelID(tenant, kb, p),
		"doc_id":        kb,
		"kb_id":         kb,
		"available_int": 1,
		// scope_kwd marks this row as dataset-level (O1=B). It is the unified
		// doc/dataset discriminator across all compile types; wiki merged rows now
		// carry scope_kwd="dataset" alongside available_int=1 so the consumer and
		// clean paths can filter by scope instead of (only) available_int.
		"scope_kwd":            "dataset",
		"compile_kwd":          types.CanonicalCompilationKind(kccommon.FirstNonEmpty(p.Kind, string(p.Variant))),
		"content_with_weight":  p.Content,
		"source_doc_ids":       srcDocIDs,
		"source_chunk_ids":     srcChunkIDs,
		"plan_kwd":             runID,
		"input_hash_kwd":       inputHash,
		"create_time":          now.Format("2006-01-02 15:04:05"),
		"create_timestamp_flt": float64(now.Unix()),
	}
	if kind := wikiProductRowType(p); kind != "" {
		m["type_kwd"] = kind
	}
	// wiki_incremental port: preserve the original creation timestamp across a
	// page merge. If the incoming merged product already carries
	// created_at_unix (restored by the Reader from create_timestamp_flt), reuse
	// it; otherwise stamp a fresh now() (first creation). This is what stops every
	// rebuild from re-stamping the creation time.
	if v, ok := metaFloat(p.Meta, "created_at_unix"); ok {
		m["create_timestamp_flt"] = v
		// Rebuild the human-readable form from the preserved unix time.
		m["create_time"] = time.Unix(int64(v), 0).Format("2006-01-02 15:04:05")
	}
	// Carry wiki metadata onto the merged row so the dataset-level
	// products retain their category, topic, title, and rendered page body.
	//
	// slug_kwd follows the writer contract: it is
	// stored as the full "<page_type>/<slug>" form so GetWikiPage's filter
	// (page_type + "/" + slug) matches directly.
	pageType := kccommon.MetaString(p.Meta, "page_type")
	if slug := kccommon.MetaString(p.Meta, "slug"); slug != "" {
		// Normalize to the full "<page_type>/<slug>" form ( writer
		// contract). Idempotent: slugs that already carry the prefix are kept.
		fullSlug := slug
		if pageType != "" && !strings.Contains(slug, "/") {
			fullSlug = pageType + "/" + slug
		}
		m["slug_kwd"] = fullSlug
	}
	if v := kccommon.MetaString(p.Meta, "title"); v != "" {
		m["title_kwd"] = v
	}
	if pageType != "" {
		m["entity_type_kwd"] = pageType
	}
	if v := kccommon.NormalizeWikiTopicPath(kccommon.MetaString(p.Meta, "topic")); v != "" {
		m["topic_kwd"] = v
	}
	if v := kccommon.MetaString(p.Meta, "plan_group"); v != "" {
		m["plan_group_kwd"] = v
	}
	if v := kccommon.MetaString(p.Meta, "generation"); v != "" {
		m["generation_kwd"] = v
	}
	if v := kccommon.MetaString(p.Meta, "summary"); v != "" {
		m["summary_with_weight"] = v
	}
	if v := kccommon.MetaStringSlice(p.Meta, "entity_names"); len(v) > 0 {
		m["entity_names_kwd"] = v
	}
	if v := kccommon.MetaStringSlice(p.Meta, "related_kb_pages"); len(v) > 0 {
		m["related_kb_pages_kwd"] = v
	}
	if v := kccommon.MetaStringSlice(p.Meta, "outlinks"); len(v) > 0 {
		m["outlinks_kwd"] = v
	}
	// Persist the merged product's embedding under the dimension-suffixed column
	// used elsewhere in the index, so dataset-level rows remain vector-searchable
	// and the Reader can reconstruct them (otherwise the vector is silently
	// dropped and KNN search returns nothing for merged rows).
	if dim := len(p.Vector); dim > 0 {
		m[common.VectorColumnName(dim)] = p.Vector
	}
	return m
}

// DeleteDocLevelForDocs removes the per-document (doc-level) products of every
// deleted doc in a single DocEngine call. The table is scoped to the dataset
// (kb), and merged rows carry doc_id == kb, so filtering on doc_id IN
// deletedDocIDs can only match the per-document products of the deleted docs.
func (w engineWriter) DeleteDocLevelForDocs(ctx context.Context, tenant, kb string, deletedDocIDs []string) error {
	if len(deletedDocIDs) == 0 {
		return nil
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	_, err := eng.DeleteChunks(ctx, map[string]interface{}{
		"doc_id": deletedDocIDs,
	}, baseName, kb)
	return err
}

// StripMergedSources removes deletedDocIDs from the source_doc_ids array of
// every dataset-level (available_int=1) product for the dataset. The query filters
// on source_doc_ids IN deletedDocIDs so the engine only returns rows that
// actually reference a deleted doc (intersection pushed down); the survivors'
// source arrays are rewritten in a single update pass driven by the shared
// pool, and any product whose array became empty is deleted in one call. The
// deleted docs' products themselves are never loaded into memory.
func (w engineWriter) StripMergedSources(ctx context.Context, tenant, kb string, deletedDocIDs []string) error {
	if len(deletedDocIDs) == 0 {
		return nil
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	delSet := make(map[string]bool, len(deletedDocIDs))
	for _, d := range deletedDocIDs {
		delSet[d] = true
	}

	const batchSize = 2000
	var toDeleteIDs []string
	var artifactDeleteIDs []string
	var jobs []CompilerJob
	offset := 0
	for {
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames: []string{baseName},
			KbIDs:      []string{kb},
			// available_int=1 isolates dataset-level rows; source_doc_ids IN
			// deletedDocIDs pushes the intersection test into the engine so only
			// rows that actually reference a deleted doc are returned (Infinity
			// array IN means "contains at least one of").
			Filter: map[string]interface{}{
				"available_int":  1,
				"source_doc_ids": deletedDocIDs,
			},
			SelectFields: []string{"id", "source_doc_ids", "type_kwd", "compile_kwd"},
			// Same reason as the clear sweep: an unordered offset scan can miss a
			// row, and the survivor keeps a deleted document in its sources.
			OrderBy: (&types.OrderByExpr{}).Asc("id"),
			Limit:   batchSize,
			Offset:  offset,
		})
		if err != nil {
			return err
		}
		if len(res.Chunks) == 0 {
			break
		}
		for _, c := range res.Chunks {
			id, _ := c["id"].(string)
			if id == "" {
				continue
			}
			src := kccommon.MetaStringSlice(c, "source_doc_ids")
			kept := make([]string, 0, len(src))
			changed := false
			for _, d := range src {
				if delSet[d] {
					changed = true
					continue
				}
				kept = append(kept, d)
			}
			if !changed {
				continue
			}
			if len(kept) == 0 {
				toDeleteIDs = append(toDeleteIDs, id)
				// A page is retracted in its own commit chain below; any other row
				// is a dataset-level artifact that only this timeline can name.
				if kind := types.CompilationRowType(c); kind != compileKwdWikiPage && kind != compileKwdWikiSection {
					artifactDeleteIDs = append(artifactDeleteIDs, id)
				}
				continue
			}
			keptCopy := append([]string(nil), kept...)
			idCopy := id
			jobs = append(jobs, func() error {
				if err := eng.UpdateChunks(ctx, map[string]interface{}{"id": idCopy},
					map[string]interface{}{"source_doc_ids": keptCopy}, baseName, kb); err != nil {
					return err
				}
				// The row changed without being rewritten, so the history has to
				// record it as it now stands: a snapshot left showing the old source
				// list would hand a restore a row that still points at a deleted
				// document. The row is read back after the update - a partial update
				// only names the fields it moved - and the new source list is what
				// says it moved.
				if row := w.artifactRowAfterUpdate(ctx, baseName, kb, idCopy); row != nil {
					row["source_doc_ids"] = keptCopy
					w.recordArtifactVersions(ctx, kb, []map[string]any{row})
				}
				return nil
			})
		}
		if len(res.Chunks) < batchSize {
			break
		}
		offset += batchSize
	}
	if err := runCompilerJobs(ctx, jobs); err != nil {
		return err
	}
	if len(toDeleteIDs) > 0 {
		// A page that lost its last source document leaves the dataset here, so the
		// timeline has to record the removal with the same fidelity as a delete.
		if recorder := w.versionRecorder(); recorder != nil {
			recorder.RecordRemovals(ctx, tenant, kb, toDeleteIDs, pageRemovalByDocDelete)
		}
		if _, err := eng.DeleteChunks(ctx, map[string]interface{}{
			"id":    toDeleteIDs,
			"kb_id": kb,
		}, baseName, kb); err != nil {
			return err
		}
		w.recordArtifactRemovals(ctx, kb, artifactDeleteIDs)
	}
	return nil
}

// artifactRowAfterUpdate reads a row back after a partial update so the history can
// record the whole of it. A partial update only names the fields it moved, and a
// snapshot rebuilt from those alone would carry a body-less row.
//
// A failed read returns nil: the update has already landed, so failing the compile
// would not undo it - it would only stop the rest of the strip and leave the
// history missing a row that is reported.
func (w engineWriter) artifactRowAfterUpdate(ctx context.Context, baseName, kb, id string) map[string]any {
	if w.eng == nil {
		return nil
	}
	raw, err := w.eng.GetChunk(ctx, baseName, id, []string{kb})
	if err != nil {
		common.Warn("knowledge_compile: failed to read a stripped row back for the artifact history",
			zap.String("kb_id", kb), zap.String("id", id), zap.Error(err))
		return nil
	}
	row, ok := raw.(map[string]interface{})
	if !ok || row == nil {
		return nil
	}
	return row
}

// canonicalKey derives a stable cluster key for a merged product.
func canonicalKey(p kccommon.Product) string {
	if slug, ok := p.Meta["slug"].(string); ok && slug != "" {
		return slug
	}
	if p.Meta["name"] != nil {
		name, _ := p.Meta["name"].(string)
		typ, _ := p.Meta["entity_type"].(string)
		if typ == "" {
			typ, _ = p.Meta["type"].(string)
		}
		if name != "" {
			return hashStr(name + "\x00" + typ)
		}
	}
	return hashStr(p.Content)
}

// datasetLevelID is the dataset-level idempotency key: a stable hash of
// (tenant, kb, variant, canonical cluster key).
func datasetLevelID(tenant, kb string, p kccommon.Product) string {
	return hashStr(tenant + "\x00" + kb + "\x00" + string(p.Variant) + "\x00" + canonicalKey(p))
}

func hashStr(s string) string {
	return common.SHA256Hex(s)
}

// mergedInputHash derives a canonical SHA-256 fingerprint of a WriteMerged
// batch's input evidence: the union of source_doc_ids across all products,
// sorted and deduped. Reruns of the same plan (same input documents) share the
// fingerprint, so input_hash_kwd distinguishes "same plan content" across
// executions while plan_kwd separates individual runs.
func mergedInputHash(products []kccommon.Product) string {
	seen := make(map[string]struct{}, 16)
	docs := make([]string, 0, 16)
	for _, p := range products {
		for _, d := range kccommon.MetaStringSlice(p.Meta, "source_doc_ids") {
			if _, ok := seen[d]; ok {
				continue
			}
			seen[d] = struct{}{}
			docs = append(docs, d)
		}
	}
	sort.Strings(docs)
	return hashStr(strings.Join(docs, "\n"))
}

// metaFloat extracts a float64 from a map value that may be boxed as float64,
// int64, int, or string — the engine/JSON round-trip does not guarantee a
// single numeric type. Used to recover create_timestamp_flt so the reader can
// preserve the original creation time across a page merge.
func metaFloat(m map[string]any, key string) (float64, bool) {
	switch v := m[key].(type) {
	case float64:
		return v, true
	case int64:
		return float64(v), true
	case int:
		return float64(v), true
	case string:
		var f float64
		if _, err := fmt.Sscanf(v, "%f", &f); err == nil {
			return f, true
		}
	}
	return 0, false
}

// firstStringSlice extracts a []string from an engine row value, tolerating both
// []string and []any forms; it returns nil when the value is not a string slice.
func firstStringSlice(v any) []string {
	switch s := v.(type) {
	case []string:
		return s
	case []any:
		out := make([]string, 0, len(s))
		for _, x := range s {
			if str, ok := x.(string); ok {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}

// KwdToVariant maps a stored compilation kind to its execution variant.
func KwdToVariant(kwd string) (kccommon.Variant, error) {
	switch kwd {
	case compileKwdWikiPage, compileKwdWikiSection, compileKwdWikiEntity, compileKwdWikiRelation:
		return kccommon.VariantWiki, nil
	case string(kccommon.VariantTree), string(kccommon.VariantMindmap):
		return kccommon.Variant(kwd), nil
	}
	// Structure products stamp the inferred compile kind verbatim (hypergraph /
	// list / set / timeline / page_index / graph / ... — see structure.InferType),
	// NOT the collapsed "structure" variant. Map the three fixed structure compile
	// kinds plus any whitelisted template kind through KindToVariant (O2a) so the
	// reader reconstructs structure products instead of dropping them as "unknown
	// kwd" (B1a). Unknown kinds hard-fail.
	switch kwd {
	case "list", "set", "hypergraph":
		return kccommon.VariantStructure, nil
	}
	return kccommon.KindToVariant(kwd)
}

// --- Wiki page graph materialization (wiki_entity / wiki_relation) ---

// Wiki row-role values used by readers and graph projection.
const (
	compileKwdWikiPage      = "wiki_page"
	compileKwdWikiSection   = "wiki_section"
	compileKwdWikiEntity    = "wiki_entity"
	compileKwdWikiRelation  = "wiki_relation"
	compileKwdWikiPageGraph = "wiki_page_graph" // keyword for the wiki page-graph blob, swept on drop
	// Structure is the default execution family when no template kind is supplied.
	compileKwdStructure = "structure"
)

// wikiGraphBatchSize bounds how many graph rows each parallel InsertChunks call
// carries, mirroring writeMergedBatchSize.
const wikiGraphBatchSize = 200

// wikiGraphSourceDocCap bounds the source_doc_ids array stored on a graph row so
// a heavily-shared page does not accumulate an unbounded id list.
const wikiGraphSourceDocCap = 64

// compileKwdForVariant returns the canonical storage kind of an execution variant.
func compileKwdForVariant(v kccommon.Variant) string {
	if v == kccommon.VariantWiki {
		return "wiki"
	}
	return types.CanonicalCompilationKind(string(v))
}

// wikiGraphXXHash derives a stable 16-char hex id (matches
// xxh64().hexdigest()) for a graph node/edge namespaced under the kb.
func wikiGraphXXHash(namespace, kb, key string) string {
	return fmt.Sprintf("%016x", xxhash.Sum64String(namespace+":"+kb+":"+key))
}

// wikiGraphBareKey reduces a full "<page_type>/<slug>" identity (or a bare
// slug) to a canonical bare key used by the graph's reverse slug index. It
// strips any "<page_type>/" prefix and normalizes underscores to hyphens so a
// bare outlink ("dong-zhuo") matches the page whose slug_kwd is
// "entity/dong_zhuo" (or "entity/dong-zhuo") regardless of the LLM's
// underscore-vs-hyphen formatting. Empty strings yield "" (never a valid key).
func wikiGraphBareKey(slug string) string {
	s := strings.TrimSpace(slug)
	if s == "" {
		return ""
	}
	if idx := strings.LastIndex(s, "/"); idx >= 0 && idx < len(s)-1 {
		s = s[idx+1:]
	}
	s = strings.ReplaceAll(s, "_", "-")
	return strings.TrimSpace(s)
}

// tokenizeWikiGraphContent tokenizes entity search text
// `slug + " " + description`; the entity row
// gets no title token column.
func tokenizeWikiGraphContent(tok tokenizer.Tokenizer, slug, description string) (string, string) {
	content := strings.TrimSpace(strings.Join([]string{slug, description}, " "))
	if content == "" {
		return "", ""
	}

	contentLTKS, err := tok.Tokenize(content)
	if err != nil || contentLTKS == "" {
		contentLTKS = content
	}
	contentSMLTKS, err := tok.FineGrainedTokenize(contentLTKS)
	if err != nil || contentSMLTKS == "" {
		contentSMLTKS = contentLTKS
	}
	return contentLTKS, contentSMLTKS
}

// wikiPageProjection is the subset of a merged wiki_page row that the graph
// projection needs. It is reconstructed from the stored display columns (the
// same fields GetWikiGraph reads back), not from the JSON payload.
type wikiPageProjection struct {
	Slug     string
	PageType string
	Title    string
	Aliases  []string
	Summary  string
	// Outlinks are the other wiki pages this page links to (by full
	// "<page_type>/<slug>" identity). These inter-page links are the SOLE source
	// of wiki_relation edges: a wiki_relation row exists iff some page lists
	// another page in its Outlinks (and that target page also exists). No edge
	// comes from entity extraction, co-occurrence, or semantic similarity.
	Outlinks []string
	// SourceDocIDs are the originating document ids that produced this page.
	// For a wiki_relation the stored source_doc_ids is the UNION of both
	// endpoints' SourceDocIDs, so the relation is dropped only once neither
	// endpoint traces to a surviving document.
	SourceDocIDs   []string
	SourceChunkIDs []string
}

// ProjectWikiGraph reads every merged wiki_page for the dataset and
// re-materializes the page graph. See the Writer interface doc for the
// delete-then-insert (non-atomic) contract.
func (w engineWriter) ProjectWikiGraph(ctx context.Context, tenant, kb string) error {
	pages, err := w.loadActiveDocumentWikiPages(ctx, tenant, kb)
	if err != nil {
		return err
	}
	common.Info("knowledge_compile: ProjectWikiGraph load",
		zap.String("kb_id", kb),
		zap.Int("merged_wiki_pages_loaded", len(pages)))
	// Zero pages: the dataset has no wiki graph. Drop any stale graph rows and
	// return — a full reprojection of an empty set would only rewrite nothing.
	if len(pages) == 0 {
		return w.dropWikiGraph(ctx, tenant, kb, true)
	}
	rows, err := w.projectWikiGraphRows(ctx, tenant, kb, pages)
	if err != nil {
		return err
	}
	// delete-then-insert: drop the previous graph first, then write the new one.
	// The rows the new projection keeps are about to be written, so only the ones
	// it no longer produces are retracted in the history; recording a tombstone
	// for a row this same projection re-writes would leave two rows of the same
	// version disagreeing about whether the id exists.
	//
	// The ids are only read when a build keeps tombstones: a build without a
	// recorder has no history to retract from, and the lookup would be an extra
	// engine round trip for nothing.
	var dropped []string
	if _, removals := w.artifactRecorders(); removals != nil {
		dropped = w.datasetArtifactIDs(ctx, tenant, kb, wikiGraphDeleteFilter(kb))
	}
	if err := w.dropWikiGraph(ctx, tenant, kb, false); err != nil {
		return err
	}
	if err := w.insertWikiGraphChunks(ctx, tenant, kb, rows); err != nil {
		return err
	}
	written := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if id, ok := row["id"].(string); ok {
			written[id] = struct{}{}
		}
	}
	gone := make([]string, 0, len(dropped))
	for _, id := range dropped {
		if _, stillThere := written[id]; !stillThere {
			gone = append(gone, id)
		}
	}
	w.recordArtifactRemovals(ctx, kb, gone)
	return nil
}

// wikiGraphDeleteFilter selects the graph projection rows DropWikiGraph clears.
func wikiGraphDeleteFilter(kb string) map[string]interface{} {
	return map[string]interface{}{
		"kb_id": kb,
		"compile_kwd": []string{
			compileKwdWikiEntity,
			compileKwdWikiRelation,
			compileKwdWikiPageGraph,
		},
	}
}

// datasetArtifactIDs reads the ids a filter would delete. A delete by filter
// leaves nothing behind to say which rows it removed, and the history needs the
// ids: a row the history still calls present is one a restore would bring back.
// A failed read returns what was collected so far, because a partial tombstone
// set is still better than none.
func (w engineWriter) datasetArtifactIDs(ctx context.Context, tenant, kb string, filter map[string]interface{}) []string {
	ids := make([]string, 0, 64)
	for _, row := range w.datasetArtifactRows(ctx, tenant, kb, filter) {
		if id, ok := row["id"].(string); ok && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// datasetArtifactRows reads the rows a filter would delete, with the two columns
// that say which history owns them. The caller reads them before deleting, because
// a delete by filter leaves nothing behind to say what went.
func (w engineWriter) datasetArtifactRows(ctx context.Context, tenant, kb string, filter map[string]interface{}) []map[string]interface{} {
	if w.eng == nil {
		return nil
	}
	const pageSize = 1000
	rows := make([]map[string]interface{}, 0, pageSize)
	// Every row is needed: the history has to name each id the delete retracts, so
	// this walks the rows rather than asking the engine to aggregate them. The walk
	// is a cursor where the engine has one - an offset scan of a filter-only set has
	// no total order and cannot pass index.max_result_window.
	//
	// A failed read keeps what was collected: a partial tombstone set still
	// restores better than none.
	err := engine.WalkRows(ctx, w.eng, &types.SearchRequest{
		IndexNames:   []string{fmt.Sprintf("ragflow_%s", tenant)},
		KbIDs:        []string{kb},
		SelectFields: []string{"id", "type_kwd", "compile_kwd"},
		Filter:       filter,
		Limit:        pageSize,
	}, func(page []map[string]interface{}) error {
		rows = append(rows, page...)
		return nil
	})
	if err != nil && len(rows) == 0 {
		return nil
	}
	return rows
}

// datasetArtifactClearIDs scans the dataset-level rows a full clear removes, minus
// the page rows: a page is retracted in its own commit chain (the delete path above
// records it there), and a tombstone here as well would give one row two timelines.
//
// The scan is split per predicate instead of reusing the clear's "or" filter, so it
// does not depend on the engine's boolean-should shape matching the delete's.
func (w engineWriter) datasetArtifactClearIDs(ctx context.Context, tenant, kb string) []string {
	ids := make([]string, 0, 128)
	seen := make(map[string]struct{}, 128)
	collect := func(filter map[string]interface{}) {
		for _, row := range w.datasetArtifactRows(ctx, tenant, kb, filter) {
			id, _ := row["id"].(string)
			if id == "" {
				continue
			}
			kind := types.CompilationRowType(row)
			if kind == compileKwdWikiPage || kind == compileKwdWikiSection {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	collect(map[string]interface{}{"kb_id": kb, "type_kwd": []string{"nav_doc", "nav_cluster"}})
	collect(map[string]interface{}{"kb_id": kb, "scope_kwd": "dataset"})
	return ids
}

// loadActiveDocumentWikiPages loads the immutable document-level page
// contributions that are currently enabled and folds equal slugs without
// touching their content. Graph projection must use these rows instead of the
// LLM-composed dataset page, otherwise disabling one of several contributors
// would leave that contributor's entities and edges in the graph.
func (w engineWriter) loadActiveDocumentWikiPages(ctx context.Context, tenant, kb string) ([]wikiPageProjection, error) {
	if w.eng == nil {
		return nil, errEngineNotConfigured
	}
	eng := w.eng
	enabledIDs, statusAvailable, err := enabledDocumentIDs(ctx, w.db, kb)
	if err != nil {
		return nil, fmt.Errorf("load enabled Wiki documents for graph: %w", err)
	}
	if statusAvailable && len(enabledIDs) == 0 {
		return nil, nil
	}
	const batchSize = 2000
	bySlug := make(map[string]wikiPageProjection)
	for offset := 0; ; offset += batchSize {
		filter := map[string]interface{}{
			"type_kwd": compileKwdWikiPage, "available_int": 0,
			"scope_kwd": "doc", "kb_id": kb,
		}
		if statusAvailable {
			filter["doc_id"] = enabledIDs
		}
		result, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames: []string{fmt.Sprintf("ragflow_%s", tenant)},
			KbIDs:      []string{kb},
			Filter:     filter,
			SelectFields: []string{
				"slug_kwd", "page_type_kwd", "compile_kwd", "entity_type_kwd", "type_kwd", "title_kwd", "entity_names_kwd",
				"summary_with_weight", "outlinks_kwd", "source_doc_ids", "source_chunk_ids",
			},
			Limit: batchSize, Offset: offset,
			OrderBy: (&types.OrderByExpr{}).Asc("slug_kwd").Asc("doc_id"),
		})
		if err != nil {
			return nil, err
		}
		if result == nil || len(result.Chunks) == 0 {
			break
		}
		for _, row := range result.Chunks {
			slug := kccommon.MetaString(row, "slug_kwd")
			if slug == "" {
				continue
			}
			page := bySlug[slug]
			if page.Slug == "" {
				page.Slug = slug
				page.PageType = types.WikiPageCategory(row)
				page.Title = kccommon.MetaString(row, "title_kwd")
				page.Summary = kccommon.MetaString(row, "summary_with_weight")
			}
			page.Aliases = unionStrs(page.Aliases, kccommon.MetaStringSlice(row, "entity_names_kwd"))
			page.Outlinks = unionStrs(page.Outlinks, kccommon.MetaStringSlice(row, "outlinks_kwd"))
			page.SourceDocIDs = unionStrs(page.SourceDocIDs, kccommon.MetaStringSlice(row, "source_doc_ids"))
			page.SourceChunkIDs = unionStrs(page.SourceChunkIDs, kccommon.MetaStringSlice(row, "source_chunk_ids"))
			bySlug[slug] = page
		}
		if len(result.Chunks) < batchSize {
			break
		}
	}
	slugs := make([]string, 0, len(bySlug))
	for slug := range bySlug {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	pages := make([]wikiPageProjection, 0, len(slugs))
	for _, slug := range slugs {
		pages = append(pages, bySlug[slug])
	}
	return pages, nil
}

// DropWikiGraph deletes every wiki_entity / wiki_relation row for the dataset.
func (w engineWriter) DropWikiGraph(ctx context.Context, tenant, kb string) error {
	return w.dropWikiGraph(ctx, tenant, kb, true)
}

// DeleteMerged removes the dataset-level (available_int=1) wiki merged rows for
// a KB so an incremental build can start from a clean slate. The structural
// filter (kb_id + available_int=1 + wiki page/section compile_kwd variants) is
// the source of truth; it never targets per-document rows (available_int=0) nor
// rows of other tenants / variants, so a wrong tenantID / kb cannot cascade.
func (w engineWriter) DeleteMerged(ctx context.Context, tenant, kb string) error {
	return w.DeleteMergedForVariant(ctx, tenant, kb, []kccommon.Variant{kccommon.VariantWiki})
}

// DeleteMergedForVariant clears the selected dataset outputs, preserving
// document-level compilation inputs. An empty variant set clears all outputs.
func (w engineWriter) DeleteMergedForVariant(ctx context.Context, tenant, kb string, variants []kccommon.Variant) error {
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	if len(variants) == 0 {
		// Navigation roles and searchable wiki outputs are separate from the
		// dataset-scoped structure sweep.
		if !w.datasetStructureSupported() {
			return w.errDatasetStructureUnsupported()
		}
		if recorder := w.versionRecorder(); recorder != nil {
			recorder.RecordAllRemovals(ctx, tenant, kb, pageRemovalByCompilation, false)
		}
		// Read the rows before they go: the clear removes the dataset-level
		// artifacts by filter, and the history has to name them or a restore hands
		// them back. The page rows are read out of that set - their commit chain
		// recorded them above.
		cleared := w.datasetArtifactClearIDs(ctx, tenant, kb)
		_, err := eng.DeleteChunks(ctx, map[string]interface{}{
			"kb_id": kb,
			"or": []map[string]interface{}{
				{"type_kwd": []string{"nav_doc", "nav_cluster"}},
				{"type_kwd": []string{compileKwdWikiPage, compileKwdWikiSection}, "available_int": 1},
			},
		}, baseName, kb)
		if err != nil {
			return fmt.Errorf("delete merged (all variants): %w", err)
		}
		// Clear dataset-scoped outputs after preserving document inputs.
		_, err = eng.DeleteChunks(ctx, map[string]interface{}{
			"kb_id":     kb,
			"scope_kwd": "dataset",
		}, baseName, kb)
		if err != nil {
			return fmt.Errorf("delete merged (structure scope): %w", err)
		}
		w.recordArtifactRemovals(ctx, kb, cleared)
		return nil
	}
	// Each output family has its own role, scope, and visibility constraints.
	for _, v := range variants {
		switch v {
		case kccommon.VariantWiki:
			// wiki merged rows are tagged available_int=1 (distinct from
			// doc-level available_int=0); scope the wiki delete to them only.
			if recorder := w.versionRecorder(); recorder != nil {
				recorder.RecordAllRemovals(ctx, tenant, kb, pageRemovalByCompilation, false)
			}
			if _, err := eng.DeleteChunks(ctx, map[string]interface{}{
				"kb_id":         kb,
				"available_int": 1,
				"type_kwd":      []string{compileKwdWikiPage, compileKwdWikiSection},
			}, baseName, kb); err != nil {
				return fmt.Errorf("delete merged (wiki): %w", err)
			}
		case kccommon.VariantStructure, kccommon.VariantMindmap:
			if !w.datasetStructureSupported() {
				return w.errDatasetStructureUnsupported()
			}
			// structure/mindmap dataset rows are scope_kwd="dataset" +
			// type_kwd ∈ {entity,relation,kg_build_meta} with a raw
			// compile_kwd (timeline/graph/memory_facts/mindmap). type_kwd
			// is required: wiki merged rows ALSO carry scope_kwd="dataset" (W5), so
			// a scope-only sweep would wrongly delete wiki merged rows too (review
			// Major). kg_build_meta (the build marker) is deleted together with the
			// entity/relation rows.
			structureFilter := map[string]interface{}{
				"kb_id":     kb,
				"scope_kwd": "dataset",
				"type_kwd":  []string{"entity", "relation", "kg_build_meta"},
			}
			// These are dataset-level artifacts: their retraction has to reach the
			// history, or a restore of a later version hands them back.
			cleared := w.datasetArtifactIDs(ctx, tenant, kb, structureFilter)
			if _, err := eng.DeleteChunks(ctx, structureFilter, baseName, kb); err != nil {
				return fmt.Errorf("delete merged (structure/mindmap): %w", err)
			}
			w.recordArtifactRemovals(ctx, kb, cleared)
		case kccommon.VariantTree:
			// Navigation rows have available_int=0;
			// do NOT add available_int=1 (that would exclude them).
			navFilter := map[string]interface{}{
				"kb_id":    kb,
				"type_kwd": []string{"nav_doc", "nav_cluster"},
			}
			cleared := w.datasetArtifactIDs(ctx, tenant, kb, navFilter)
			if _, err := eng.DeleteChunks(ctx, navFilter, baseName, kb); err != nil {
				return fmt.Errorf("delete merged (nav): %w", err)
			}
			w.recordArtifactRemovals(ctx, kb, cleared)
		}
	}
	return nil
}

// dropWikiGraph is the shared delete path for both ProjectWikiGraph (when the
// page set is empty, or before re-inserting) and DropWikiGraph. It deletes by
// kb_id + compile_kwd IN (the graph buckets), also sweeping any legacy
// wiki_page_graph blob left by an earlier writer so the index does not
// accumulate stale state. The dataset-wide full delete of merged rows is owned
// by DeleteDocLevelForKb elsewhere and is not repeated here.
func (w engineWriter) dropWikiGraph(ctx context.Context, tenant, kb string, recordRemovals bool) error {
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	var dropped []string
	if recordRemovals {
		// Read the ids before they go: the delete is by filter, and the history
		// needs to name what it retracted.
		dropped = w.datasetArtifactIDs(ctx, tenant, kb, wikiGraphDeleteFilter(kb))
	}
	_, err := eng.DeleteChunks(ctx, wikiGraphDeleteFilter(kb), baseName, kb)
	if err != nil {
		return err
	}
	if recordRemovals {
		w.recordArtifactRemovals(ctx, kb, dropped)
	}
	return nil
}

// loadMergedWikiPages scrolls every merged wiki_page product for the dataset.
// It selects only the display columns the projection needs (slug / page_type /
// title / entity_names_kwd (aliases) / summary_with_weight / outlinks_kwd /
// source_doc_ids / source_chunk_ids), never the JSON payload.
func (w engineWriter) loadMergedWikiPages(ctx context.Context, tenant, kb string) ([]wikiPageProjection, error) {
	if w.eng == nil {
		return nil, errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	const batchSize = 2000
	var out []wikiPageProjection
	offset := 0
	kwdSeen := map[string]int{}
	for {
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames: []string{baseName},
			KbIDs:      []string{kb},
			Filter: map[string]interface{}{
				"type_kwd":      compileKwdWikiPage,
				"available_int": 1,
				"kb_id":         kb,
			},
			SelectFields: []string{
				"slug_kwd", "page_type_kwd", "entity_type_kwd", "type_kwd", "title_kwd",
				"entity_names_kwd", "summary_with_weight", "outlinks_kwd",
				"source_doc_ids", "source_chunk_ids",
				// compile_kwd is selected purely so the query-result telemetry
				// below can confirm the Search filter is honoured (without it the
				// "compile_kwd_seen" audit would always read as {"":n}).
				"compile_kwd",
			},
			Limit:  batchSize,
			Offset: offset,
			// Stable deterministic ordering so the deep-offset pages (beyond ES's
			// default result window) keep a consistent cursor and the engine can
			// switch to search_after instead of failing on deep offset.
			OrderBy: (&types.OrderByExpr{}).Asc("slug_kwd"),
		})
		if err != nil {
			return nil, err
		}
		// Telemetry: surface whether the Search filter is actually honoured. If
		// the returned rows carry compile_kwd other than wiki_page, the engine's
		// Filter map is being ignored and wiki_entity rows leak into the page
		// projection (which then has nothing under compile_kwd=wiki_page).
		for _, c := range res.Chunks {
			kwdSeen[kccommon.MetaString(c, "compile_kwd")]++
		}
		if len(res.Chunks) == 0 {
			break
		}
		for _, c := range res.Chunks {
			p := wikiPageProjection{
				Slug:           kccommon.MetaString(c, "slug_kwd"),
				PageType:       types.WikiPageCategory(c),
				Title:          kccommon.MetaString(c, "title_kwd"),
				Aliases:        kccommon.MetaStringSlice(c, "entity_names_kwd"),
				Summary:        kccommon.MetaString(c, "summary_with_weight"),
				Outlinks:       kccommon.MetaStringSlice(c, "outlinks_kwd"),
				SourceDocIDs:   kccommon.MetaStringSlice(c, "source_doc_ids"),
				SourceChunkIDs: kccommon.MetaStringSlice(c, "source_chunk_ids"),
			}
			out = append(out, p)
		}
		if len(res.Chunks) < batchSize {
			break
		}
		offset += batchSize
	}
	common.Info("knowledge_compile: loadMergedWikiPages query result",
		zap.String("kb_id", kb),
		zap.Int("rows_returned", len(out)),
		zap.Any("compile_kwd_seen", kwdSeen))
	return out, nil
}

// projectWikiGraphRows builds the wiki_entity / wiki_relation chunk documents
// from a full projection of the dataset's merged wiki pages.
//
// Graph model (mirrors the writer in )
//   - One wiki_entity row per merged wiki page (node = page).
//   - One wiki_relation row per inter-page outlink: a page lists another page
//     in its Outlinks, and that target page also exists in the projection.
//     Thus the EDGES of this graph are exclusively the mutual links BETWEEN
//     wiki pages (page A outlinks to page B => edge A->B). No edge originates
//     from entity extraction, co-occurrence, or semantic similarity.
//
// Both entities and relations are keyed on the full "<page_type>/<slug>"
// identity (matching Go wiki input), so a bare slug collision across page types
// is impossible. A relation whose target page is absent from this projection (a
// dangling edge, e.g. the target was pruned/deleted) is skipped, as is a
// self-loop (src == tgt) — the graph is rebuilt from a consistent read each
// time, so cross-batch dangling edges cannot accumulate.
func (w engineWriter) projectWikiGraphRows(ctx context.Context, tenant, kb string, pages []wikiPageProjection) ([]map[string]interface{}, error) {
	tok, err := w.datasetTokenizer(ctx, kb)
	if err != nil {
		return nil, err
	}
	// Sort pages deterministically by full slug before building the indexes so
	// the outcome is reproducible across reprojections. The engine's row order
	// is otherwise scroll-order dependent, which made bare-slug first-match
	// resolution flip between runs.
	sort.SliceStable(pages, func(i, j int) bool {
		return pages[i].Slug < pages[j].Slug
	})
	bySlug := make(map[string]wikiPageProjection, len(pages))
	// Bare-slug index so inter-page outlinks match regardless of whether they
	// were emitted as a full "<page_type>/<slug>" identity or a bare slug. The
	// LLM writes wikitext links using bare slugs (and may mix "_" vs "-"), so
	// the wiki_page outlinks_kwd in ES is frequently bare; matching only the
	// full slug would silently drop every relation (graph has nodes, no edges).
	//
	// A bare key shared by two pages (e.g. "entity/foo" and "concept/foo" both
	// reduce to "foo") is ambiguous; such links resolve to nothing rather than
	// nondeterministically flipping between pages across runs.
	byBareSlug := make(map[string]wikiPageProjection, len(pages))
	bareAmbiguous := make(map[string]bool, len(pages))
	for _, p := range pages {
		if p.Slug == "" {
			continue
		}
		bySlug[p.Slug] = p
		if b := wikiGraphBareKey(p.Slug); b != "" {
			if prev, ok := byBareSlug[b]; ok {
				if prev.Slug != p.Slug {
					bareAmbiguous[b] = true
				}
			} else {
				byBareSlug[b] = p
			}
		}
	}

	rows := make([]map[string]interface{}, 0, len(bySlug))
	seen := make(map[string]bool, len(bySlug))
	for _, p := range bySlug {
		entityID := wikiGraphXXHash("wiki_entity", kb, p.Slug)
		if seen[entityID] {
			continue
		}
		seen[entityID] = true

		weight := len(p.Outlinks) // raw outlink count; 0 is allowed
		// canvas payload: aliases /
		// description / type live inside it. No such columns exist, and Infinity
		// rejects an insert naming one.
		content, err := json.Marshal(map[string]any{
			"slug":        p.Slug,
			"name":        p.Title,
			"aliases":     p.Aliases,
			"description": p.Summary,
			"type":        p.PageType,
			"weight":      weight,
		})
		if err != nil {
			return nil, err
		}
		contentLTKS, contentSMLTKS := tokenizeWikiGraphContent(tok, p.Slug, p.Summary)
		rows = append(rows, map[string]interface{}{
			"id":                  entityID,
			"doc_id":              kb,
			"kb_id":               kb,
			"available_int":       1,
			"compile_kwd":         "wiki",
			"type_kwd":            compileKwdWikiEntity,
			"scope_kwd":           "dataset",
			"entity_type_kwd":     p.PageType,
			"slug_kwd":            p.Slug,
			"title_kwd":           p.Title,
			"weight_int":          weight,
			"source_chunk_ids":    p.SourceChunkIDs,
			"source_doc_ids":      capSourceDocs(p.SourceDocIDs),
			"content_ltks":        contentLTKS,
			"content_sm_ltks":     contentSMLTKS,
			"content_with_weight": string(content),
		})

		// Relations: one edge per outlink whose target page exists in this
		// projection. A target may be a full "<page_type>/<slug>" identity or a
		// bare slug (the latter is what the LLM emits in wikitext links); resolve
		// both so a bare outlink still produces an edge.
		for _, tgt := range p.Outlinks {
			tp, ok := bySlug[tgt]
			if !ok {
				// Bare-slug outlink: normalize (strip prefix, "_"->"-") and look
				// up the reverse index. Keeps the canonical full slug for the
				// stored relation so from/to are consistent with slug_kwd. An
				// ambiguous bare key (mapped to more than one page) resolves to
				// nothing instead of nondeterministically choosing one.
				if bare := wikiGraphBareKey(tgt); bare != "" && !bareAmbiguous[bare] {
					tp, ok = byBareSlug[bare]
					if ok {
						tgt = tp.Slug
					}
				}
			}
			if !ok {
				continue // dangling edge: target page not in this projection
			}
			if tgt == p.Slug {
				continue // self-loop: skip src == tgt (full or bare slug)
			}
			relID := wikiGraphXXHash("wiki_relation", kb, p.Slug+":"+tgt)
			if seen[relID] {
				continue
			}
			seen[relID] = true
			relContent, err := json.Marshal(map[string]any{
				"from": p.Slug,
				"to":   tgt,
			})
			if err != nil {
				return nil, err
			}
			srcDocs := unionCap(p.SourceDocIDs, tp.SourceDocIDs)
			rows = append(rows, map[string]interface{}{
				"id":                  relID,
				"doc_id":              kb,
				"kb_id":               kb,
				"available_int":       1,
				"compile_kwd":         "wiki",
				"type_kwd":            compileKwdWikiRelation,
				"scope_kwd":           "dataset",
				"from_kwd":            p.Slug,
				"to_kwd":              tgt,
				"source_doc_ids":      srcDocs,
				"content_with_weight": string(relContent),
			})
		}
	}
	var relCount, entCount int
	for _, r := range rows {
		switch r["type_kwd"] {
		case compileKwdWikiRelation:
			relCount++
		case compileKwdWikiEntity:
			entCount++
		}
	}
	common.Info("knowledge_compile: projectWikiGraphRows result",
		zap.String("kb_id", kb),
		zap.Int("pages_projected", len(bySlug)),
		zap.Int("wiki_entity_rows", entCount),
		zap.Int("wiki_relation_rows", relCount))
	return rows, nil
}

// insertWikiGraphChunks shards the graph rows and drives the inserts through the
// shared global pool, mirroring WriteMerged.
func (w engineWriter) insertWikiGraphChunks(ctx context.Context, tenant, kb string, rows []map[string]interface{}) error {
	if len(rows) == 0 {
		return nil
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	jobs := make([]CompilerJob, 0, (len(rows)+wikiGraphBatchSize-1)/wikiGraphBatchSize)
	for start := 0; start < len(rows); start += wikiGraphBatchSize {
		end := start + wikiGraphBatchSize
		if end > len(rows) {
			end = len(rows)
		}
		batch := rows[start:end]
		jobs = append(jobs, func() error {
			_, err := eng.InsertChunks(ctx, batch, baseName, kb, "")
			return err
		})
	}
	if err := runCompilerJobs(ctx, jobs); err != nil {
		return err
	}
	// Graph rows are dataset-level too: nothing else records them, so a restore
	// would lose the projection without this.
	w.recordArtifactVersions(ctx, kb, rows)
	return nil
}

// capSourceDocs returns up to wikiGraphSourceDocCap source doc ids.
func capSourceDocs(ids []string) []string {
	if len(ids) <= wikiGraphSourceDocCap {
		return ids
	}
	return ids[:wikiGraphSourceDocCap]
}

// unionCap returns the union of two doc-id lists, capped at wikiGraphSourceDocCap.
func unionCap(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, id := range a {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range b {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return capSourceDocs(out)
}
