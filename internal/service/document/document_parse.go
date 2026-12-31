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

package document

import (
	"context"
	"errors"
	"fmt"
	"ragflow/internal/service"
	"strings"
	"sync"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/knowledge_compile"
	ingestionpipeline "ragflow/internal/ingestion/pipeline"
	"ragflow/internal/permission"
	permissionresponse "ragflow/internal/permission/response"
	"ragflow/internal/service/chunkversion"
	"ragflow/internal/storage"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type documentParseLock struct {
	mu   sync.Mutex
	refs int
}

var documentParseLocks = struct {
	sync.Mutex
	locks map[string]*documentParseLock
}{locks: make(map[string]*documentParseLock)}

const (
	cleanupBatchTimeout                    = 30 * time.Second
	taskTerminalMessageSuperseded          = "Task superseded by a new parse request."
	taskTerminalMessageDocumentDeleted     = "Task cancelled by document deletion."
	taskTerminalMessageDocumentRemoved     = "Task cancelled by document removal."
	taskTerminalMessageParseResultsDeleted = "Task cancelled by parse result deletion."
)

func lockDocumentParse(docID string) func() {
	documentParseLocks.Lock()
	lock := documentParseLocks.locks[docID]
	if lock == nil {
		lock = &documentParseLock{}
		documentParseLocks.locks[docID] = lock
	}
	lock.refs++
	documentParseLocks.Unlock()

	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		documentParseLocks.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(documentParseLocks.locks, docID)
		}
		documentParseLocks.Unlock()
	}
}

// cleanupDocumentTask settles and conditionally deletes the document's task
// before purging its run-scoped media cache state. Reusable parser/chunk caches
// are not purged so a reparse after cancellation can reuse completed work. If
// the task starts running between settlement and deletion, the conditional
// delete fails and no cache state is removed for the new run.
func (s *DocumentService) cleanupDocumentTask(ctx context.Context, docID, terminalMessage string) error {
	task, err := s.ingestionTaskSvc.PrepareDocumentTaskForCleanup(ctx, docID, terminalMessage)
	if err != nil {
		return fmt.Errorf("prepare ingestion task for document %s cleanup: %w", docID, err)
	}
	if task != nil {
		if err := s.ingestionTaskSvc.SettleImageUploads(ctx, task); err != nil {
			return fmt.Errorf("settle image uploads for document %s: %w", docID, err)
		}
	}
	if err := s.deletePreparedDocumentTask(ctx, docID, task); err != nil {
		return err
	}
	if task == nil {
		return nil
	}

	return s.purgeRemovedTask(ctx, docID, task)
}

func (s *DocumentService) purgeRemovedTask(ctx context.Context, docID string, task *entity.IngestionTask) error {
	purgeTaskState := s.purgeTaskState
	if purgeTaskState == nil {
		purgeTaskState = ingestionpipeline.PurgeTaskState
	}
	// The task row is gone, so a request cancellation must not skip cleanup that
	// is now retryable only through the 24-hour TTL.
	batchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupBatchTimeout)
	defer cancel()
	if err := purgeTaskState(batchCtx, task.ID); err != nil {
		return fmt.Errorf("purge task state for document %s task %s: %w", docID, task.ID, err)
	}
	return nil
}

func (s *DocumentService) deletePreparedDocumentTask(ctx context.Context, docID string, task *entity.IngestionTask) error {
	if task == nil {
		return nil
	}
	deleted, err := s.ingestionTaskDAO.DeleteIfTerminal(ctx, dao.DB, task.ID)
	if err != nil {
		return fmt.Errorf("delete ingestion task %s for document %s: %w", task.ID, docID, err)
	}
	if deleted != 1 {
		return fmt.Errorf("document %s ingestion task %s started running; stop it before cleanup", docID, task.ID)
	}
	return nil
}

// ValidateDocumentParseSelection verifies that a document without a custom
// pipeline has a parser the built-in registry can run.
func ValidateDocumentParseSelection(doc *entity.Document) error {
	if doc.PipelineID != nil && strings.TrimSpace(*doc.PipelineID) != "" {
		return nil
	}
	parserID := strings.TrimSpace(doc.ParserID)
	registry, err := ingestionpipeline.DefaultRegistry()
	if err != nil {
		return fmt.Errorf("builtin pipeline registry: %w", err)
	}
	if !registry.IsValid(parserID) {
		return fmt.Errorf("%w: document %s: unknown builtin parser_id %q", service.ErrInvalidDocumentParser, doc.ID, parserID)
	}
	return nil
}

func (s *DocumentService) validateStartParsePreconditions(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase) error {
	if permission.UserIDFromContext(ctx) == "" {
		return permission.ErrUnauthenticated
	}
	if doc != nil {
		if err := service.CheckDocumentWrite(ctx, doc.ID, doc.KbID, permission.OperationRun, ""); err != nil {
			_, permissionErr := permissionresponse.Normalize(err)
			return permissionErr
		}
	}
	if err := RequireDocumentParserFeature(ctx, doc); err != nil {
		return err
	}
	if err := service.CheckDatasetReembedding(ctx, dao.DB, kb.ID); err != nil {
		return err
	}
	// Validate storage first so we don't clear prior results and then fail
	// because the document can't be read, leaving the document with neither
	// old nor new parse results.
	if _, err := s.ResolveDocumentBlob(ctx, doc); err != nil {
		return err
	}
	return nil
}

// StartParseDocuments starts parsing a document via the DSL ingestion
// pipeline. It optionally clears prior results (RerunWithDelete), applies
// KB config (ApplyKB), validates storage, and enqueues an ingestion task.
// Extracted from Ingest so other entry points (e.g. ChunkService.Parse)
// can reuse the same start-parse flow.
func (s *DocumentService) StartParseDocuments(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase, opts StartParseOptions) error {
	if err := s.validateStartParsePreconditions(ctx, doc, kb); err != nil {
		return err
	}
	unlock := lockDocumentParse(doc.ID)
	defer unlock()
	if documentHistoryEnabled {
		if err := s.ensureLegacyChunkBaseline(ctx, doc, kb); err != nil {
			return err
		}
	}

	if err := ValidateDocumentParseSelection(doc); err != nil {
		return err
	}

	if opts.ApplyKB {
		if err := s.applyKnowledgebaseParserConfig(ctx, doc, kb); err != nil {
			return err
		}
	}

	if opts.RerunWithDelete {
		if err := ctx.Err(); err != nil {
			return err
		}
		if opts.ContinueOnRequestCancel {
			// The engine can delete chunks before acknowledging the operation.
			// Keep cleanup and enqueue running if the HTTP client disconnects.
			rerunCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
			defer cancel()
			ctx = rerunCtx
		}
		if err := s.clearDocumentParseResults(ctx, doc, kb.TenantID, taskTerminalMessageSuperseded); err != nil {
			return err
		}
	}

	responses, err := s.IngestDocuments(ctx, doc.KbID, []string{doc.ID})
	if err != nil {
		return err
	}
	if len(responses) == 0 {
		return fmt.Errorf("failed to enqueue document %s: empty ingestion response", doc.ID)
	}
	if !strings.HasPrefix(responses[0].Result, "task_id:") {
		return fmt.Errorf("failed to enqueue document %s: %s", doc.ID, responses[0].Result)
	}
	return nil
}

// applyKnowledgebaseParserConfig merges the dataset-scoped parser_config into
// the document's existing component-scoped config and persists the merged
// result before parsing when ApplyKB is requested.
//
// The dataset may contribute a top-level llm_id (used only to fill empty
// Extractor / Compiler node llm_ids) and a top-level modular metadata object
// (parser_config["metadata"] = {enabled, metadata, built_in_metadata}). Those
// are scoped onto the document's existing Extractor nodes via
// service.ApplyComponentScopedParserConfig, which also strips legacy flat
// metadata fields. No top-level llm_id is written, and when the dataset sets
// no metadata no top-level metadata key is left behind; the document's own
// component nodes and unrelated keys are preserved. Nested maps/slices are
// deep-copied so a failed persist cannot mutate the caller's document or the
// source dataset. On a persistence failure the document's in-memory config is
// left untouched.
func (s *DocumentService) applyKnowledgebaseParserConfig(ctx context.Context, doc *entity.Document, kb *entity.Knowledgebase) error {
	if doc == nil || kb == nil {
		return fmt.Errorf("apply dataset parser config: document and dataset are required")
	}

	merged := deepCopyJSONMap(doc.ParserConfig)
	if merged == nil {
		merged = entity.JSONMap{}
	}

	// The dataset's llm_id is used only as the helper's fill value for empty
	// Extractor/Compiler node llm_ids. It is resolved from the same persisted
	// source the dataset writer uses (explicit top-level value, else the
	// tenant-resolved value already scoped into the dataset's Extractor nodes).
	// No top-level llm_id flat key is written (the pipeline ignores it), and
	// any legacy top-level llm_id the document already carries is dropped
	// rather than re-written into the result.
	llmID := resolveDatasetLLMID(kb.ParserConfig)
	delete(merged, "llm_id")

	// Carry the dataset's modular metadata object when present. Resolution
	// follows the dataset reader contract: the top-level modular object
	// first, else the first (sorted) Extractor node carrying modular metadata
	// — the stored form after component scoping. When absent everywhere the
	// dataset expresses "no metadata config": reset each existing Extractor
	// node's metadata to the disabled default directly, mirroring the Python
	// apply_kb defaults, without creating a top-level key the helper would
	// otherwise have to clean up.
	meta, metaOK, fromTopLevel := resolveDatasetModularMetadata(kb.ParserConfig)
	if metaOK {
		merged["metadata"] = deepCopyValue(meta)
	} else {
		for _, cpnID := range common.SortedExtractorKeys(map[string]any(merged)) {
			params, ok := nodeParams(merged[cpnID])
			if !ok {
				continue
			}
			params["metadata"] = map[string]any{
				"enabled":           false,
				"metadata":          []any{},
				"built_in_metadata": []any{},
			}
		}
	}

	merged = service.ApplyComponentScopedParserConfig(merged, llmID)
	if !fromTopLevel {
		// The dataset itself carries no top-level modular object: never leave
		// the transport key behind, mirroring the stored dataset shape.
		delete(merged, "metadata")
	}

	// Update settings and version state in one transaction, locking the
	// dataset row before the document write to match removal writers.
	if err := dao.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dao.LockDatasetRow(ctx, tx, doc.KbID); err != nil {
			return err
		}
		if err := s.documentDAO.UpdateByID(ctx, tx, doc.ID, map[string]interface{}{
			"parser_config": entity.JSONMap(merged),
		}); err != nil {
			return err
		}
		updated, err := s.documentDAO.GetByID(ctx, tx, doc.ID)
		if err != nil {
			return err
		}
		return recordDocumentVersionSettingsTx(ctx, tx, doc.KbID,
			[]entity.DatasetVersionChange{documentVersionChange(entity.DatasetVersionChangeActionUpdate, updated)},
			[]*entity.Document{updated}, nil)
	}); err != nil {
		return fmt.Errorf("apply dataset parser config for document %s: %w", doc.ID, err)
	}
	doc.ParserConfig = merged
	return nil
}

// nodeParams returns a writable view of a component node's params, accepting
// both the decoded (map[string]any) and entity (entity.JSONMap) shapes.
// The returned map shares storage with the input, so writes are visible.
func nodeParams(raw any) (map[string]any, bool) {
	switch params := raw.(type) {
	case map[string]any:
		return params, true
	case entity.JSONMap:
		return map[string]any(params), true
	default:
		return nil, false
	}
}

// nodeModularMetadata returns the node's modular metadata object
// ({enabled, metadata, built_in_metadata}) in either stored map shape.
func nodeModularMetadata(params map[string]any) (map[string]any, bool) {
	if meta, ok := params["metadata"].(map[string]any); ok {
		return meta, true
	}
	if meta, ok := params["metadata"].(entity.JSONMap); ok {
		return map[string]any(meta), true
	}
	return nil, false
}

// resolveDatasetModularMetadata returns the dataset's effective modular
// metadata config, following the dataset reader contract: the top-level
// modular object first, else the first (sorted) Extractor node carrying
// modular metadata — the stored form after component scoping. It reports
// whether any was found and whether it came from the top level. The returned
// map is a live view of the dataset config; callers must copy before mutating.
func resolveDatasetModularMetadata(parserConfig entity.JSONMap) (map[string]any, bool, bool) {
	if mm, ok := parserConfig["metadata"].(map[string]any); ok {
		return mm, true, true
	}
	if mm, ok := parserConfig["metadata"].(entity.JSONMap); ok {
		return map[string]any(mm), true, true
	}
	for _, cpnID := range common.SortedExtractorKeys(map[string]any(parserConfig)) {
		params, ok := nodeParams(parserConfig[cpnID])
		if !ok {
			continue
		}
		if meta, ok := nodeModularMetadata(params); ok {
			return meta, true, false
		}
	}
	return nil, false, false
}

// resolveDatasetLLMID returns the dataset's effective LLM id: an explicit
// non-empty top-level llm_id first, else the first (sorted) Extractor node's
// non-empty llm_id (populated from the tenant default at dataset write time).
// Empty means the dataset carries no llm_id and empty node llm_ids stay empty.
func resolveDatasetLLMID(parserConfig entity.JSONMap) string {
	if s, ok := parserConfig["llm_id"].(string); ok && strings.TrimSpace(s) != "" {
		return s
	}
	for _, cpnID := range common.SortedExtractorKeys(map[string]any(parserConfig)) {
		params, ok := nodeParams(parserConfig[cpnID])
		if !ok {
			continue
		}
		if s, ok := params["llm_id"].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// AssertIngestionTasksTerminal verifies none of the documents has an
// in-flight (RUNNING/STOPPING) ingestion task. Used as a batch pre-check
// before re-parsing so a single non-terminal doc rejects the whole request
// up front instead of partially cleaning some docs then failing.
func (s *DocumentService) AssertIngestionTasksTerminal(ctx context.Context, docIDs []string) error {
	for _, docID := range docIDs {
		task, err := s.ingestionTaskDAO.GetByDocumentID(ctx, dao.DB, docID)
		if err != nil {
			return fmt.Errorf("check ingestion task for %s: %w", docID, err)
		}
		if task != nil && common.IsRunningOrStopping(task.Status) {
			return fmt.Errorf("document %s ingestion task %s is %s; stop it and wait for a terminal state before re-parsing", docID, task.ID, task.Status)
		}
	}
	return nil
}

func (s *DocumentService) clearDocumentParseResults(ctx context.Context, doc *entity.Document, tenantID, terminalMessage string) error {
	if doc == nil {
		return fmt.Errorf("document is nil")
	}

	// Settle and conditionally delete the task before touching cache state or
	// durable results. A task that starts running after preparation blocks the
	// delete and leaves both the document and its results intact.
	if err := s.cleanupDocumentTask(ctx, doc.ID, terminalMessage); err != nil {
		return err
	}

	if s.docEngine == nil {
		// No engine, no rows to remove: the counters are the whole record.
		if err := s.clearDocumentAndKBCountersForRerun(doc.ID, doc.KbID); err != nil {
			return err
		}
		cleanupPreviewArtifacts(ctx, doc)
		return nil
	}

	indexName := fmt.Sprintf("ragflow_%s", tenantID)
	exists, err := s.docEngine.ChunkStoreExists(ctx, indexName, doc.KbID)
	if err != nil {
		return err
	}
	if !exists {
		if err := s.clearDocumentAndKBCountersForRerun(doc.ID, doc.KbID); err != nil {
			return err
		}
		cleanupPreviewArtifacts(ctx, doc)
		return nil
	}
	variants, taskTypes, err := s.documentKnowledgeCompileTypes(ctx, tenantID, doc.KbID, doc.ID)
	if err != nil {
		return fmt.Errorf("resolve generated products for document %s: %w", doc.ID, err)
	}
	// The generated-row delete also matches hidden parents. Collect their
	// image references before deleting any rows, then reclaim after deletion.
	ids, imageRefs, err := s.cleanSourceImages(ctx, indexName, doc.KbID, doc.ID)
	if err != nil {
		return fmt.Errorf("clean source images for document %s: %w", doc.ID, err)
	}
	defer s.reclaimDocumentImages(ctx, indexName, doc.KbID, doc.ID, imageRefs)
	if err := s.deleteDocumentGeneratedChunks(ctx, tenantID, doc.KbID, doc.ID); err != nil {
		return fmt.Errorf("delete generated products for document %s: %w", doc.ID, err)
	}
	if err = s.deleteSourceChunks(ctx, indexName, doc.KbID, ids); err != nil {
		return err
	}
	// The counters are cleared only once the rows are gone. Clearing them first -
	// the old order - turned a failed removal into a document that reports zero
	// chunks while the engine still answers with them, and nothing repaired that:
	// the counts the reparse was about to reset had already been thrown away, so
	// the state looked finished to every later reader.
	if err := s.clearDocumentAndKBCountersForRerun(doc.ID, doc.KbID); err != nil {
		return err
	}
	cleanupPreviewArtifacts(ctx, doc)
	if len(variants) == 0 {
		common.Warn(fmt.Sprintf("skip document cleanup event for %s: existing knowledge products have no routing metadata", doc.ID))
		return nil
	}
	publishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := knowledge_compile.PublishDeleted(publishCtx, tenantID, doc.KbID, doc.ID, variants, taskTypes); err != nil {
		return fmt.Errorf("publish document cleanup for %s: %w", doc.ID, err)
	}
	return nil
}

func (s *DocumentService) clearDocumentAndKBCountersForRerun(docID, kbID string) error {
	return dao.DB.Transaction(func(tx *gorm.DB) error {
		// Lock KB before document, matching removal writers.
		if err := dao.LockDatasetRow(tx.Statement.Context, tx, kbID); err != nil {
			return err
		}
		var current entity.Document
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND kb_id = ?", docID, kbID).
			First(&current).Error; err != nil {
			return err
		}

		if current.TokenNum == 0 && current.ChunkNum == 0 && current.ProcessDuration == 0 {
			return nil
		}

		result := tx.Model(&entity.Document{}).
			Where("id = ? AND kb_id = ?", docID, kbID).
			Updates(map[string]interface{}{
				"token_num":        0,
				"chunk_num":        0,
				"process_duration": 0,
			})
		if result.Error != nil {
			return result.Error
		}
		if current.TokenNum == 0 && current.ChunkNum == 0 {
			return nil
		}

		result = tx.Model(&entity.Knowledgebase{}).
			Where("id = ?", kbID).
			Updates(map[string]interface{}{
				"token_num": gorm.Expr("token_num - ?", current.TokenNum),
				"chunk_num": gorm.Expr("chunk_num - ?", current.ChunkNum),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("knowledgebase not found")
		}
		return nil
	})
}

func (s *DocumentService) ParseDocuments(ctx context.Context, datasetID string, docIDs []string) ([]*service.ParseDocumentResponse, error) {
	// deduplicate the document id
	uniqueDocIDs := common.Deduplicate(docIDs)
	if uniqueDocIDs == nil || len(uniqueDocIDs) == 0 {
		return nil, fmt.Errorf("no documents to parse")
	}

	var responses []*service.ParseDocumentResponse

	documents := make(map[string]*entity.Document, len(uniqueDocIDs))
	loadErrors := make(map[string]error)
	for _, batch := range chunkDocumentIDs(uniqueDocIDs, cancelAllTaskBatchSize) {
		rows, err := s.documentDAO.GetByIDs(ctx, dao.DB, batch)
		if err != nil {
			for _, id := range batch {
				documents[id], loadErrors[id] = s.documentDAO.GetByID(ctx, dao.DB, id)
			}
			continue
		}
		for _, doc := range rows {
			documents[doc.ID] = doc
		}
	}
	inDataset := make([]string, 0, len(documents))
	for _, id := range uniqueDocIDs {
		if doc := documents[id]; doc != nil && doc.KbID == datasetID {
			inDataset = append(inDataset, id)
		}
	}
	checkWrite := service.PrepareDocumentWriteCheck(ctx, datasetID, inDataset, permission.OperationRun, "")
	for _, docID := range uniqueDocIDs {
		doc := documents[docID]
		if doc == nil {
			err := loadErrors[docID]
			if err == nil {
				err = gorm.ErrRecordNotFound
			}
			responses = append(responses, &service.ParseDocumentResponse{DocumentID: docID, Result: err.Error()})
			continue
		}
		if doc.KbID != datasetID {
			return nil, fmt.Errorf("document %s not found in dataset", docID)
		}
		if err := checkWrite(doc.ID); err != nil {
			_, permissionErr := permissionresponse.Normalize(err)
			return nil, permissionErr
		}

		if doc.Status != nil && *doc.Status != "0" {
			errorMessage := fmt.Sprintf("document %s is already parsed", docID)
			responses = append(responses, &service.ParseDocumentResponse{
				DocumentID: docID,
				Result:     errorMessage,
			})
			continue
		}

	}

	common.Info(fmt.Sprintf("parse documents, dataset: %s, documents: %v", datasetID, docIDs))
	return responses, nil
}

// StopParseDocuments stops parsing for the given documents in a dataset.
// It requests stop for the associated ingestion tasks.
// Returns a map with success_count and optionally errors.
func (s *DocumentService) StopParseDocuments(ctx context.Context, datasetID string, docIDs []string) (map[string]interface{}, error) {
	deduped := common.Deduplicate(docIDs)
	if len(deduped) == 0 {
		return nil, fmt.Errorf("no document IDs provided")
	}
	if _, err := s.kbDAO.GetByID(ctx, dao.DB, datasetID); err != nil {
		if dao.IsNotFoundErr(err) {
			return nil, permission.ErrResourceNotFound
		}
		return nil, fmt.Errorf("failed to fetch dataset: %w", err)
	}

	docs, err := s.validateDocsInDataset(ctx, deduped, datasetID)
	if err != nil {
		// Mirror the Python parse/stop endpoint's "Documents not found" message.
		var notInDataset *documentsNotInDatasetError
		if errors.As(err, &notInDataset) {
			quoted := make([]string, len(notInDataset.ids))
			for i, id := range notInDataset.ids {
				quoted[i] = "'" + id + "'"
			}
			return nil, fmt.Errorf("Documents not found: [%s]", strings.Join(quoted, ", "))
		}
		return nil, err
	}
	checkWrite := service.PrepareDocumentWriteCheck(ctx, datasetID, deduped, permission.OperationRun, "")
	for _, doc := range docs {
		if err := checkWrite(doc.ID); err != nil {
			_, permissionErr := permissionresponse.Normalize(err)
			return nil, permissionErr
		}
	}

	var errs []string
	successCount := 0
	for _, doc := range docs {
		if cancelErr := s.CancelDocParse(ctx, doc); cancelErr != nil {
			if errors.Is(cancelErr, ErrParseNotRunning) {
				// Mirror the Python /documents/stop endpoint's message.
				errs = append(errs, "Can't stop parsing document that has not started or already completed")
			} else {
				errs = append(errs, cancelErr.Error())
			}
			continue
		}
		successCount++
	}

	result := map[string]interface{}{"success_count": successCount}
	if len(errs) > 0 {
		result["errors"] = errs
	}
	return result, nil
}

// cancelAllTaskBatchSize bounds the IN-clause size when loading the latest
// ingestion tasks for a dataset-wide cancel, keeping the query within the
// database driver's prepared-statement parameter limit even for very large
// queues.
var cancelAllTaskBatchSize = 1000

// chunkDocumentIDs splits ids into batches of at most size. A non-positive size
// is treated as 1. Order and membership are preserved across the batches.
func chunkDocumentIDs(ids []string, size int) [][]string {
	if size <= 0 {
		size = 1
	}
	if len(ids) == 0 {
		return nil
	}
	var batches [][]string
	for i := 0; i < len(ids); i += size {
		end := i + size
		if end > len(ids) {
			end = len(ids)
		}
		batches = append(batches, ids[i:end])
	}
	return batches
}

// cancellableStatuses returns the subset of runStatuses that RequestStopScoped can
// actually transition (CREATED/SCHEDULED/RUNNING). It scopes the per-task stop so
// a request naming a terminal or derived status (COMPLETED, UNSTART) selects
// documents via the list query but is never reported as cancelled. If none of the
// requested statuses are stoppable the result is empty, which RequestStopScoped
// treats as "cancel nothing".
func cancellableStatuses(runStatuses []string) []string {
	out := make([]string, 0, len(runStatuses))
	for _, st := range runStatuses {
		switch st {
		case common.CREATED, common.SCHEDULED, common.RUNNING:
			out = append(out, st)
		}
	}
	return out
}

// StopParseDocumentsAll stops parsing for every document in a dataset whose
// latest ingestion task matches one of the supplied run statuses. An empty
// runStatuses defaults to DefaultCancelRunStatuses. The matching document IDs are
// resolved server-side with a single unpaginated list query (no client-side
// pagination), then cancelled in bulk: one batch task lookup followed by a
// RequestStop per active task. This keeps the work O(1) with respect to the
// number of documents, avoiding the previous filter-and-paginate cancel loop.
func (s *DocumentService) StopParseDocumentsAll(ctx context.Context, datasetID string, runStatuses []string) (map[string]interface{}, error) {
	if len(runStatuses) == 0 {
		runStatuses = common.DefaultCancelRunStatuses
	}

	ids, err := s.ListDocumentIDsByDatasetIDWithOptions(ctx, dao.DocumentListOptions{
		KbID:        datasetID,
		RunStatuses: runStatuses,
	})
	if err != nil {
		return nil, err
	}
	// A document may map to multiple files (file2document), which would produce
	// duplicate document IDs in the list; collapse them so each document is
	// cancelled and counted at most once.
	ids = common.Deduplicate(ids)
	if len(ids) == 0 {
		return map[string]interface{}{"success_count": 0}, nil
	}
	for _, batch := range chunkDocumentIDs(ids, cancelAllTaskBatchSize) {
		docs, err := s.documentDAO.GetByIDs(ctx, dao.DB, batch)
		if err != nil {
			return nil, err
		}
		inDataset := make([]string, 0, len(docs))
		for _, doc := range docs {
			if doc == nil || doc.KbID != datasetID {
				continue
			}
			inDataset = append(inDataset, doc.ID)
		}
		checkWrite := service.PrepareDocumentWriteCheck(ctx, datasetID, inDataset, permission.OperationRun, "")
		for _, id := range inDataset {
			if err := checkWrite(id); err != nil {
				_, permissionErr := permissionresponse.Normalize(err)
				return nil, permissionErr
			}
		}
	}

	// Load the latest task per document in bounded batches so the IN-clause never
	// exceeds the driver's prepared-statement parameter limit, even for very
	// large queues.
	tasksByDoc := make(map[string]*entity.IngestionTask, len(ids))
	for _, batch := range chunkDocumentIDs(ids, cancelAllTaskBatchSize) {
		batchTasks, err := s.ingestionTaskDAO.GetLatestByDocumentIDs(ctx, dao.DB, batch)
		if err != nil {
			return nil, err
		}
		for docID, task := range batchTasks {
			tasksByDoc[docID] = task
		}
	}

	// The statuses RequestStopScoped is permitted to transition. Only queued or
	// running states are actually stoppable; STOPPED/STOPPING are counted as
	// idempotent successes when encountered out of scope, and terminal states
	// (COMPLETED/FAILED) or any status that drifted out of the requested scope
	// after the list query are left untouched. Restricting the scope to this set
	// also neutralizes a request that names a non-cancellable status (e.g.
	// COMPLETED), which the list query would otherwise select but which must
	// never be reported as cancelled.
	allowed := cancellableStatuses(runStatuses)

	var errs []string
	successCount := 0
	for _, id := range ids {
		task := tasksByDoc[id]
		if task == nil {
			// Selected by the status filter but has no ingestion task to stop:
			// report as a failure rather than a misleading success (the sibling
			// StopParseDocuments endpoint returns ErrParseNotRunning for the same
			// situation).
			errs = append(errs, fmt.Sprintf("document %s: can't stop parsing that has not started or already completed", id))
			continue
		}
		// Hand the task to RequestStopScoped, which re-reads the current status
		// and decides atomically with the transition. This closes the TOCTOU
		// window between the list/lookup read above and the stop: a status that
		// drifted out of the requested scope returns ErrTaskNotInScope and is not
		// reported as cancelled.
		got, err := s.ingestionTaskSvc.RequestStopScoped(ctx, task.ID, allowed)
		if err != nil {
			if errors.Is(err, service.ErrTaskNotInScope) {
				// Already stopped/stopping (idempotent) or drifted out of scope:
				// count an already-cancelled task as success, otherwise skip.
				if got != nil && (got.Status == common.STOPPED || got.Status == common.STOPPING) {
					successCount++
				}
				continue
			}
			errs = append(errs, err.Error())
			continue
		}
		successCount++
	}

	result := map[string]interface{}{"success_count": successCount}
	if len(errs) > 0 {
		result["errors"] = errs
	}
	return result, nil
}

// documentsNotInDatasetError carries the ids that are missing from (or do not
// belong to) a dataset so each endpoint can format its own contract message.
type documentsNotInDatasetError struct {
	datasetID string
	ids       []string
}

// Error mirrors the Python delete endpoint's message.
func (e *documentsNotInDatasetError) Error() string {
	return fmt.Sprintf("These documents do not belong to dataset %s or Document not found: %s", e.datasetID, strings.Join(e.ids, ", "))
}

// validateDocsInDataset deduplicates IDs, fetches the documents, and ensures
// every document exists and belongs to the given dataset. Returns the resolved
// documents.
func (s *DocumentService) validateDocsInDataset(ctx context.Context, docIDs []string, datasetID string) ([]*entity.Document, error) {
	docs, err := s.documentDAO.GetByIDs(ctx, dao.DB, docIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch documents: %w", err)
	}
	invalid := make([]string, 0)
	if len(docs) != len(docIDs) {
		found := make(map[string]struct{}, len(docs))
		for _, d := range docs {
			found[d.ID] = struct{}{}
		}
		for _, id := range docIDs {
			if _, ok := found[id]; !ok {
				invalid = append(invalid, id)
			}
		}
	} else {
		for _, d := range docs {
			if d.KbID != datasetID {
				invalid = append(invalid, d.ID)
			}
		}
	}
	if len(invalid) > 0 {
		return nil, &documentsNotInDatasetError{datasetID: datasetID, ids: invalid}
	}
	return docs, nil
}

// ErrParseNotRunning is returned by CancelDocParse when the document has no
// in-flight ingestion task and is not already stopped. Callers map it to their
// endpoint-specific message (the Python /documents/ingest and /documents/stop messages differ).
var ErrParseNotRunning = errors.New("parse task is not in running status")

// CancelDocParse stops the document's active ingestion task. It returns
// ErrParseNotRunning when the task is absent or already completed/failed.
func (s *DocumentService) CancelDocParse(ctx context.Context, doc *entity.Document) error {
	task, err := s.ingestionTaskDAO.GetByDocumentID(ctx, dao.DB, doc.ID)
	if err != nil {
		return fmt.Errorf("failed to get ingestion task for %s: %w", doc.ID, err)
	}
	if task == nil {
		return ErrParseNotRunning
	}
	switch {
	case common.IsActiveTaskStatus(task.Status):
		if _, err := s.ingestionTaskSvc.RequestStop(ctx, task.ID); err != nil {
			return fmt.Errorf("failed to stop ingestion task %s: %w", task.ID, err)
		}
		return nil
	case task.Status == common.STOPPED:
		return nil
	case task.Status == common.COMPLETED || task.Status == common.FAILED:
		return ErrParseNotRunning
	default:
		return fmt.Errorf("ingestion task %s has unrecognized status %q", task.ID, task.Status)
	}
}

// cleanSourceImages walks source rows once, including hidden parents. Ordinary
// previews can be removed directly. Inline images may still belong to history.
func (s *DocumentService) cleanSourceImages(ctx context.Context, indexName, datasetID, documentID string) ([]string, []entity.ImageRefOwner, error) {
	var ids []string
	var refs []entity.ImageRefOwner
	store := storage.GetStorageFactory().GetStorage()
	err := engine.WalkRows(ctx, s.docEngine, &enginetypes.SearchRequest{
		IndexNames:                []string{indexName},
		KbIDs:                     []string{datasetID},
		IncludeUnavailable:        true,
		Limit:                     sourceChunkAvailabilityBatchSize,
		SelectFields:              []string{"id", "img_id", "extra", "compile_kwd", "type_kwd"},
		IncludeCompilationMarkers: true,
		Filter:                    map[string]any{"doc_id": []string{documentID}},
	}, func(rows []map[string]any) error {
		batchCtx, cancel := context.WithTimeout(ctx, cleanupBatchTimeout)
		defer cancel()
		var previewKeys []string
		for _, row := range rows {
			if enginetypes.IsNavigationRow(row) || strings.TrimSpace(documentStoreString(row["compile_kwd"])) != "" {
				continue
			}
			if id := strings.TrimSpace(documentStoreString(row["id"])); id != "" {
				ids = append(ids, id)
			}
			refs = append(refs, entity.ChunkImageOwners(row)...)
			if key, ok := chunkImageStorageKey(datasetID, row); ok {
				previewKeys = append(previewKeys, key)
			}
		}
		if store != nil && len(previewKeys) > 0 {
			if err := storage.RemoveMany(batchCtx, store, datasetID, previewKeys); err != nil {
				return err
			}
		}
		return batchCtx.Err()
	})
	return ids, refs, err
}

func chunkImageStorageKey(bucket string, chunk map[string]any) (string, bool) {
	id := common.FirstEngineString(chunk["img_id"])
	if id == "" {
		return "", false
	}
	key := chunkversion.ImageObjectName(bucket, id)
	return key, key != ""
}
