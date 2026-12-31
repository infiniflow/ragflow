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
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cespare/xxhash/v2"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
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
	// StripMergedSources removes fully retracted rows and strips Wiki
	// sources. Shared structure rows retain their provenance for MergeStructure.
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
	// SupportsDatasetStructure reports whether previous graph rows can exist.
	SupportsDatasetStructure() bool
	// MergeStructure replaces the specified document variants and rebuilds
	// affected dataset entities and relations from their surviving sources.
	MergeStructure(ctx context.Context, tenant, kb string, products []kccommon.Product, replaced map[string][]string) error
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

// structureBucket holds the aggregate for one dataset entity or directed relation.
type structureBucket struct {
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
	// attribute lists combine values, while a contract value is only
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
	// prop_kwd and part of the relation bucket/ID identity.
	RelationType string
	// MentionCount is the summed entity or relation count (mention_count_int).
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

// SupportsDatasetStructure reports whether the running doc engine can filter
// the dataset-structure fields (type_kwd + scope_kwd + raw
// compile_kwd) this feature writes/deletes. Infinity, Elasticsearch, and
// OpenSearch support them today; OceanBase/SeekDB/SereneDB have explicit schemas that lack
// these filter keys and would reject the query or silently drop unknown fields.
// The guard is checked at every dataset-structure write/delete/rebuild entry so
// those engines never leave partial state or hit an unknown-filter error.
// It reads the engine injected via engineWriter.eng rather than the process
// global, so the dependency is explicit.
func (w engineWriter) SupportsDatasetStructure() bool {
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

// writeStructureBuckets persists complete aggregates and their build markers.
func (w engineWriter) writeStructureBuckets(ctx context.Context, tenant, kb string, buckets []structureBucket) error {
	if len(buckets) == 0 {
		return nil
	}
	tok, err := w.datasetTokenizer(ctx, kb)
	if err != nil {
		return err
	}
	now := time.Now()
	rows := make([]map[string]any, 0, len(buckets))
	for _, b := range buckets {
		if !structureBucketWritable(b) {
			continue
		}
		row, err := b.datasetRow(tenant, kb, tok, now)
		if err != nil {
			return err
		}
		rows = append(rows, row)
	}
	rows = appendStructureMarkers(rows, tenant, kb, now, buckets)
	baseName := "ragflow_" + tenant
	// Preserve review decisions only for the same row ID and template.
	kccommon.CarryOver(ctx, w.eng, baseName, kb, rows)
	var jobs []CompilerJob
	for batch := range slices.Chunk(rows, writeMergedBatchSize) {
		jobs = append(jobs, func() error {
			_, err := w.eng.InsertChunks(ctx, batch, baseName, kb, "")
			return err
		})
	}
	if err := runCompilerJobs(ctx, jobs); err != nil {
		return err
	}
	w.recordArtifactVersions(ctx, kb, rows)
	return nil
}

func (b structureBucket) datasetRow(tenant, kb string, tok tokenizer.Tokenizer, now time.Time) (map[string]any, error) {
	row := map[string]any{
		"id":                   b.datasetRowID(tenant, kb),
		"doc_id":               kb,
		"kb_id":                kb,
		"available_int":        1,
		"compile_kwd":          types.CanonicalCompilationKind(kccommon.FirstNonEmpty(b.TemplateKind, b.CompileKwd, compileKwdStructure)),
		"scope_kwd":            "dataset",
		"source_doc_ids":       b.SourceDocIDs,
		"source_chunk_ids":     b.SourceChunkIDs,
		"create_time":          now.Format("2006-01-02 15:04:05"),
		"create_timestamp_flt": float64(now.Unix()),
	}
	payload := map[string]any{"description": strings.TrimSpace(b.Description)}
	b.populateOntologyFields(row, payload)
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	row["content_with_weight"] = string(body)
	row["content_ltks"], row["content_sm_ltks"] = tokenizeWikiGraphContent(tok, "", kccommon.PayloadDescription(payload, nil))
	if b.TemplateID != "" {
		row["compilation_template_ids"] = []string{b.TemplateID}
	}
	if b.TemplateVersion > 0 {
		row["compilation_template_version_int"] = b.TemplateVersion
	}
	if b.MentionCount > 0 {
		row["mention_count_int"] = b.MentionCount
	}
	if len(b.Vector) > 0 {
		row[common.VectorColumnName(len(b.Vector))] = f32ToF64Slice(b.Vector)
	}
	return row, nil
}

// The JSON payload and ontology columns use the model's spelling. Only the
// identity used to group contributions normalizes property and class names.
func (b structureBucket) populateOntologyFields(row, payload map[string]any) {
	if b.FromEntity != "" || b.ToEntity != "" {
		payload["from"], payload["to"] = b.FromEntity, b.ToEntity
		payload["type"] = cmp.Or(b.RelationType, "related")
		row["type_kwd"] = "relation"
		row["from_entity_kwd"] = b.FromEntity
		row["to_entity_kwd"] = b.ToEntity
		if b.RelationType != "" {
			row["prop_kwd"] = b.RelationType
		}
		if b.FromType != "" {
			row["from_type_kwd"] = b.FromType
		}
		if b.ToType != "" {
			row["to_type_kwd"] = b.ToType
		}
		return
	}
	payload["name"], payload["type"] = b.Name, cmp.Or(b.Type, "other")
	row["type_kwd"] = "entity"
	row["name_kwd"] = strings.ToLower(b.Name)
	row["entity_type_kwd"] = b.Type
	if len(b.Attr) > 0 {
		row["attr"] = b.Attr
	}
	if !b.Contract.IsEmpty() {
		row["contract"] = b.Contract
		row["contract_missing_kwd"] = common.ContractMissingFields(b.Contract)
	}
}

// Each raw compilation kind has one hidden build marker, shared by its templates.
func appendStructureMarkers(rows []map[string]any, tenant, kb string, now time.Time, buckets []structureBucket) []map[string]any {
	seen := map[string]bool{}
	for _, b := range buckets {
		kind := cmp.Or(b.CompileKwd, compileKwdStructure)
		if seen[kind] {
			continue
		}
		seen[kind] = true
		rows = append(rows, map[string]any{
			"id":                   "dataset_build_meta_" + hashStr(tenant+"\x00"+kb+"\x00"+kind),
			"doc_id":               kb,
			"kb_id":                kb,
			"available_int":        0,
			"compile_kwd":          types.CanonicalCompilationKind(kccommon.FirstNonEmpty(b.TemplateKind, kind)),
			"scope_kwd":            "dataset",
			"type_kwd":             "kg_build_meta",
			"create_time":          now.Format("2006-01-02 15:04:05"),
			"create_timestamp_flt": float64(now.Unix()),
		})
	}
	return rows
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

func structureBucketWritable(bucket structureBucket) bool {
	return strings.TrimSpace(bucket.Name) != "" && strings.TrimSpace(bucket.Description) != ""
}

func (b structureBucket) datasetRowID(tenant, kb string) string {
	template := structureTemplateIdentity(b.TemplateID, b.TemplateKind)
	return datasetLevelStructureID(tenant, kb, template, b)
}

func (b structureBucket) entityKey(name string) string {
	return "entity\x00" + structureTemplateIdentity(b.TemplateID, b.TemplateKind) + "\x00" + structureCompileKind(b.CompileKwd) + "\x00" + normalizedStructureEntityName(name)
}

func (b structureBucket) key() string {
	if b.FromEntity != "" {
		return b.group() + "\x00" + structureEntityTypeKey(b.FromType) + "\x00" + structureEntityTypeKey(b.ToType)
	}
	return b.group() + "\x00" + structureEntityTypeKey(b.Type)
}

// Reload all classes sharing a name. A change in the set of classes can
// move unclassified contributions between buckets.
func (bucket structureBucket) group() string {
	if bucket.FromEntity != "" || bucket.ToEntity != "" {
		template := structureTemplateIdentity(bucket.TemplateID, bucket.TemplateKind)
		compileKwd := structureCompileKind(bucket.CompileKwd)
		return "relation\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(bucket.FromEntity) + "\x00" + structureRelationType(bucket.RelationType) + "\x00" + normalizedStructureEntityName(bucket.ToEntity)
	}
	return bucket.entityKey(bucket.Name)
}

func structureRowBucket(row map[string]interface{}) structureBucket {
	templateID := ""
	if ids := firstStringSlice(row["compilation_template_ids"]); len(ids) > 0 {
		templateID = ids[0]
	}
	kind := types.CompilationKind(row)
	b := structureBucket{TemplateID: templateID, TemplateKind: kind, CompileKwd: kind}
	payload := structureRowPayload(row)
	if structureRowType(row) == "relation" {
		b.FromEntity = structureKeyword(row, payload, "from_entity_kwd", "from")
		b.ToEntity = structureKeyword(row, payload, "to_entity_kwd", "to")
		b.RelationType = structureKeyword(row, payload, "prop_kwd", "type")
		b.FromType = structureKeyword(row, payload, "from_type_kwd", "from_type")
		b.ToType = structureKeyword(row, payload, "to_type_kwd", "to_type")
	} else {
		b.Name = structureKeyword(row, payload, "name_kwd", "name")
		b.Type = structureKeyword(row, payload, "entity_type_kwd", "type")
	}
	return b
}

func structureRowType(row map[string]interface{}) string {
	return structureString(row["type_kwd"])
}

func structureRowPayload(row map[string]interface{}) map[string]interface{} {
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

// A previous aggregate tells us which documents to reload, but its contents
// cannot be added to a batch: a retry would double count every contribution.
type structureSources map[string]map[string]bool

func (sources structureSources) add(doc, key string) {
	if sources[doc] == nil {
		sources[doc] = map[string]bool{}
	}
	sources[doc][key] = true
}

func replacesStructure(replaced map[string][]string, doc, kind string) bool {
	variants, ok := replaced[doc]
	if !ok || len(variants) == 0 {
		return ok
	}
	variant, err := KwdToVariant(kind)
	return err == nil && slices.Contains(variants, string(variant))
}

var structureIdentityFields = []string{
	"id", "compile_kwd", "compilation_template_ids", "compilation_template_kind_kwd",
	"type_kwd", "name_kwd", "entity_type_kwd", "from_entity_kwd", "to_entity_kwd",
	"prop_kwd", "from_type_kwd", "to_type_kwd", "content_with_weight",
}

// structureMerge keeps the identities needed to decide which document rows
// to reload. It never uses a previously folded description, count or vector.
type structureMerge struct {
	replaced         map[string][]string
	touched          map[string]bool
	incomingEntities map[string]bool
	prior            structureSources
	entities         structureEntities
	stored           []storedStructureRow
	edges            []storedStructureEdge
	markers          map[string]string
	contracts        map[string]common.ActionContract
}

type storedStructureRow struct{ id, group, kind string }
type storedStructureEdge struct{ group, from, to, fromType, toType string }

func (w engineWriter) MergeStructure(ctx context.Context, tenant, kb string, products []kccommon.Product, replaced map[string][]string) error {
	if !w.SupportsDatasetStructure() {
		return w.errDatasetStructureUnsupported()
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	merge := newStructureMerge(products, replaced)
	fields := append(slices.Clone(structureIdentityFields), "source_doc_ids", "contract")
	filter := map[string]any{"kb_id": kb, "scope_kwd": "dataset", "type_kwd": []string{"entity", "relation", "kg_build_meta"}}
	if err := w.walkCompilationRows(ctx, tenant, kb, fields, filter, merge.addStoredRow); err != nil {
		return fmt.Errorf("structure merge load existing rows: %w", err)
	}
	if err := w.findMissingStructureSources(ctx, tenant, kb, merge); err != nil {
		return err
	}
	merge.selectContributors()
	previous, err := w.structureContributions(ctx, tenant, kb, merge.prior)
	if err != nil {
		return err
	}
	buckets := structureBuckets(append(slices.Clip(products), previous...), merge.entities)
	merge.applyManualFields(tenant, kb, products, buckets)
	if err := w.writeStructureBuckets(ctx, tenant, kb, buckets); err != nil {
		return err
	}
	stale, emptyMarkers := merge.removals(tenant, kb, buckets)
	if err := w.removeStructureRows(ctx, tenant, kb, stale); err != nil {
		return err
	}
	return w.removeStructureRows(ctx, tenant, kb, emptyMarkers)
}

func newStructureMerge(products []kccommon.Product, replaced map[string][]string) *structureMerge {
	m := &structureMerge{
		replaced:         replaced,
		touched:          map[string]bool{},
		incomingEntities: map[string]bool{},
		prior:            structureSources{},
		entities:         structureEntities{},
		markers:          map[string]string{},
		contracts:        map[string]common.ActionContract{},
	}
	for _, p := range products {
		b, ok := structureProductBucket(p)
		if !ok {
			continue
		}
		key := b.group()
		m.touched[key] = true
		if b.FromEntity == "" {
			m.incomingEntities[key] = true
		}
	}
	return m
}

// StructureGraphVersionScope returns the dataset-level graph templates and
// source documents named by rows that reference any of docIDs. It runs before
// MergeStructure so a completed document whose last graph rows were removed can
// still name the templates whose dataset graph version changed.
func (w engineWriter) StructureGraphVersionScope(ctx context.Context, tenant, kb string, docIDs []string) ([]string, []string, error) {
	if len(docIDs) == 0 || w.eng == nil {
		return nil, nil, nil
	}
	wanted := make(map[string]bool, len(docIDs))
	for _, docID := range docIDs {
		if id := strings.TrimSpace(docID); id != "" {
			wanted[id] = true
		}
	}
	if len(wanted) == 0 {
		return nil, nil, nil
	}
	seenTemplates := map[string]bool{}
	seenDocs := map[string]bool{}
	var templateIDs, documentIDs []string
	fields := []string{"id", "compilation_template_ids", "source_doc_ids"}
	filter := map[string]any{
		"kb_id":     kb,
		"scope_kwd": "dataset",
		"type_kwd":  []string{"entity", "relation"},
	}
	err := w.walkCompilationRows(ctx, tenant, kb, fields, filter, func(row map[string]any) error {
		matched := false
		for _, docID := range firstStringSlice(row["source_doc_ids"]) {
			docID = strings.TrimSpace(docID)
			if !wanted[docID] {
				continue
			}
			matched = true
			if docID != "" && !seenDocs[docID] {
				seenDocs[docID] = true
				documentIDs = append(documentIDs, docID)
			}
		}
		if !matched {
			return nil
		}
		for _, templateID := range firstStringSlice(row["compilation_template_ids"]) {
			templateID = strings.TrimSpace(templateID)
			if templateID != "" && !seenTemplates[templateID] {
				seenTemplates[templateID] = true
				templateIDs = append(templateIDs, templateID)
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(templateIDs)
	sort.Strings(documentIDs)
	return templateIDs, documentIDs, nil
}

func (w engineWriter) walkCompilationRows(ctx context.Context, tenant, kb string, fields []string, filter map[string]any, visit func(map[string]any) error) error {
	req := &types.SearchRequest{
		IndexNames:   []string{"ragflow_" + tenant},
		KbIDs:        []string{kb},
		OrderBy:      (&types.OrderByExpr{}).Asc("id"),
		SelectFields: fields,
		Filter:       filter,
	}
	return engine.WalkRows(ctx, w.eng, req, func(rows []map[string]any) error {
		for _, row := range rows {
			if err := visit(row); err != nil {
				return err
			}
		}
		return nil
	})
}

func (m *structureMerge) addStoredRow(row map[string]any) error {
	id := structureString(row["id"])
	if structureRowType(row) == "kg_build_meta" {
		m.markers[id] = types.CompilationKind(row)
		return nil
	}
	b := structureRowBucket(row)
	key := b.group()
	m.stored = append(m.stored, storedStructureRow{id, key, b.CompileKwd})
	if b.FromEntity != "" {
		m.edges = append(m.edges, storedStructureEdge{key, b.entityKey(b.FromEntity), b.entityKey(b.ToEntity), b.FromType, b.ToType})
	} else {
		m.entities.add(b)
		if raw := row["contract"]; raw != nil {
			if old := common.ParseActionContract(raw); !old.IsEmpty() {
				m.contracts[id] = old
			}
		}
	}
	for _, doc := range firstStringSlice(row["source_doc_ids"]) {
		if replacesStructure(m.replaced, doc, b.CompileKwd) {
			m.touched[key] = true
		} else {
			m.prior.add(doc, key)
		}
	}
	return nil
}

// Wait until all classes are known. A retraction can leave exactly one
// concrete class, bringing unclassified mentions and their edges back to it.
func (m *structureMerge) selectContributors() {
	for key, classes := range m.entities {
		if _, unclassified := classes[""]; unclassified && len(classes) == 2 {
			m.touched[key] = true
		}
	}
	for _, e := range m.edges {
		if m.touched[e.from] || m.touched[e.to] || m.entities.endpointChanged(e.from, e.fromType) || m.entities.endpointChanged(e.to, e.toType) {
			m.touched[e.group] = true
		}
	}
	for key := range m.touched {
		delete(m.entities, key)
	}
	for doc, keys := range m.prior {
		maps.DeleteFunc(keys, func(key string, _ bool) bool { return !m.touched[key] })
		if len(keys) == 0 {
			delete(m.prior, doc)
		}
	}
}

func (m *structureMerge) applyManualFields(tenant, kb string, products []kccommon.Product, buckets []structureBucket) {
	if len(m.contracts) == 0 {
		return
	}
	// Only fresh quotes can supersede a manual edit. Re-reading older
	// document rows must not roll the edited field back to its old value.
	for _, p := range products {
		action, ok := p.Meta["contract"].(common.ActionContract)
		if !ok {
			continue
		}
		b, ok := structureProductBucket(p)
		if !ok || b.FromEntity != "" {
			continue
		}
		_, b.Type, _ = m.entities.resolve(b.entityKey(b.Name), b.Name, b.Type)
		id := b.datasetRowID(tenant, kb)
		if old, found := m.contracts[id]; found {
			m.contracts[id] = old.MergeExtracted(action)
		}
	}
	for i := range buckets {
		b := &buckets[i]
		if old, ok := m.contracts[b.datasetRowID(tenant, kb)]; ok {
			b.keepManualFields(old)
		}
	}
}

func (m *structureMerge) removals(tenant, kb string, buckets []structureBucket) (map[string]bool, map[string]bool) {
	stale := map[string]bool{}
	liveKinds := map[string]bool{}
	for _, row := range m.stored {
		if m.touched[row.group] {
			stale[row.id] = true
		} else {
			liveKinds[row.kind] = true
		}
	}
	for _, b := range buckets {
		delete(stale, b.datasetRowID(tenant, kb))
		liveKinds[structureCompileKind(b.CompileKwd)] = true
	}
	// A previous attempt may have deleted a kind's last entity before
	// failing to delete its marker. Recheck all markers on each retry.
	emptyMarkers := map[string]bool{}
	for id, kind := range m.markers {
		if !liveKinds[kind] {
			emptyMarkers[id] = true
		}
	}
	return stale, emptyMarkers
}

func (w engineWriter) removeStructureRows(ctx context.Context, tenant, kb string, stale map[string]bool) error {
	delete(stale, "")
	for ids := range slices.Chunk(slices.Sorted(maps.Keys(stale)), writeMergedBatchSize) {
		filter := map[string]any{"id": ids, "kb_id": kb}
		deleted, err := w.eng.DeleteChunks(ctx, filter, "ragflow_"+tenant, kb)
		removed := ids
		if err != nil || deleted != int64(len(ids)) {
			// A bulk delete can fail after removing some rows. Only report
			// IDs that the engine confirms are now absent.
			remaining := map[string]bool{}
			readErr := w.walkCompilationRows(ctx, tenant, kb, []string{"id"}, filter, func(row map[string]any) error {
				remaining[structureString(row["id"])] = true
				return nil
			})
			if readErr != nil {
				return errors.Join(err, fmt.Errorf("structure merge check partial deletion: %w", readErr))
			}
			removed = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return remaining[id] })
		}
		w.recordArtifactRemovals(ctx, kb, removed)
		if err != nil {
			return fmt.Errorf("structure merge remove superseded rows: %w", err)
		}
		if len(removed) != len(ids) {
			return fmt.Errorf("structure merge: %d rows remained after deletion", len(ids)-len(removed))
		}
	}
	return nil
}

func (e structureEntities) endpointChanged(key, typ string) bool {
	_, resolved, ok := e.resolve(key, "", typ)
	return !ok || structureEntityTypeKey(typ) != structureEntityTypeKey(resolved)
}

// Only operator edits live exclusively on the dataset row. Quoted fields
// must come from surviving documents so a retraction removes their evidence.
func (b *structureBucket) keepManualFields(old common.ActionContract) {
	for _, field := range common.ActionContractFields() {
		if old.Provenance(field) == common.ContractProvenanceManual {
			b.Contract.SetManual(field, old.Value(field))
		}
	}
}

// A rejected edge has no dataset row to name its contributors. Look for
// active edges incident to incoming entities, including edges from older
// documents. Infinity also replaces rows with delete-then-insert, so after
// an interruption the document rows may be the only record of a survivor.
func (w engineWriter) findMissingStructureSources(ctx context.Context, tenant, kb string, m *structureMerge) error {
	rowTypes := []string{"relation"}
	var recoverVariants map[string]bool
	if w.eng.GetType() == "infinity" {
		rowTypes = append(rowTypes, "entity")
		recoverVariants = m.recoveryVariants()
	} else if len(m.incomingEntities) == 0 {
		return nil
	}
	// Only contributors not already named by a dataset row need proof of
	// completed ingestion.
	discovered := structureSources{}
	fields := append(slices.Clone(structureIdentityFields), "doc_id")
	filter := map[string]any{"kb_id": kb, "scope_kwd": "doc", "available_int": 1, "type_kwd": rowTypes}
	err := w.walkCompilationRows(ctx, tenant, kb, fields, filter, func(row map[string]any) error {
		doc := asString(row["doc_id"])
		if doc == "" || doc == kb {
			return nil
		}
		b := structureRowBucket(row)
		if m.needsSource(doc, b, recoverVariants) {
			if key := b.group(); !m.prior[doc][key] {
				discovered.add(doc, key)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("structure merge discover document rows: %w", err)
	}
	return w.addCompletedSources(ctx, kb, m, discovered)
}

func (m *structureMerge) recoveryVariants() map[string]bool {
	recoverVariants := map[string]bool{}
	for _, variants := range m.replaced {
		if len(variants) == 0 {
			recoverVariants[string(kccommon.VariantStructure)] = true
			recoverVariants[string(kccommon.VariantMindmap)] = true
			break
		}
		for _, variant := range variants {
			recoverVariants[variant] = true
		}
	}
	return recoverVariants
}

func (m *structureMerge) needsSource(doc string, b structureBucket, recoverVariants map[string]bool) bool {
	if replacesStructure(m.replaced, doc, b.CompileKwd) {
		return false
	}
	variant, err := KwdToVariant(b.CompileKwd)
	if err != nil {
		return false
	}
	return recoverVariants[string(variant)] || m.incomingEntities[b.entityKey(b.FromEntity)] || m.incomingEntities[b.entityKey(b.ToEntity)]
}

func (w engineWriter) addCompletedSources(ctx context.Context, kb string, m *structureMerge, discovered structureSources) error {
	for docs := range slices.Chunk(slices.Sorted(maps.Keys(discovered)), docProductsBatchSize) {
		// Offline readers have no task database. Production injects it through WithStorage.
		if w.db != nil {
			completed, err := dao.NewDocumentDAO().FilterCompletedDocumentIDs(ctx, w.db, kb, docs)
			if err != nil {
				return fmt.Errorf("structure merge check completed documents: %w", err)
			}
			docs = completed
		}
		for _, doc := range docs {
			for key := range discovered[doc] {
				m.touched[key] = true
				m.prior.add(doc, key)
			}
		}
	}
	return nil
}

// Fetch vectors only for documents identified by the scans. Only the exact
// (document, identity) pairs selected above can contribute to this merge.
func (w engineWriter) structureContributions(ctx context.Context, tenant, kb string, prior structureSources) ([]kccommon.Product, error) {
	var products []kccommon.Product
	fields := append(slices.Clone(compiledSelectFields), "q_*_vec")
	for docs := range slices.Chunk(slices.Sorted(maps.Keys(prior)), docProductsBatchSize) {
		filter := map[string]any{
			"kb_id":         kb,
			"scope_kwd":     "doc",
			"doc_id":        docIDInterfaceSlice(docs),
			"available_int": 1,
			"type_kwd":      []string{"entity", "relation"},
		}
		err := w.walkCompilationRows(ctx, tenant, kb, fields, filter, func(row map[string]any) error {
			doc := asString(row["doc_id"])
			if !prior[doc][structureRowBucket(row).group()] {
				return nil
			}
			variant, err := KwdToVariant(asString(row["compile_kwd"]))
			if err != nil {
				return err
			}
			if p, ok := productFromChunkMap(row, tenant, variant); ok {
				products = append(products, p)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("structure merge load contributing documents: %w", err)
		}
	}
	return products, nil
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
func datasetLevelStructureID(tenant, kb, template string, b structureBucket) string {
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

// StripMergedSources removes products that have lost every source before
// graph reconstruction reads other documents. Shared graph rows still need
// their original source lists so the merge can identify affected aggregates.
func (w engineWriter) StripMergedSources(ctx context.Context, tenant, kb string, deletedDocIDs []string) error {
	if len(deletedDocIDs) == 0 {
		return nil
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	deleted := make(map[string]bool, len(deletedDocIDs))
	for _, d := range deletedDocIDs {
		deleted[d] = true
	}

	var jobs []CompilerJob
	var toDelete, artifacts []string
	retiredStructure := map[string]bool{}
	fields := []string{"id", "source_doc_ids", "scope_kwd", "type_kwd", "compile_kwd"}
	filter := map[string]any{"available_int": 1, "source_doc_ids": deletedDocIDs}
	err := w.walkCompilationRows(ctx, tenant, kb, fields, filter, func(row map[string]any) error {
		id := asString(row["id"])
		// MetaStringSlice copies the engine's list before we filter it in place.
		src := kccommon.MetaStringSlice(row, "source_doc_ids")
		kept := slices.DeleteFunc(src, func(doc string) bool { return deleted[doc] })
		if id == "" || len(src) == len(kept) {
			return nil
		}
		if isDatasetStructureRow(row) {
			if len(kept) == 0 {
				retiredStructure[id] = true
			}
			return nil
		}
		if len(kept) > 0 {
			jobs = append(jobs, w.updateSources(ctx, tenant, kb, id, kept))
			return nil
		}
		toDelete = append(toDelete, id)
		// Wiki pages and sections have their own history.
		if kind := types.CompilationRowType(row); kind != compileKwdWikiPage && kind != compileKwdWikiSection {
			artifacts = append(artifacts, id)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := runCompilerJobs(ctx, jobs); err != nil {
		return err
	}
	if err := w.removeOrphanedRows(ctx, tenant, kb, toDelete, artifacts); err != nil {
		return err
	}
	return w.removeStructureRows(ctx, tenant, kb, retiredStructure)
}

func (w engineWriter) removeOrphanedRows(ctx context.Context, tenant, kb string, ids, artifacts []string) error {
	if len(ids) == 0 {
		return nil
	}
	if recorder := w.versionRecorder(); recorder != nil {
		recorder.RecordRemovals(ctx, tenant, kb, ids, pageRemovalByDocDelete)
	}
	if _, err := w.eng.DeleteChunks(ctx, map[string]any{"id": ids, "kb_id": kb}, "ragflow_"+tenant, kb); err != nil {
		return err
	}
	w.recordArtifactRemovals(ctx, kb, artifacts)
	return nil
}

// Wiki projections can also use the entity discriminator.
func isDatasetStructureRow(row map[string]any) bool {
	if asString(row["scope_kwd"]) != "dataset" || types.CompilationKind(row) == "wiki" {
		return false
	}
	kind := structureRowType(row)
	return kind == "entity" || kind == "relation"
}

func (w engineWriter) updateSources(ctx context.Context, tenant, kb, id string, kept []string) CompilerJob {
	return func() error {
		index := "ragflow_" + tenant
		if err := w.eng.UpdateChunks(ctx, map[string]any{"id": id}, map[string]any{"source_doc_ids": kept}, index, kb); err != nil {
			return err
		}
		// History needs the complete row with the new source list.
		if row := w.artifactRowAfterUpdate(ctx, index, kb, id); row != nil {
			row["source_doc_ids"] = kept
			w.recordArtifactVersions(ctx, kb, []map[string]any{row})
		}
		return nil
	}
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
		if !w.SupportsDatasetStructure() {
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
			if !w.SupportsDatasetStructure() {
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
