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

package task

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/kvrocks"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	knowledgecompiler "ragflow/internal/ingestion/component/knowledge_compiler"
	kc "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/knowledge_compile"
	"ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/chunkversion"
	"ragflow/internal/service/datasetversion"
	"ragflow/internal/tokenizer"

	appcommon "ragflow/internal/common"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// This file is the composition-root wiring for the KnowledgeCompiler ingestion
// component. The component package (internal/ingestion/component/knowledge_compiler)
// is deliberately DB-independent: it owns the compile schema but not the model
// resolution or the storage engine. The DepsResolver seam is injected here, at
// the task-package level, so the component never imports internal/service
// directly (which would invert the dependency direction).
//
// The component returns its compiled knowledge units as chunk-aligned docs merged
// into the upstream chunk stream, so it needs no separate writer: the caller
// (pipeline / downstream tokenizer) handles any persistence, exactly as it does
// for ordinary chunks.

// kcWiringDeps binds the relational handle and document engine the
// knowledge-compiler composition-root wiring reads. The task package is the
// composition root for ingestion runs, so these are bound once at the server
// assembly point via InitKnowledgeCompilerDeps rather than read from the package
// globals (arch_test.go guards that rule). A nil Engine makes the Wiki dirty
// compiler and the Deps resolver fail loud; a nil DB makes the resolver panic on
// a missing Infinity chunk table, which the runner surfaces as a failed compile.
var kcWiringDeps struct {
	DB     *gorm.DB
	Engine engine.DocEngine
	KV     *kvrocks.Client
}

// InitKnowledgeCompilerDeps binds the relational handle and document engine used
// by the knowledge-compiler composition-root wiring (Wiki dirty compiler, Wiki
// map version store, knowledge-compiler Deps resolver). The server assembly
// point passes the process-wide db and engine here instead of the wiring reading
// kcWiringDeps.DB / kcWiringDeps.Engine directly. Call it once during server startup, before any
// ingestion run.
func InitKnowledgeCompilerDeps(db *gorm.DB, eng engine.DocEngine, kv ...*kvrocks.Client) {
	kcWiringDeps.DB = db
	kcWiringDeps.Engine = eng
	kcWiringDeps.KV = nil
	if len(kv) > 0 {
		kcWiringDeps.KV = kv[0]
	}
	models.ConfigureModelCache(kcWiringDeps.KV)
}

func init() {
	kc.SetDepsResolver(newKnowledgeCompilerDepsResolver())
	kc.SetGroupResolver(newKnowledgeCompilerGroupResolver())
	kc.SetTemplateResolver(newKnowledgeCompilerTemplateResolver())
	kc.SetBuiltinCompilerResolver(newKnowledgeCompilerBuiltinResolver())
	knowledge_compile.SetWikiDirtyCompiler(compileDirtyWikiDocument)
	// The four version recorders are installed by the build that keeps dataset
	// history. Without them the compile batches record nothing, and the batch
	// flush returns before it reads a version, so a build that keeps no history
	// pays neither a write nor a lookup.
}

// datasetHeadVersion is the version a compile batch that moved no page hangs its
// dataset-level rows on. Such a batch has no regeneration to version - a delete
// retracting the rows it derived is already the delete's own version - and opening
// one would leave an entry whose change list is empty.
func datasetHeadVersion(ctx context.Context, datasetID string) (int64, error) {
	if datasetID == "" || kcWiringDeps.DB == nil {
		return 0, nil
	}
	kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, kcWiringDeps.DB, datasetID)
	if err != nil {
		return 0, err
	}
	if kb == nil {
		return 0, nil
	}
	return kb.Version, nil
}

// recordArtifactRegenDatasetVersion appends the dataset version a Wiki page
// regeneration produced: the compiler rewrote page bodies, and a page has no
// document row and no chunk, so nothing else on the timeline would say so.
//
// It is installed as a seam because the compile package cannot import the
// version writer: datasetversion imports the dataset service, and the dataset
// service imports the compile package. This package is the composition root that
// already binds the compiler's other dependencies.
func recordArtifactRegenDatasetVersion(ctx context.Context, datasetID string, changes []entity.DatasetVersionChange) (int64, error) {
	if len(changes) == 0 && datasetID == "" {
		return 0, nil
	}
	// The regeneration is the system's work, not the user's. Nobody hand-edited
	// these pages: the change that scheduled the rebuild has a version of its own
	// that already names its author, and this row names it as SourceVersion.
	// Attributing the rebuild to that user as well made it read as a second hand
	// edit of the pages.
	ctx = datasetversion.WithActor(ctx, entity.DatasetVersionSystemActor)
	return datasetversion.RecordContentVersionChangesOwnTx(ctx, datasetID, entity.DatasetVersionKindArtifactRegen, changes)
}

// recordDatasetArtifactVersions records the dataset-level compiled rows a merge
// wrote, so a dataset restore has the "state at version N" the chunk history
// gives a document. A merged row sits outside every document - its doc_id is the
// dataset - and nothing else on the timeline records it.
func recordDatasetArtifactVersions(ctx context.Context, datasetID string, datasetVersion int64, rows []map[string]any) error {
	if datasetID == "" || len(rows) == 0 || kcWiringDeps.DB == nil {
		return nil
	}
	version, meta, err := datasetArtifactHistorySubject(ctx, datasetID, datasetVersion)
	if err != nil {
		return err
	}
	if version <= 0 {
		// No history to anchor to: the build keeps no dataset versions, so there is
		// nothing to record against.
		return nil
	}
	return chunkversion.AppendDatasetArtifactVersions(ctx, kcWiringDeps.DB, datasetID, version, meta, rows)
}

// recordDatasetArtifactRemovals records the dataset-level rows a merge retracted,
// on the same axis recordDatasetArtifactVersions writes.
func recordDatasetArtifactRemovals(ctx context.Context, datasetID string, datasetVersion int64, ids []string) {
	if datasetID == "" || len(ids) == 0 || kcWiringDeps.DB == nil {
		return
	}
	version, _, err := datasetArtifactHistorySubject(ctx, datasetID, datasetVersion)
	if err != nil || version <= 0 {
		return
	}
	chunkversion.AppendDatasetArtifactRemovals(ctx, kcWiringDeps.DB, datasetID, version, ids)
}

// datasetArtifactHistorySubject resolves what the artifact history needs from the
// dataset: the metadata (embedding model, language) a snapshot records about the
// body and vector it holds.
//
// A caller that named no version is not substituted with the dataset's head: the
// head is a version that is already closed, and a change stamped onto it would make
// a restore of it show a state it never had. The writer refuses those calls before
// they reach here (see artifact_version.go); this stays a pass-through so the rule
// lives in one place.
func datasetArtifactHistorySubject(ctx context.Context, datasetID string, datasetVersion int64) (int64, chunkversion.SnapshotMeta, error) {
	kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, kcWiringDeps.DB, datasetID)
	if err != nil {
		return 0, chunkversion.SnapshotMeta{}, err
	}
	if kb == nil {
		return 0, chunkversion.SnapshotMeta{}, nil
	}
	meta := chunkversion.SnapshotMeta{EmbeddingID: kb.EmbdID}
	if kb.Language != nil {
		meta.Language = strings.TrimSpace(*kb.Language)
	}
	return datasetVersion, meta, nil
}

func compileDirtyWikiDocument(ctx context.Context, request knowledge_compile.WikiDirtyRequest) error {
	// The worker runs without a request user, so the version it records would name
	// nobody. The edit that scheduled the regeneration left its user on the dirty
	// row; naming it here attributes the regenerated version to the person whose
	// change the pages describe. An empty actor (a restore or a sweep) leaves the
	// context alone, and the version is written as the system actor.
	// The version the pages are rebuilt from: the edit that marked the document
	// dirty, or the version a restore brought back. The regenerated version names
	// it so the timeline can say what the rebuild belongs to.
	//
	// request.Actor is deliberately not attached: the regenerated version is the
	// system's work and is recorded as such. The dirty row still keeps the user, so
	// an operator can tell who scheduled the rebuild.
	ctx = datasetversion.WithSourceVersion(ctx, request.SourceVersion)
	doc, err := dao.NewDocumentDAO().GetByID(ctx, kcWiringDeps.DB, request.DocumentID)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil
		}
		return fmt.Errorf("Wiki dirty compile: load document: %w", err)
	}
	if doc.KbID != request.DatasetID || (doc.Status != nil && *doc.Status == "0") {
		return replaceDirtyWikiProducts(ctx, request, nil, nil, nil, nil, true)
	}
	compilerParams, err := loadWikiCompilerParams(ctx, doc)
	if err != nil {
		return err
	}
	templateIDs, err := resolveWikiTemplateIDs(ctx, request.TenantID, compilerParams)
	if err != nil {
		return err
	}
	if len(templateIDs) == 0 {
		return replaceDirtyWikiProducts(ctx, request, nil, nil, nil, nil, true)
	}
	dataset, err := dao.NewKnowledgebaseDAO().GetByID(ctx, kcWiringDeps.DB, request.DatasetID)
	if err != nil {
		return fmt.Errorf("Wiki dirty compile: load dataset: %w", err)
	}
	ctx = knowledgecompiler.WithDatasetEmbeddingModel(ctx, knowledgeCompilerEmbeddingModelForDataset(dataset))
	sourceChunks, err := loadActiveSourceChunks(ctx, request)
	if err != nil {
		return err
	}
	if len(sourceChunks) == 0 {
		return replaceDirtyWikiProducts(ctx, request, nil, nil, nil, nil, true)
	}
	compiled := make([]map[string]any, 0)
	affectedSlugs := make([]string, 0)
	removedSlugs := make([]string, 0)
	activeStates := make([]kc.WikiMapActiveState, 0)
	for _, templateID := range templateIDs {
		params := copyStringAnyMap(compilerParams)
		delete(params, "compilation_template_group_id")
		delete(params, "compilation_template_group_ids")
		params["compilation_template_id"] = templateID
		component, err := knowledgecompiler.NewKnowledgeCompilerComponent("Compiler", params)
		if err != nil {
			return err
		}
		output, err := component.Invoke(ctx, kcWiringDeps.DB, map[string]any{
			"chunks":           sourceChunks,
			"tenant_id":        request.TenantID,
			"dataset_id":       request.DatasetID,
			"kb_id":            request.DatasetID,
			"doc_id":           request.DocumentID,
			"wiki_incremental": true,
		})
		if err != nil {
			return fmt.Errorf("Wiki dirty compile document %s: %w", request.DocumentID, err)
		}
		compiled = append(compiled, wikiCompiledRows(output)...)
		affectedSlugs = append(affectedSlugs, stringValues(output["wiki_affected_slugs"])...)
		removedSlugs = append(removedSlugs, stringValues(output["wiki_removed_slugs"])...)
		states, err := decodeWikiActiveStates(output[wikiActiveStatesKey])
		if err != nil {
			return fmt.Errorf("Wiki dirty compile document %s: %w", request.DocumentID, err)
		}
		if len(states) != 1 {
			return fmt.Errorf("Wiki dirty compile document %s: template %s returned no complete active plan", request.DocumentID, templateID)
		}
		activeStates = append(activeStates, states...)
	}
	return replaceDirtyWikiProducts(ctx, request, compiled, appcommon.DeduplicateTrimmed(affectedSlugs), appcommon.DeduplicateTrimmed(removedSlugs), activeStates, false)
}

func loadWikiCompilerParams(ctx context.Context, doc *entity.Document) (map[string]any, error) {
	if params := findCompilerParams(map[string]any(doc.ParserConfig)); params != nil {
		return params, nil
	}
	if doc.PipelineID == nil || strings.TrimSpace(*doc.PipelineID) == "" {
		return map[string]any{}, nil
	}
	canvas, err := dao.NewUserCanvasDAO().GetByID(ctx, kcWiringDeps.DB, *doc.PipelineID)
	if err != nil {
		if err == dao.ErrUserCanvasNotFound {
			return map[string]any{}, nil
		}
		return nil, err
	}
	if params := findCompilerParams(map[string]any(canvas.DSL)); params != nil {
		return params, nil
	}
	return map[string]any{}, nil
}

func findCompilerParams(value any) map[string]any {
	switch typed := value.(type) {
	case entity.JSONMap:
		return findCompilerParams(map[string]any(typed))
	case map[string]any:
		if _, hasBuiltin := typed["builtin_compiler_id"]; hasBuiltin {
			return copyStringAnyMap(typed)
		}
		if _, hasGroup := typed["compilation_template_group_id"]; hasGroup {
			return copyStringAnyMap(typed)
		}
		if _, hasGroups := typed["compilation_template_group_ids"]; hasGroups {
			return copyStringAnyMap(typed)
		}
		if _, hasTemplate := typed["compilation_template_id"]; hasTemplate {
			return copyStringAnyMap(typed)
		}
		for _, child := range typed {
			if params := findCompilerParams(child); params != nil {
				return params
			}
		}
	case []any:
		for _, child := range typed {
			if params := findCompilerParams(child); params != nil {
				return params
			}
		}
	}
	return nil
}

// isWikiCompilerKind reports whether a resolved template kind selects the wiki
// compiler. wiki_page is the legacy spelling kept in older template rows.
func isWikiCompilerKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "wiki", "wiki_page":
		return true
	}
	return false
}

func resolveWikiTemplateIDs(ctx context.Context, tenantID string, params map[string]any) ([]string, error) {
	// builtin_compiler_id wins over the template selectors, exactly as the
	// component resolves it. It must be answered here too: otherwise an
	// incremental wiki recompile would see "no wiki template" and clear the
	// document's wiki rows.
	if builtinID, ok := params["builtin_compiler_id"].(string); ok && strings.TrimSpace(builtinID) != "" {
		builtin, err := service.BuiltinTemplateByID(strings.TrimSpace(builtinID))
		if err != nil {
			return nil, err
		}
		kind := builtin.Kind
		if configured, ok := builtin.Config["kind"].(string); ok && strings.TrimSpace(configured) != "" {
			kind = configured
		}
		if !isWikiCompilerKind(kind) {
			return nil, nil
		}
		return []string{builtin.ID}, nil
	}
	ids := make([]string, 0)
	if templateID, ok := params["compilation_template_id"].(string); ok && strings.TrimSpace(templateID) != "" {
		ids = append(ids, strings.TrimSpace(templateID))
	}
	groupIDs := stringValues(params["compilation_template_group_id"])
	groupIDs = append(groupIDs, stringValues(params["compilation_template_group_ids"])...)
	if len(groupIDs) > 0 {
		resolved, err := dao.NewCompilationTemplateDAO().ResolveGroupTemplateIDs(ctx, kcWiringDeps.DB, tenantID, appcommon.DeduplicateTrimmed(groupIDs))
		if err != nil {
			return nil, err
		}
		ids = append(ids, resolved...)
	}
	ids = appcommon.DeduplicateTrimmed(ids)
	if len(ids) == 0 {
		return nil, nil
	}
	var templates []entity.CompilationTemplate
	if err := kcWiringDeps.DB.WithContext(ctx).
		Where("id IN ? AND status = ?", ids, string(entity.StatusValid)).Find(&templates).Error; err != nil {
		return nil, err
	}
	wikiIDs := make([]string, 0, len(templates))
	for _, template := range templates {
		kind := template.Kind
		if configured, ok := template.Config["kind"].(string); ok && strings.TrimSpace(configured) != "" {
			kind = configured
		}
		if isWikiCompilerKind(kind) {
			wikiIDs = append(wikiIDs, template.ID)
		}
	}
	return appcommon.DeduplicateTrimmed(wikiIDs), nil
}

func loadActiveSourceChunks(ctx context.Context, request knowledge_compile.WikiDirtyRequest) ([]map[string]any, error) {
	docEngine := kcWiringDeps.Engine
	if docEngine == nil {
		return nil, fmt.Errorf("Wiki dirty compile: document engine is unavailable")
	}
	chunks := make([]map[string]any, 0)
	for offset := 0; ; offset += 1000 {
		result, err := docEngine.Search(ctx, &enginetypes.SearchRequest{
			IndexNames: []string{fmt.Sprintf("ragflow_%s", request.TenantID)},
			KbIDs:      []string{request.DatasetID},
			Offset:     offset,
			Limit:      1000,
			SelectFields: []string{
				"id", "doc_id", "docnm_kwd", "content_with_weight", "available_int", "compile_kwd", "toc_kwd",
			},
			Filter: map[string]any{
				"doc_id":        []string{request.DocumentID},
				"available_int": 1,
			},
		})
		if err != nil {
			return nil, err
		}
		if result == nil {
			break
		}
		for _, row := range result.Chunks {
			if strings.TrimSpace(anyString(row["compile_kwd"])) != "" || enginetypes.IsRetiredPageIndexRow(row) {
				continue
			}
			// Stored chunks use content_with_weight; the component accepts text.
			row["text"] = row["content_with_weight"]
			chunks = append(chunks, row)
		}
		if len(result.Chunks) == 0 || int64(offset+len(result.Chunks)) >= result.Total {
			break
		}
	}
	return chunks, nil
}

func wikiCompiledRows(output map[string]any) []map[string]any {
	rows := make([]map[string]any, 0)
	items, _ := output["chunks"].([]any)
	for _, item := range items {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if !enginetypes.IsWikiStagingRow(row) {
			continue
		}
		row["available_int"] = 0
		rows = append(rows, row)
	}
	return rows
}

func replaceDirtyWikiProducts(ctx context.Context, request knowledge_compile.WikiDirtyRequest, rows []map[string]any, affectedSlugs, removedSlugs []string, activeStates []kc.WikiMapActiveState, fullReplace bool) error {
	current := false
	err := kcWiringDeps.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A no-op row write serializes this window with dirty marking and
		// other reconcilers, including SQLite where SELECT FOR UPDATE is ignored.
		if err := tx.Model(&entity.WikiDocumentDirty{}).Where("document_id = ?", request.DocumentID).
			UpdateColumn("revision", gorm.Expr("revision")).Error; err != nil {
			return err
		}
		var dirty entity.WikiDocumentDirty
		if err := tx.Where("document_id = ?", request.DocumentID).First(&dirty).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				return nil
			}
			return err
		}
		if dirty.TenantID != request.TenantID || dirty.DatasetID != request.DatasetID {
			return fmt.Errorf("Wiki dirty compile: request does not match dirty document scope")
		}
		if dirty.Revision != request.Revision {
			return nil
		}
		current = true
		return replaceLockedDirtyWikiProducts(ctx, request, rows, affectedSlugs, removedSlugs, activeStates, fullReplace)
	})
	if err != nil || !current {
		return err
	}
	// The durable dirty row remains until the worker observes successful
	// publication. Publish on unchanged retries too: earlier product writes may
	// already have persisted before a publication failure. Unlock first because
	// the scheduler writes its own durable backlog using another DB transaction.
	return knowledge_compile.PublishCompleted(ctx, request.TenantID, request.DatasetID, request.DocumentID, []string{"wiki"}, []string{kc.TaskTypeWiki})
}

func replaceLockedDirtyWikiProducts(ctx context.Context, request knowledge_compile.WikiDirtyRequest, rows []map[string]any, affectedSlugs, removedSlugs []string, activeStates []kc.WikiMapActiveState, fullReplace bool) error {
	var plannedSlugs map[string]struct{}
	if !fullReplace {
		var err error
		plannedSlugs, err = dirtyWikiPlannedSlugs(request, activeStates)
		if err != nil {
			return err
		}
	}
	docEngine := kcWiringDeps.Engine
	if docEngine == nil {
		return fmt.Errorf("Wiki dirty compile: document engine is unavailable")
	}
	indexName := fmt.Sprintf("ragflow_%s", request.TenantID)
	existing, err := docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames: []string{indexName},
		KbIDs:      []string{request.DatasetID},
		Limit:      10000,
		SelectFields: []string{"id", "compile_kwd", "type_kwd", "slug_kwd", "parent_kwd",
			"content_with_weight", "title_kwd", "summary_with_weight", "topic_kwd",
			"entity_names_kwd", "outlinks_kwd", "related_kb_pages_kwd",
			"source_chunk_ids", "source_doc_ids"},
		Filter: map[string]any{
			"doc_id":        []string{request.DocumentID},
			"type_kwd":      []string{"wiki_page", "wiki_section"},
			"available_int": 0,
		},
	})
	if err != nil {
		return err
	}
	// Both incremental and full replacement need a complete persisted product
	// search before deleting rows, clearing active state, or publishing success.
	if existing != nil && (existing.Total > int64(len(existing.Chunks)) || len(existing.Chunks) >= 10000) {
		return fmt.Errorf("Wiki dirty compile: persisted product search is incomplete")
	}
	newIDs := make(map[string]struct{}, len(rows))
	newPageSlugs := make(map[string]struct{})
	newPageIDs := make(map[string]struct{})
	for _, row := range rows {
		if id := anyString(row["id"]); id != "" {
			newIDs[id] = struct{}{}
		}
		if enginetypes.CompilationRowType(row) == "wiki_page" {
			newPageSlugs[anyString(row["slug_kwd"])] = struct{}{}
			if id := anyString(row["id"]); id != "" {
				newPageIDs[id] = struct{}{}
			}
		}
	}
	// The rows whose body differs from what the engine already holds. A
	// regeneration rewrites the whole plan, but only the changed pages belong in
	// the chunk history: an unchanged page is already described by the newest row
	// the history holds, and writing it again would grow the history on every edit
	// without telling a restore anything new.
	existingByID := make(map[string]map[string]any, len(existing.Chunks))
	if existing != nil {
		for _, row := range existing.Chunks {
			if id := anyString(row["id"]); id != "" {
				existingByID[id] = row
			}
		}
	}
	changedRows := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		previous, ok := existingByID[anyString(row["id"])]
		if ok && sameWikiStagingRow(previous, row) {
			continue
		}
		changedRows = append(changedRows, row)
	}
	if len(rows) > 0 {
		for _, row := range rows {
			indexdoc.RenameTextToContentWithWeight(row)
			schema.StripPrecomputedVectorProvenance(row)
		}
		if _, err := docEngine.InsertChunks(ctx, rows, indexName, request.DatasetID, ""); err != nil {
			return err
		}
	}
	if len(changedRows) > 0 {
		if err := recordWikiStagingVersions(ctx, request, changedRows); err != nil {
			// The pages are already written; a history that misses them makes a
			// later restore fall back to the last version that has them, which is
			// stale but not silent data loss. Reported once per regeneration.
			appcommon.Warn("Wiki dirty compile: failed to record the staging versions",
				zap.String("document_id", request.DocumentID),
				zap.Error(err))
		}
	}
	affected := make(map[string]struct{}, len(affectedSlugs)+len(removedSlugs)+len(newPageSlugs))
	// Emitted rows use the writer's canonical slug, while affected plan slugs
	// may still be bare. Regeneration must also retract the old page sections.
	for slug := range newPageSlugs {
		affected[slug] = struct{}{}
	}
	removed := make(map[string]struct{}, len(removedSlugs))
	for _, slug := range removedSlugs {
		removed[slug] = struct{}{}
	}
	for _, slug := range append(append([]string(nil), affectedSlugs...), removedSlugs...) {
		_, stillPlanned := plannedSlugs[slug]
		_, wasRemoved := removed[slug]
		_, regenerated := newPageSlugs[slug]
		if !fullReplace && wasRemoved && stillPlanned && !regenerated {
			// Another template still owns this unchanged page and emitted no row.
			continue
		}
		affected[slug] = struct{}{}
	}
	affectedPageIDs := make(map[string]struct{})
	currentPageIDs := make(map[string]struct{})
	for id := range newPageIDs {
		// A previous partial delete may have removed this regenerated parent.
		affectedPageIDs[id] = struct{}{}
		currentPageIDs[id] = struct{}{}
	}
	if existing != nil && !fullReplace {
		for _, row := range existing.Chunks {
			if enginetypes.CompilationRowType(row) != "wiki_page" {
				continue
			}
			currentPageIDs[anyString(row["id"])] = struct{}{}
			slug := anyString(row["slug_kwd"])
			_, stillPlanned := plannedSlugs[slug]
			if _, ok := affected[slug]; ok || !stillPlanned {
				affectedPageIDs[anyString(row["id"])] = struct{}{}
			}
		}
	}
	if existing != nil && fullReplace {
		for _, row := range existing.Chunks {
			if enginetypes.CompilationRowType(row) == "wiki_page" {
				removedSlugs = append(removedSlugs, anyString(row["slug_kwd"]))
			}
		}
		removedSlugs = appcommon.DeduplicateTrimmed(removedSlugs)
	}
	staleIDs := make([]string, 0)
	if existing != nil {
		for _, row := range existing.Chunks {
			id := anyString(row["id"])
			_, pageAffected := affectedPageIDs[id]
			parentID := anyString(row["parent_kwd"])
			_, sectionAffected := affectedPageIDs[parentID]
			_, parentExists := currentPageIDs[parentID]
			// A complete snapshot can also identify sections left behind when
			// an earlier external delete removed their page before failing.
			orphanSection := enginetypes.CompilationRowType(row) == "wiki_section" && parentID != "" && !parentExists
			inScope := fullReplace || pageAffected || sectionAffected || orphanSection
			if _, keep := newIDs[id]; id != "" && inScope && !keep {
				staleIDs = append(staleIDs, id)
			}
		}
	}
	if len(staleIDs) > 0 {
		if _, err := docEngine.DeleteChunks(ctx, map[string]any{"id": staleIDs, "kb_id": request.DatasetID}, indexName, request.DatasetID); err != nil {
			return err
		}
		// The pages the regeneration retracted have to leave the timeline as
		// well, or the newest history row would still describe them and a restore
		// of a later version would bring them back.
		if err := recordWikiStagingRemovals(ctx, request, staleIDs); err != nil {
			appcommon.Warn("Wiki dirty compile: failed to record the retracted pages",
				zap.String("document_id", request.DocumentID),
				zap.Error(err))
		}
	}
	if fullReplace {
		if err := clearWikiActiveStates(ctx, docEngine, request); err != nil {
			return err
		}
	}
	if err := putWikiActiveStates(ctx, docEngine, activeStates); err != nil {
		return err
	}
	recordWikiActiveVersion(ctx, request, activeStates)
	return nil
}

func clearWikiActiveStates(ctx context.Context, docEngine engine.DocEngine, request knowledge_compile.WikiDirtyRequest) error {
	_, err := docEngine.DeleteChunks(ctx, map[string]any{
		"kb_id":          request.DatasetID,
		"type_kwd":       "wiki_map_active",
		"available_int":  0,
		"source_doc_ids": []string{request.DocumentID},
	}, fmt.Sprintf("ragflow_%s", request.TenantID), request.DatasetID)
	if err != nil {
		return fmt.Errorf("clear Wiki active MAP state for document %s: %w", request.DocumentID, err)
	}
	return nil
}

// The snapshots carry complete plans, including pages omitted by incremental
// REFINE. Compare their union with stored products after a template changes its
// cache namespace; the new namespace has no prior plan to report removed slugs.
func dirtyWikiPlannedSlugs(request knowledge_compile.WikiDirtyRequest, states []kc.WikiMapActiveState) (map[string]struct{}, error) {
	if len(states) == 0 {
		return nil, fmt.Errorf("Wiki dirty compile: complete active plans are required")
	}
	slugs := make(map[string]struct{})
	for _, state := range states {
		if state.Key == "" || state.TenantID != request.TenantID || state.DatasetID != request.DatasetID || state.DocumentID != request.DocumentID {
			return nil, fmt.Errorf("Wiki dirty compile: active plan has invalid scope")
		}
		var snapshot struct {
			Plan json.RawMessage `json:"plan"`
		}
		if err := json.Unmarshal(state.Payload, &snapshot); err != nil {
			return nil, fmt.Errorf("Wiki dirty compile: decode active plan: %w", err)
		}
		if len(snapshot.Plan) == 0 {
			return nil, fmt.Errorf("Wiki dirty compile: active snapshot is missing its complete plan")
		}
		var pages []struct {
			Slug     string `json:"slug"`
			PageType string `json:"page_type"`
		}
		if err := json.Unmarshal(snapshot.Plan, &pages); err != nil {
			return nil, fmt.Errorf("Wiki dirty compile: decode planned pages: %w", err)
		}
		for _, page := range pages {
			if strings.TrimSpace(page.Slug) == "" {
				return nil, fmt.Errorf("Wiki dirty compile: planned page has no slug")
			}
			// Match the chunk writer's full <page_type>/<slug> identity. Plans
			// already normalize an omitted page type to concept.
			slug := page.Slug
			if !strings.Contains(slug, "/") {
				pageType := strings.TrimSpace(page.PageType)
				if pageType == "" {
					pageType = "concept"
				}
				slug = pageType + "/" + slug
			}
			slugs[slug] = struct{}{}
		}
	}
	return slugs, nil
}

func putWikiActiveStates(ctx context.Context, docEngine engine.DocEngine, states []kc.WikiMapActiveState) error {
	if len(states) == 0 {
		return nil
	}
	// Every state comes from one document's compile, so they share a tenant and
	// dataset: the resolver only runs when the Infinity chunk table is missing.
	store, ok := knowledge_compile.NewWikiMapVersionStoreWithVectorSizeResolver(
		kcWiringDeps.DB,
		docEngine,
		wikiMapVectorSizeResolver(states[0].TenantID, states[0].DatasetID),
	).(kc.WikiMapActiveStateStore)
	if !ok {
		return fmt.Errorf("Wiki dirty compile: active MAP store is unavailable")
	}
	for _, state := range states {
		if err := store.PutWikiMapActiveState(ctx, state); err != nil {
			return err
		}
	}
	return nil
}

// wikiMapVectorSizeResolver resolves, lazily, the vector size a missing Infinity
// chunk table needs. The document-level compile path holds no embedder, so it
// binds the dataset's — kb.tenant_embd_id, else kb.embd_id — like a compile task.
func wikiMapVectorSizeResolver(tenantID, datasetID string) func(context.Context) (int, error) {
	modelFactory := service.NewModelFactory()
	return func(ctx context.Context) (int, error) {
		kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, kcWiringDeps.DB, datasetID)
		if err != nil {
			return 0, fmt.Errorf("Wiki MAP chunk store: load dataset %s: %w", datasetID, err)
		}
		embedder := &kcEmbedder{
			factory:  modelFactory,
			tenantID: tenantID,
			embdID:   datasetEmbeddingID(kb),
			db:       kcWiringDeps.DB,
		}
		return embedderVectorSize(ctx, embedder)
	}
}

// datasetEmbeddingID returns the dataset's embedding model reference for a
// compile task. embd_id is the authoritative column (backfilled to a
// tenant_model row id); an empty value leaves the embedder to its tenant-default
// fallback.
func datasetEmbeddingID(kb *entity.Knowledgebase) string {
	if kb == nil {
		return ""
	}
	return kb.EmbdID
}

// embedderVectorSize reports the vector size a missing Infinity chunk table must
// be created with: an unset dimension is measured with a one-input probe (the
// signal sizes the table with in create_idx, )
func embedderVectorSize(ctx context.Context, embed kc.Embedder) (int, error) {
	if dimension := embed.Dimensions(); dimension > 0 {
		return dimension, nil
	}
	vectors, err := embed.Encode(ctx, []string{"ok"})
	if err != nil {
		return 0, err
	}
	if len(vectors) == 0 || len(vectors[0]) == 0 {
		return 0, fmt.Errorf("embedding returned an empty vector")
	}
	return len(vectors[0]), nil
}

func copyStringAnyMap(source map[string]any) map[string]any {
	result := make(map[string]any, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func stringValues(value any) []string {
	switch typed := value.(type) {
	case string:
		return []string{typed}
	case []string:
		return typed
	case []any:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			if value, ok := item.(string); ok {
				result = append(result, value)
			}
		}
		return result
	}
	return nil
}

// newKnowledgeCompilerGroupResolver builds the production GroupResolver backed by
// the compilation_template DAO. Without it, any config carrying
// compilation_template_group_id would fail loud at runtime (the component
// refuses to silently drop the compilation_template_ids stamp). It resolves each
// group id to its child template ids so group-based configs stamp the full set
// on every compiled unit.
func newKnowledgeCompilerGroupResolver() kc.GroupResolver {
	tmplDAO := dao.NewCompilationTemplateDAO()
	return func(ctx context.Context, db *gorm.DB, tenantID string, groupIDs []string) ([]string, error) {
		return tmplDAO.ResolveGroupTemplateIDs(ctx, db, tenantID, groupIDs)
	}
}

// newKnowledgeCompilerTemplateResolver builds the production TemplateResolver
// backed by the compilation_template DAO. It loads a single template by id and
// returns its id, kind (which selects the Go variant via common.KindToVariant),
// and config (the template "content"). Without it, any config carrying
// compilation_template_id would fail loudly at runtime.
//
// A published model compiles from its immutable snapshot rather than from the
// working config. That is the whole point of the version table: an edit takes
// effect when it is published, not when it is saved, so a draft in progress
// cannot silently change what the corpus is extracted against. Version 0 means
// nothing has ever been published (every template that predates the model
// lifecycle), and those still compile from the config they carry.
func newKnowledgeCompilerTemplateResolver() kc.TemplateResolver {
	tmplDAO := dao.NewCompilationTemplateDAO()
	versionDAO := dao.NewCompilationTemplateVersionDAO()
	return func(ctx context.Context, db *gorm.DB, tenantID, templateID string) (kc.TemplateInfo, error) {
		t, err := tmplDAO.GetTemplate(ctx, db, tenantID, templateID)
		if err != nil {
			// Built-in templates live on disk, not in the table. A canvas node
			// that references one by id (the memory pipeline selects
			// memory_notes / memory_facts this way) resolves here instead of
			// failing because the row was never materialized.
			if builtin, berr := service.BuiltinTemplateByID(templateID); berr == nil {
				return kc.TemplateInfo{
					ID:     builtin.ID,
					Kind:   builtin.Kind,
					Config: map[string]any(builtin.Config),
				}, nil
			}
			return kc.TemplateInfo{}, err
		}
		config := map[string]any(t.Config)
		if t.Version > 0 {
			snapshot, err := versionDAO.GetByVersion(ctx, db, tenantID, templateID, t.Version)
			if err != nil {
				return kc.TemplateInfo{}, fmt.Errorf("knowledge_compiler: load published model %s@%d: %w", templateID, t.Version, err)
			}
			config = map[string]any(snapshot.Config)
		}
		return kc.TemplateInfo{
			ID:      t.ID,
			Kind:    t.Kind,
			Config:  config,
			Version: t.Version,
		}, nil
	}
}

// newKnowledgeCompilerBuiltinResolver builds the production
// BuiltinCompilerResolver. A builtin_compiler_id names a compiler definition
// shipped with the product (the YAML templates under
// internal/ingestion/knowledge_compile/templates), so it resolves from disk and
// never from the tenant's compilation_template table: the same saved canvas must
// compile the same way for every tenant, and a user template that happens to
// share the id must not shadow it.
func newKnowledgeCompilerBuiltinResolver() kc.BuiltinCompilerResolver {
	return func(_ context.Context, id string) (kc.TemplateInfo, error) {
		builtin, err := service.BuiltinTemplateByID(id)
		if err != nil {
			return kc.TemplateInfo{}, fmt.Errorf("knowledge_compiler: unknown builtin_compiler_id %q: %w", id, err)
		}
		return kc.TemplateInfo{
			ID:     builtin.ID,
			Kind:   builtin.Kind,
			Config: map[string]any(builtin.Config),
		}, nil
	}
}

// newKnowledgeCompilerDepsResolver builds the production DepsResolver. Each call
// yields a fresh Deps whose ChatInvoker / Embedder are bound to the resolved
// tenant + model ids (captured in the closure), mirroring how the Tokenizer
// component resolves its embedder.
func newKnowledgeCompilerDepsResolver() kc.DepsResolver {
	modelFactory := service.NewModelFactory()
	return func(ctx context.Context, tenantID, llmID, embeddingModel string) (kc.Deps, error) {
		modelCtx, cancelModelLookup := context.WithTimeout(ctx, 30*time.Second)
		defer cancelModelLookup()
		if strings.TrimSpace(llmID) == "" {
			// No explicit chat model was supplied (e.g. the dataset-level deduper
			// is seeded with a global default that may be empty). Resolve the
			// tenant's default chat model so cross-document LLM merging can
			// actually run instead of failing / falling back to a no-op. Use the
			// tenant model ID so later model resolution can use the same persisted
			// tenant model directly.
			defaultInfo, derr := modelFactory.ResolveDefaultInfo(permission.WithTenantID(modelCtx, tenantID), entity.ModelTypeChat)
			if derr != nil || defaultInfo == nil || strings.TrimSpace(defaultInfo.ID) == "" {
				return kc.Deps{}, fmt.Errorf("knowledge_compiler: llm_id is empty and no tenant default chat model available: %w", derr)
			}
			llmID = defaultInfo.ID
			// Keep the fall-through path below for ModelContextLen resolution so
			// both explicit and default model refs share one context-window path.
		}
		// Resolve the chat model's context window so RAPTOR can truncate each
		// cluster's texts to fit the LLM context (mirrors self._llm_model.max_length)
		// ContextLength is the total context window; MaxTokens is only the
		// generation cap and must not be used as the input budget.
		llmMax := kc.DefaultLLMContextLength
		// Bound the model-config lookup and inherit cancellation from the task.
		modelInfo, contextLengthErr := modelFactory.ResolveInfo(permission.WithTenantID(modelCtx, tenantID), entity.ModelTypeChat, llmID)
		if contextLengthErr == nil && modelInfo != nil && modelInfo.ContextLength > 0 {
			llmMax = modelInfo.ContextLength
		}
		// Resolve the model's generation cap (max_output). Cross-document merge
		// judging packs many pairs into one LLM call; the batch must be bounded by
		// BOTH the input window and this output cap, so a large candidate set
		// never overflows max_output and yields a truncated/non-JSON reply. The
		// legacy persisted max_tokens value is the context window; use the
		// separate MaxOutput metadata for the API generation cap.
		llmMaxOutput := 0
		if contextLengthErr == nil && modelInfo != nil && modelInfo.MaxOutput > 0 {
			llmMaxOutput = modelInfo.MaxOutput
		}

		embedder := &kcEmbedder{factory: modelFactory, tenantID: tenantID, embdID: embeddingModel, db: kcWiringDeps.DB}
		mapStore := knowledge_compile.NewWikiMapVersionStoreWithVectorSizeResolver(kcWiringDeps.DB, kcWiringDeps.Engine, func(ctx context.Context) (int, error) {
			return embedderVectorSize(ctx, embedder)
		})
		chatInvoker := kc.ChatInvoker(&kcChatInvoker{factory: modelFactory, tenantID: tenantID, llmID: llmID, db: kcWiringDeps.DB})

		return kc.Deps{
			BatchSubmitter:  knowledge_compile.SubmitCompilerLLMJobs,
			Chat:            chatInvoker,
			Embed:           embedder,
			WikiPages:       &kcWikiPageStore{docEngine: kcWiringDeps.Engine},
			WikiMapVersions: mapStore,
			// HistoricalKNN / Redis are optional (wiki historical dedup,
			// datasetnav lock). They are wired separately when the
			// surrounding pipeline supplies the backing services.
			ModelContextLen: llmMax,
			ModelMaxOutput:  llmMaxOutput,
			Tokenizer:       kcTokenizer{},
		}, nil
	}
}

// kcTokenizer counts tokens with the cl100k_base BPE table the rest of the
// pipeline uses. Production must inject it: with a nil Tokenizer, PackBatches
// falls back to bytes/4, which undercounts CJK text (3 UTF-8 bytes per
// character, but well over one token per character in cl100k). The batch
// budget is half the model's context window, so the undercount pushes
// extraction calls past the window and fails the whole parse.
type kcTokenizer struct{}

func (kcTokenizer) NumTokens(text string) int { return tokenizer.NumTokensFromString(text) }

// kcChatInvoker adapts a factory-created ChatModel to the knowledge compiler.
type kcChatInvoker struct {
	factory  *service.ModelFactory
	tenantID string
	llmID    string
	db       *gorm.DB
}

func (c *kcChatInvoker) Chat(ctx context.Context, req kc.ChatRequest) (*kc.ChatResponse, error) {
	llmID := c.llmID
	if req.LLMID != "" {
		llmID = req.LLMID
	}
	msgs := []models.Message{
		{Role: "system", Content: req.SystemPrompt},
		{Role: "user", Content: req.UserPrompt},
	}
	// knowledge compilation pins per-call-site temperatures
	// (extraction 0.1, merge judging 0.0); nil leaves the driver default.
	config := chatConfigForRequest(req)

	// Group failover wraps the transient-retry loop: when every retry on the
	// current member is exhausted and llmID is a gp- reference, that member
	// flips inactive and the whole call replays once on the next member.
	// A rejected payload (HTTP 4xx other than the transient 408/429 and the
	// member-health 401/402/403) fails identically on any member, so it
	// must not flip one — hence the shared failover canRetry predicate.
	var resp *models.ChatResponse
	err := dao.InvokeWithGroupFailover(ctx, c.db, c.tenantID, entity.ModelTypeChat, llmID,
		func(ctx context.Context) (*models.ChatModel, error) {
			chatModel, rerr := c.factory.NewChatModel(permission.WithTenantID(ctx, c.tenantID), llmID)
			if rerr != nil {
				if !req.DisableRetry {
					runtime.ReportProgressMessage(ctx, "Compiler", "[ERROR] LLM call failed: "+kc.CompactError(rerr))
				}
				return nil, rerr
			}
			return chatModel, nil
		}, nil,
		func(ctx context.Context, chatModel *models.ChatModel) error {
			// Retry transient transport/provider failures (HTTP timeout, reset,
			// connection refused, 5xx, 429) with exponential backoff. A single
			// external-LLM hiccup must not abort the whole knowledge compile — the reply
			// is never cached, so each attempt issues a fresh request. Permanent
			// configuration/model errors (auth, unknown model) are not retried.
			rateKey := chatRateLimitKey(c.tenantID, llmID, chatModel.ModelID)
			failureReporter := kc.RetryFailureReporter{}
			attempt := 0
			callCtx := ctx
			if !req.DisableRetry {
				budgetCtx, cancel := context.WithTimeout(ctx, kcChatTotalTimeout)
				defer cancel()
				callCtx = budgetCtx
			}
			call := func() error {
				attempt++
				release, acquireErr := kcChatLimiter.acquire(callCtx, rateKey)
				if acquireErr != nil {
					return acquireErr
				}
				defer release()
				// Bound each attempt so a stalled LLM provider eventually releases its
				// compile sub-batch. Knowledge compilation prompts can be large and some
				// providers legitimately need several minutes to return a response.
				attemptCtx, cancel := context.WithTimeout(callCtx, kcChatAttemptTimeout)
				defer cancel()
				r, err := func() (*models.ChatResponse, error) {
					finishIO := runtime.TrackIO(callCtx, "Compiler", "LLM call", "")
					defer finishIO()
					return chatModel.ChatWithMessages(attemptCtx, msgs, config, nil, models.ModelCallTaskKnowledgeCompiler)
				}()
				if err != nil {
					kcChatLimiter.penalize(rateKey, err)
					if !req.DisableRetry {
						final := !appcommon.IsTransientError(err) || attempt > kcChatRetryMax
						delay := kcChatRetryDelay
						if final {
							delay = 0
						}
						if message, ok := failureReporter.FailureMessage(attempt, kcChatRetryMax+1, delay, err, final); ok {
							runtime.ReportProgressMessage(callCtx, "Compiler", message)
						}
					}
					return err
				}
				resp = r
				if !req.DisableRetry {
					if message, ok := failureReporter.RecoveryMessage(attempt); ok {
						runtime.ReportProgressMessage(callCtx, "Compiler", message)
					}
				}
				return nil
			}
			if req.DisableRetry {
				return call()
			}
			return appcommon.RetryWithBackoff(callCtx, kcChatRetryMax, kcChatRetryDelay, call, appcommon.IsTransientError)
		}, func(m *models.ChatModel) string { return m.ModelID },
		kcChatFailoverCanRetry)
	if err != nil {
		return nil, err
	}
	content := ""
	if resp != nil && resp.Answer != nil {
		content = *resp.Answer
	}
	return &kc.ChatResponse{Content: content}, nil
}

// chatConfigForRequest maps the compiler's per-call settings onto the provider
// config and returns nil when the call sets nothing, so the driver's configured
// defaults apply untouched. It deliberately does not inject the model's
// configured max_output as max_tokens: call-site or compiler-node settings may
// override it, while the driver keeps its own default when neither is set.
func chatConfigForRequest(req kc.ChatRequest) *models.ChatConfig {
	if req.Temperature == nil && req.TopP == nil && req.PresencePenalty == nil &&
		req.FrequencyPenalty == nil && req.MaxTokens == nil && req.Thinking == nil &&
		!req.DisableThinking && !req.JSONMode && !req.JSONArray {
		return nil
	}
	config := &models.ChatConfig{
		Temperature:      req.Temperature,
		TopP:             req.TopP,
		PresencePenalty:  req.PresencePenalty,
		FrequencyPenalty: req.FrequencyPenalty,
		MaxTokens:        req.MaxTokens,
	}
	// Reasoning models (MiniMax-M1/M3, kimi, qwen) spend the completion budget
	// on visible COT before the structured reply; prefer thinking off for
	// compilation unless the caller explicitly chooses a thinking mode.
	if req.Thinking != nil {
		config.Thinking = req.Thinking
		config.RequireThinkingOff = !*req.Thinking
	} else if req.DisableThinking {
		off := false
		config.Thinking = &off
		config.PreferThinkingOff = true
	}
	if req.JSONMode {
		on := true
		config.JSONMode = &on
	}
	if req.JSONArray {
		config.JSONResponseMode = models.JSONResponseModeObjectOrArray
	} else if req.JSONMode {
		config.JSONResponseMode = models.JSONResponseModeObject
	}
	return config
}

// kcChatRetryMax bounds how many times a transient LLM transport failure is
// retried. Each attempt may run up to kcChatAttemptTimeout, and all attempts
// share kcChatTotalTimeout so one stalled call cannot hold a compile worker for
// hours. Overridable via KC_CHAT_RETRY_MAX.
var kcChatRetryMax = envPositiveInt("KC_CHAT_RETRY_MAX", 4)

// kcChatFailoverCanRetry keeps rate-limit/overload errors on the current model
// member so the shared cooldown can absorb them; retiring a healthy member from
// a gp- group over a transient 429 only shrinks the available capacity.
func kcChatFailoverCanRetry(err error) bool {
	if appcommon.IsRateLimitError(err) {
		return false
	}
	return service.AuxChatFailoverCanRetry(err)
}

// kcChatAttemptTimeout bounds a single Chat call per retry attempt.
// Overridable via KC_CHAT_ATTEMPT_TIMEOUT (Go duration syntax).
var kcChatAttemptTimeout = envDuration("KC_CHAT_ATTEMPT_TIMEOUT", 5*time.Minute)

// kcChatTotalTimeout bounds the wall-clock time spent across every retry
// attempt of one non-JSON Chat call. Overridable via KC_CHAT_TOTAL_TIMEOUT.
var kcChatTotalTimeout = envDuration("KC_CHAT_TOTAL_TIMEOUT", 20*time.Minute)

// kcChatRetryDelay is the initial exponential-backoff delay between retries.
const kcChatRetryDelay = 2 * time.Second

func envPositiveInt(key string, fallback int) int {
	if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			return v
		}
	}
	return fallback
}

func envDuration(key string, fallback time.Duration) time.Duration {
	if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return fallback
}

// kcEmbedder adapts model resolution to the knowledge_compiler Embedder seam.
// Vectors are returned as []float32 to match the component's product schema.
type kcEmbedder struct {
	factory  *service.ModelFactory
	tenantID string
	embdID   string
	db       *gorm.DB
	dim      atomic.Int64
}

func (e *kcEmbedder) Encode(ctx context.Context, texts []string) ([][]float32, error) {
	vecs, _, _, err := e.EncodeWithProvenance(ctx, texts)
	return vecs, err
}

func (e *kcEmbedder) EncodeWithProvenance(ctx context.Context, texts []string) ([][]float32, []string, string, error) {
	if len(texts) == 0 {
		return nil, nil, "", nil
	}
	// Group failover: a gp- reference whose member fails any batch flips
	// inactive and the whole Encode replays once on the next member. A
	// rejected payload fails identically on any member and must not flip
	// one — hence the shared failover canRetry predicate. When embdID is
	// empty, use the tenant default reference itself so a gp- default keeps
	// its failover provenance instead of being collapsed to one member.
	modelRef, err := e.failoverModelRef(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	var out [][]float32
	var accepted []string
	err = dao.InvokeWithGroupFailover(ctx, e.db, e.tenantID, entity.ModelTypeEmbedding, modelRef,
		func(ctx context.Context) (*models.EmbeddingModel, error) {
			return e.resolveModelRef(ctx, modelRef)
		}, nil,
		func(ctx context.Context, mdl *models.EmbeddingModel) error {
			embeds, textsUsed, runErr := kcEncodeBatches(ctx, mdl, texts)
			if runErr != nil {
				return runErr
			}
			out = embeds
			accepted = textsUsed
			return nil
		}, func(m *models.EmbeddingModel) string { return m.ModelID },
		service.AuxChatFailoverCanRetry)
	if err != nil {
		return nil, nil, "", err
	}
	// Derive the vector dimension from the first non-empty vector.
	for _, vec := range out {
		if len(vec) > 0 {
			e.dim.CompareAndSwap(0, int64(len(vec)))
			break
		}
	}
	// Failover group references identify a routing target rather than a single
	// fixed embedding space; omit model provenance so Tokenizer re-encodes
	// against its own resolved member instead of risking cross-member mixing.
	provenanceModel := modelRef
	if strings.HasPrefix(provenanceModel, appcommon.GroupModelRefPrefix) {
		provenanceModel = ""
	}
	return out, accepted, provenanceModel, nil
}

// kcEncodeBatches slices inputs into per-provider batches: providers cap the
// per-request input count and reject larger batches rather than chunking
// internally. The batch size is resolved from the model's capability
// (batch_size in all_models.json) via EmbeddingModel.ResolveBatchSize, which
// falls back to a conservative default. Batches are fanned out on the shared
// compiler pool and concatenated back in input order.
func kcEncodeBatches(ctx context.Context, mdl *models.EmbeddingModel, texts []string) ([][]float32, []string, error) {
	config := &models.EmbeddingConfig{}
	batchSize := mdl.ResolveBatchSize()
	numBatches := (len(texts) + batchSize - 1) / batchSize
	slots := make([][][]float32, numBatches)  // per-batch vector lists, distinct indices => no race
	textSlots := make([][]string, numBatches) // per-batch accepted texts, distinct indices => no race
	jobs := make([]knowledge_compile.CompilerJob, 0, numBatches)
	for b := 0; b < numBatches; b++ {
		b := b
		start := b * batchSize
		end := start + batchSize
		if end > len(texts) {
			end = len(texts)
		}
		batchTexts := texts[start:end]
		jobs = append(jobs, func() error {
			if jobErr := ctx.Err(); jobErr != nil {
				return jobErr
			}
			// Embed inside the model's window: compile products include the summaries
			// and entity descriptions that feed the nav index, and an over-window input
			// is a hard 400/20015 that fails the whole batch instead of being trimmed.
			embeds, jobErr := mdl.Embed(ctx, models.EmbedRequest{Texts: batchTexts}, config, nil, models.ModelCallTaskKnowledgeCompiler)
			if jobErr != nil {
				return fmt.Errorf("knowledge_compiler: embed: %w", jobErr)
			}
			vecs := make([][]float32, len(embeds))
			acceptedTexts := make([]string, len(embeds))
			for i, v := range embeds {
				vecs[i] = float64sToFloat32(v.Embedding)
				acceptedTexts[i] = v.AcceptedText
			}
			slots[b] = vecs
			textSlots[b] = acceptedTexts
			return nil
		})
	}
	if err := knowledge_compile.SubmitCompilerJobs(ctx, jobs); err != nil {
		return nil, nil, err
	}
	// Flatten in input order.
	out := make([][]float32, 0, len(texts))
	accepted := make([]string, 0, len(texts))
	for i, slot := range slots {
		out = append(out, slot...)
		accepted = append(accepted, textSlots[i]...)
	}
	return out, accepted, nil
}

// failoverModelRef returns the reference used by the group failover
// orchestrator. A configured embedding_model wins. When it is empty, the
// tenant default is read as a raw reference so a gp- default stays eligible
// for failover instead of being silently pinned to its first member.
func (e *kcEmbedder) failoverModelRef(ctx context.Context) (string, error) {
	if ref := strings.TrimSpace(e.embdID); ref != "" {
		return ref, nil
	}
	ref, err := e.factory.DefaultModelRefPreservingGroup(permission.WithTenantID(ctx, e.tenantID), entity.ModelTypeEmbedding)
	if err != nil {
		return "", fmt.Errorf("knowledge_compiler: embedding_model is required and no tenant default embedding model is set: %w", err)
	}
	if strings.TrimSpace(ref) == "" {
		return "", fmt.Errorf("knowledge_compiler: embedding_model is required and no tenant default embedding model is set")
	}
	return strings.TrimSpace(ref), nil
}

// resolveModel returns the embedding model to embed with. It prefers the
// explicitly configured embedding_model; when the caller left it unset, it uses
// the tenant's default embedding model reference. A clear error is returned only
// when neither is available, so a KB with no embedding model fails loudly
// instead of silently producing empty vectors.
func (e *kcEmbedder) resolveModel(ctx context.Context) (*models.EmbeddingModel, error) {
	ref, err := e.failoverModelRef(ctx)
	if err != nil {
		return nil, err
	}
	return e.resolveModelRef(ctx, ref)
}

func (e *kcEmbedder) resolveModelRef(ctx context.Context, ref string) (*models.EmbeddingModel, error) {
	embeddingModel, err := e.factory.NewEmbeddingModel(permission.WithTenantID(ctx, e.tenantID), ref)
	if err != nil {
		if embdID := strings.TrimSpace(e.embdID); embdID == "" {
			return nil, fmt.Errorf("knowledge_compiler: embedding_model is required and no tenant default embedding model is set: %w", err)
		}
		return nil, fmt.Errorf("knowledge_compiler: resolve embedding model: %w", err)
	}
	if embeddingModel == nil {
		return nil, fmt.Errorf("knowledge_compiler: embedding model %q is unavailable", ref)
	}
	return embeddingModel, nil
}

func (e *kcEmbedder) Dimensions() int { return int(e.dim.Load()) }

// float64sToFloat32 converts an embedding vector to the product schema's
// []float32 representation.
func float64sToFloat32(in []float64) []float32 {
	out := make([]float32, len(in))
	for i, x := range in {
		out[i] = float32(x)
	}
	return out
}

type kcWikiPageStore struct {
	docEngine               engine.DocEngine
	vectorSearchUnavailable atomic.Bool
}

func (s *kcWikiPageStore) FindSimilarPages(ctx context.Context, tenantID, datasetID string, queryVec []float32, k int) ([]kc.WikiPageCandidate, error) {
	if s == nil || s.docEngine == nil || len(queryVec) == 0 || k <= 0 || strings.TrimSpace(datasetID) == "" {
		return nil, nil
	}
	if s.vectorSearchUnavailable.Load() {
		return nil, nil
	}
	vec := make([]float64, len(queryVec))
	for i, v := range queryVec {
		vec[i] = float64(v)
	}
	vectorField := appcommon.VectorColumnName(len(vec))
	req := &enginetypes.SearchRequest{
		IndexNames:   []string{fmt.Sprintf("ragflow_%s", tenantID)},
		KbIDs:        []string{datasetID},
		Limit:        k,
		SelectFields: []string{"id", "slug_kwd", "title_kwd", "page_type_kwd", "compile_kwd", "type_kwd", "entity_type_kwd", "topic_kwd", "plan_group_kwd", "summary_with_weight", "entity_names_kwd", "related_kb_pages_kwd", "outlinks_kwd", "source_chunk_ids", "_score"},
		// Select dataset-level pages, not document rows or sections, as plan matches.
		Filter: map[string]interface{}{
			"type_kwd":      "wiki_page",
			"available_int": 1,
		},
		MatchExprs: []interface{}{&enginetypes.MatchDenseExpr{
			VectorColumnName:  vectorField,
			EmbeddingData:     vec,
			EmbeddingDataType: "float",
			DistanceType:      "cosine",
			TopN:              k,
			ExtraOptions:      map[string]interface{}{"similarity": 0.0},
		}},
	}
	res, err := s.docEngine.Search(ctx, req)
	if err != nil {
		if isMissingVectorFieldMappingError(err, vectorField) {
			if s.vectorSearchUnavailable.CompareAndSwap(false, true) {
				appcommon.Warn("wiki: skipping similar-page lookup because vector field is not mapped",
					zap.String("tenant_id", tenantID),
					zap.String("dataset_id", datasetID),
					zap.String("index_name", req.IndexNames[0]),
					zap.String("vector_field", vectorField),
					zap.Error(err),
				)
			}
			return nil, nil
		}
		return nil, err
	}
	if res == nil {
		return nil, err
	}
	out := make([]kc.WikiPageCandidate, 0, len(res.Chunks))
	for _, row := range res.Chunks {
		out = append(out, wikiPageCandidateFromRow(row))
	}
	return out, nil
}

func isMissingVectorFieldMappingError(err error, field string) bool {
	return err != nil && strings.Contains(err.Error(), fmt.Sprintf("field [%s] does not exist in the mapping", field))
}

func (s *kcWikiPageStore) GetPageBySlug(ctx context.Context, tenantID, datasetID, slug string) (*kc.WikiPageCandidate, error) {
	if s == nil || s.docEngine == nil || strings.TrimSpace(datasetID) == "" || strings.TrimSpace(slug) == "" {
		return nil, nil
	}
	req := &enginetypes.SearchRequest{
		IndexNames:   []string{fmt.Sprintf("ragflow_%s", tenantID)},
		KbIDs:        []string{datasetID},
		Limit:        1,
		SelectFields: []string{"id", "slug_kwd", "title_kwd", "page_type_kwd", "compile_kwd", "type_kwd", "entity_type_kwd", "topic_kwd", "plan_group_kwd", "summary_with_weight", "entity_names_kwd", "related_kb_pages_kwd", "outlinks_kwd", "source_chunk_ids", "_score"},
		Filter: map[string]interface{}{
			"type_kwd": "wiki_page",
			// A slug can also exist in document-level rows; use the merged KB row.
			"available_int": 1,
			"slug_kwd":      slug,
		},
	}
	res, err := s.docEngine.Search(ctx, req)
	if err != nil || res == nil || len(res.Chunks) == 0 {
		return nil, err
	}
	page := wikiPageCandidateFromRow(res.Chunks[0])
	return &page, nil
}

func (s *kcWikiPageStore) FindPagesBySourceChunks(ctx context.Context, tenantID, datasetID string, chunkIDs []string, k int) ([]kc.WikiPageCandidate, error) {
	if s == nil || s.docEngine == nil || len(chunkIDs) == 0 || k <= 0 || strings.TrimSpace(datasetID) == "" {
		return nil, nil
	}
	req := &enginetypes.SearchRequest{
		IndexNames:   []string{fmt.Sprintf("ragflow_%s", tenantID)},
		KbIDs:        []string{datasetID},
		Limit:        k,
		SelectFields: []string{"id", "slug_kwd", "title_kwd", "page_type_kwd", "compile_kwd", "type_kwd", "entity_type_kwd", "topic_kwd", "summary_with_weight", "entity_names_kwd", "related_kb_pages_kwd", "outlinks_kwd", "source_chunk_ids", "_score"},
		Filter: map[string]interface{}{
			"type_kwd": "wiki_page",
			// Chunk co-occurrence is routed from document-level pages.
			"available_int":    0,
			"source_chunk_ids": chunkIDs,
		},
	}
	res, err := s.docEngine.Search(ctx, req)
	if err != nil || res == nil {
		return nil, err
	}
	out := make([]kc.WikiPageCandidate, 0, len(res.Chunks))
	for _, row := range res.Chunks {
		candidate := wikiPageCandidateFromRow(row)
		if candidate.Score == 0 {
			candidate.Score = 0.68
		}
		out = append(out, candidate)
	}
	return out, nil
}

func wikiPageCandidateFromRow(row map[string]interface{}) kc.WikiPageCandidate {
	return kc.WikiPageCandidate{
		ID:             strings.TrimSpace(anyString(row["id"])),
		Slug:           strings.TrimSpace(anyString(row["slug_kwd"])),
		Title:          strings.TrimSpace(anyString(row["title_kwd"])),
		PageType:       enginetypes.WikiPageCategory(row),
		Topic:          strings.TrimSpace(anyString(row["topic_kwd"])),
		PlanGroup:      strings.TrimSpace(anyString(row["plan_group_kwd"])),
		Summary:        strings.TrimSpace(anyString(row["summary_with_weight"])),
		EntityNames:    anyStrings(row["entity_names_kwd"]),
		RelatedKBPages: anyStrings(row["related_kb_pages_kwd"]),
		Outlinks:       anyStrings(row["outlinks_kwd"]),
		SourceChunkIDs: anyStrings(row["source_chunk_ids"]),
		Score:          anyFloat(row["_score"]),
	}
}

func anyString(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	default:
		return ""
	}
}

func anyStrings(v interface{}) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []interface{}:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}

func anyFloat(v interface{}) float64 {
	f, _ := appcommon.ToFloat(v)
	return f
}

// wikiStagingComparedFields are the staging fields whose change means the page
// itself changed. Identity and timestamps are excluded because they do not
// describe the body, and the vector is excluded because it is derived from the
// body the same way every run.
var wikiStagingComparedFields = []string{
	"content_with_weight",
	"title_kwd",
	"summary_with_weight",
	"topic_kwd",
	"entity_names_kwd",
	"entity_type_kwd",
	"outlinks_kwd",
	"related_kb_pages_kwd",
	"source_chunk_ids",
	"source_doc_ids",
	"slug_kwd",
	"parent_kwd",
}

// sameWikiStagingRow reports whether a regenerated row says the same thing as the
// row the engine already holds, so the history does not grow for a page a compile
// rewrote but did not change.
func sameWikiStagingRow(previous, current map[string]any) bool {
	for _, key := range wikiStagingComparedFields {
		if canonicalWikiStagingValue(previous[key]) != canonicalWikiStagingValue(current[key]) {
			return false
		}
	}
	return true
}

// canonicalWikiStagingValue renders a field the same way whether it came from the
// engine (which hands lists back as []interface{}) or from the compiler (which
// writes []string).
func canonicalWikiStagingValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case []string:
		return strings.Join(typed, "\x00")
	case []any:
		parts := make([]string, len(typed))
		for i, item := range typed {
			parts[i] = fmt.Sprint(item)
		}
		return strings.Join(parts, "\x00")
	default:
		return fmt.Sprint(typed)
	}
}

// recordWikiStagingVersions puts the regenerated staging rows on the dataset
// timeline.
//
// Inside a compile batch they wait for the version the batch closes, together with
// the dataset-level rows, the retractions and the compile pointer: a restore of
// that version then finds the pages, the plan they came from and the rows beside
// them. Outside a batch - a caller that writes pages without one - they take the
// version of the edit, which is the only version they can name.
func recordWikiStagingVersions(ctx context.Context, request knowledge_compile.WikiDirtyRequest, rows []map[string]any) error {
	if kcWiringDeps.DB == nil || len(rows) == 0 {
		return nil
	}
	kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, kcWiringDeps.DB, request.DatasetID)
	if err != nil {
		return err
	}
	if kb == nil {
		return nil
	}
	language := ""
	if kb.Language != nil {
		language = *kb.Language
	}
	if knowledge_compile.RecordWikiStagingChanges(ctx, request.DatasetID, request.DocumentID, kb.EmbdID, language, rows) {
		return nil
	}
	version := request.SourceVersion
	if version <= 0 {
		// A row written before the column existed: the dataset's current version
		// is the closest answer, and it is what the old code used.
		version = kb.Version
	}
	if version <= 0 {
		return nil
	}
	return chunkversion.AppendWikiStagingVersions(ctx, kcWiringDeps.DB, request.DatasetID, version,
		chunkversion.SnapshotMeta{EmbeddingID: kb.EmbdID, Language: language}, rows)
}

// recordWikiStagingRemovals puts the retracted staging pages on the timeline.
//
// Inside a compile batch they wait for the version the batch closes, under the same
// number as the pages it rewrote; outside one they take the version of the edit,
// the same version their rewritten siblings carried before the batch owned this.
func recordWikiStagingRemovals(ctx context.Context, request knowledge_compile.WikiDirtyRequest, ids []string) error {
	if kcWiringDeps.DB == nil || len(ids) == 0 {
		return nil
	}
	if knowledge_compile.RecordWikiStagingRemovals(ctx, request.DatasetID, request.DocumentID, ids) {
		return nil
	}
	kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, kcWiringDeps.DB, request.DatasetID)
	if err != nil {
		return err
	}
	if kb == nil {
		return nil
	}
	version := request.SourceVersion
	if version <= 0 {
		version = kb.Version
	}
	if version <= 0 {
		return nil
	}
	if err := chunkversion.AppendTombstones(ctx, kcWiringDeps.DB, request.DatasetID, request.DocumentID, version, ids, ""); err != nil {
		appcommon.Warn("Wiki dirty compile: failed to record the removed products",
			zap.String("dataset_id", request.DatasetID),
			zap.String("document_id", request.DocumentID),
			zap.Int64("dataset_version", version),
			zap.Error(err))
	}
	return nil
}
