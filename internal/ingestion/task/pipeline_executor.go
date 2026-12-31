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
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	agentruntime "ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion"
	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component"
	knowledgecompiler "ragflow/internal/ingestion/component/knowledge_compiler"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/knowledge_compile"
	"ragflow/internal/ingestion/mediacache"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	indexdoc "ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/service"
	"ragflow/internal/service/chunkversion"
	"ragflow/internal/service/datasetversion"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// PipelineResult is the outcome of a pipeline run: chunks have been
// indexed, and these bookkeeping inputs remain for the caller to apply to
// document state (metadata merge + chunk/token counter bumps).
type PipelineResult struct {
	DocID string
	KbID  string
	// TenantID names the tenant whose index holds the document. The finalizer
	// needs it to delete the chunks a re-parse dropped; the index is built from
	// the tenant, not from the dataset.
	TenantID string
	Metadata map[string]any
	// ManagedMetadataKeys lists document metadata keys owned by the pipeline
	// (e.g. Resume mode). On re-parse, any key in this set absent from Metadata
	// is removed while user-maintained keys outside this set stay untouched.
	ManagedMetadataKeys []string
	pipelinePreviewResult
	ChunkCount int
	// OriginalChunkIDs is the set of source chunk ids this run wrote. It drives
	// the document's chunk counter, so parent rows and compiled products are
	// deliberately excluded.
	OriginalChunkIDs []string
	// WrittenChunkIDs is every engine row id this run wrote: source chunks, the
	// parent rows materialised from them and the compiled products. The
	// document-state finalizer diffs it against the chunk history to tombstone
	// the chunks a re-parse dropped. It must hold the complete written set:
	// diffing the source-only set would tombstone the parent and compiled rows
	// the same run just wrote, and a content restore could then never bring
	// them back.
	WrittenChunkIDs []string
	// DatasetVersion is the number this run's chunk baselines are anchored at,
	// reserved once for the whole run. Zero when the run wrote no chunk, i.e. when
	// it has no baselines to anchor. The document-state finalizer records the
	// parse version on this same number, so one parse advances the dataset by one
	// version instead of leaving a reserved gap behind.
	DatasetVersion   int64
	TokenConsumption int
	Duration         float64 // pipeline wall-clock seconds
	// DocName, BuiltInMetadataConfig and AutoMetadataEnabled carry what the
	// document-state finalizer needs to apply built-in metadata
	// (update_time / file_name), mirroring apply_built_in_metadata
	DocName               string
	BuiltInMetadataConfig []any
	AutoMetadataEnabled   bool
	// CompiledVariants and CompiledTaskTypes identify the document-level
	// products that the dataset consumer must merge after the ingestion task
	// reaches its terminal COMPLETED state.
	CompiledVariants  []string
	CompiledTaskTypes []string
}

type PipelineExecutor struct {
	taskCtx     *TaskContext
	canvasID    string
	docBulkSize int
	deps        *ingestion.Deps

	resolvedVersionID string

	indexWriter      *chunkIndexWriter
	deleteChunksFunc DeleteChunksFunc
	// historyAnchor is the dataset version every chunk baseline of this run is
	// stamped with, reserved once on the first batch (see parseBaselineAnchor).
	historyAnchor   *parseBaselineAnchor
	loadDSLFunc     func(ctx context.Context, canvasID string) (string, string, error)
	runPipelineFunc func(ctx context.Context, dsl string) (map[string]any, string, error)
	purgeTaskState  func(ctx context.Context, taskID string) error
	progressSink    pipelinepkg.ProgressSink
}

func validateTaskContext(taskCtx *TaskContext) error {
	if taskCtx == nil {
		return fmt.Errorf("pipeline executor: nil task context")
	}
	if taskCtx.Doc.ID == "" {
		return fmt.Errorf("pipeline executor: empty document id")
	}
	if taskCtx.Doc.KbID == "" && !taskCtx.IsDebug() {
		return fmt.Errorf("pipeline executor: empty document knowledgebase id")
	}
	if taskCtx.Doc.Name == nil || *taskCtx.Doc.Name == "" {
		return fmt.Errorf("pipeline executor: empty document name")
	}
	if taskCtx.Tenant.ID == "" {
		return fmt.Errorf("pipeline executor: empty tenant id")
	}
	return nil
}

// noRefreshChunkInserter is the narrower inserter the ingestion path prefers:
// an engine that implements it can write chunks without waiting for an index
// refresh.
type noRefreshChunkInserter interface {
	InsertChunksNoRefresh(ctx context.Context, chunks []map[string]interface{}, baseName string, datasetID string, language string) ([]string, error)
}

// parseBaselineError marks a failed history write after engine chunks landed,
// so compensation does not delete durable rows.
type parseBaselineError struct{ err error }

func (e *parseBaselineError) Error() string { return e.err.Error() }
func (e *parseBaselineError) Unwrap() error { return e.err }

// insertChunksForIngestion writes non-final chunks through the engine's
// no-refresh path when it offers one, falling back to the plain inserter
// otherwise.
//
// Refreshing every batch adds unnecessary latency. The writer uses the regular
// inserter for its final batch, so all preceding batches become searchable
// before the document task is acknowledged and its completion event is sent.
//
// The first write creates the chunk store, and on Infinity that fixes the
// fulltext analyzer, so the dataset language has to travel with it.
func insertChunksForIngestion(eng engine.DocEngine, db *gorm.DB, language string, meta chunkversion.SnapshotMeta, anchor *parseBaselineAnchor) InsertFunc {
	return func(ctx context.Context, chunks []map[string]any, baseName string, datasetID string) ([]string, error) {
		// Compiled rows ride in this stream and are replaced whole on every
		// recompile. Their review verdict is written by the review endpoint, not
		// by the compiler, so it has to be handed back before the write.
		kccommon.CarryOver(ctx, eng, baseName, datasetID, chunks)
		var (
			ids []string
			err error
		)
		if bulk, ok := eng.(noRefreshChunkInserter); ok {
			ids, err = bulk.InsertChunksNoRefresh(ctx, chunks, baseName, datasetID, language)
		} else {
			ids, err = eng.InsertChunks(ctx, chunks, baseName, datasetID, language)
		}
		if err == nil {
			if histErr := recordParseBaselineWithRetry(ctx, db, anchor, datasetID, meta, chunks); histErr != nil {
				err = &parseBaselineError{err: histErr}
			}
		}
		return ids, err
	}
}

// insertFinalChunksForIngestion waits for the index refresh before returning.
// The final write makes every preceding no-refresh batch searchable before the
// document task is acknowledged and its completion event is published.
func insertFinalChunksForIngestion(eng engine.DocEngine, db *gorm.DB, language string, meta chunkversion.SnapshotMeta, anchor *parseBaselineAnchor) InsertFunc {
	return func(ctx context.Context, chunks []map[string]any, baseName string, datasetID string) ([]string, error) {
		// Same reason as the incremental path: the final batch can still carry
		// compiled rows, and writing them whole would drop their verdict.
		kccommon.CarryOver(ctx, eng, baseName, datasetID, chunks)
		ids, err := eng.InsertChunks(ctx, chunks, baseName, datasetID, language)
		if err == nil {
			if histErr := recordParseBaselineWithRetry(ctx, db, anchor, datasetID, meta, chunks); histErr != nil {
				err = &parseBaselineError{err: histErr}
			}
		}
		return ids, err
	}
}

// recordParseBaselineWithRetry retries failed history baselines a few times
// without re-running the main engine chunk insert. AppendParseBaseline skips
// chunks already baselined at this anchor, so retries do not duplicate landed rows.
func recordParseBaselineWithRetry(ctx context.Context, db *gorm.DB, anchor *parseBaselineAnchor, datasetID string, meta chunkversion.SnapshotMeta, chunks []map[string]any) error {
	const attempts = 3
	var err error
	for attempt := 1; attempt <= attempts; attempt++ {
		err = recordParseBaseline(ctx, db, anchor, datasetID, meta, chunks)
		if err == nil || ctx.Err() != nil {
			return err
		}
		if attempt == attempts {
			break
		}
		delay := time.Duration(attempt) * 100 * time.Millisecond
		common.Warn("Ingestion: parse baseline write failed, retrying history write only",
			zap.Int("attempt", attempt),
			zap.Int("max_attempts", attempts),
			zap.Duration("delay", delay),
			zap.Error(err))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return err
}

// parseBaselineAnchor is the dataset version number a parse anchors its chunk
// baselines at.
//
// It is reserved once per run and shared by every batch: a parse writes its
// chunks batch by batch, and a reservation per batch would spend a number each
// time, pushing the dataset's version far past the few history rows it actually
// gains. The version row itself is written only when the run closes and succeeds
// (see docStateUpdater.apply), on this same number: a parse that fails leaves no
// version behind, and the baselines it did write are rows no version names, which
// a replay ignores (see chunkversion.LatestRowsAt).
//
// Batches may be written concurrently, so the number is taken under a lock: two
// batches must not reserve twice.
type parseBaselineAnchor struct {
	mu      sync.Mutex
	version int64
}

// reserve returns the run's anchor number, reserving it on the first call. A
// reservation error is returned so the caller can fail and retry the batch
// instead of closing a parse version with no usable chunk history.
func (a *parseBaselineAnchor) reserve(ctx context.Context, db *gorm.DB, datasetID string) (int64, error) {
	if a == nil || db == nil || datasetID == "" {
		return 0, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.version > 0 {
		return a.version, nil
	}
	version, err := datasetversion.ReserveVersion(ctx, db, datasetID)
	if err != nil {
		return 0, fmt.Errorf("reserve the parse history anchor of dataset %s: %w", datasetID, err)
	}
	a.version = version
	return version, nil
}

// number is the non-failing form for best-effort anchor users (such as wiki
// staging) that treat an unavailable anchor as "no history".
func (a *parseBaselineAnchor) number(ctx context.Context, db *gorm.DB, datasetID string) int64 {
	version, err := a.reserve(ctx, db, datasetID)
	if err != nil {
		common.Warn("Ingestion: failed to reserve a dataset version for the parse baseline",
			zap.String("dataset_id", datasetID), zap.Error(err))
		return 0
	}
	return version
}

// Version reports the number reserved for the run so far, 0 when it took none.
// It is read once the run finishes, to record its version on the same number.
func (a *parseBaselineAnchor) Version() int64 {
	if a == nil {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.version
}

// recordParseBaseline stores the parse baseline of the chunks a batch just
// wrote. Transient failures are retried by recordParseBaselineWithRetry; if they
// persist the run fails and its reserved anchor never closes a version row.
//
// The anchor is taken before the parse finishes because the run's version row is
// recorded once the whole document is written and has to include every baseline
// it covers; it is reserved rather than recorded because a version row per batch
// would fill the history with entries describing a run that has not finished.
func recordParseBaseline(ctx context.Context, db *gorm.DB, anchor *parseBaselineAnchor, datasetID string, meta chunkversion.SnapshotMeta, chunks []map[string]any) error {
	if len(chunks) == 0 || db == nil {
		return nil
	}
	if !chunkversion.ChunkHistoryAvailable() {
		return nil
	}
	datasetVersion, err := anchor.reserve(ctx, db, datasetID)
	if err != nil {
		return err
	}
	if datasetVersion <= 0 {
		return nil
	}
	if err := chunkversion.AppendParseBaseline(ctx, db, datasetID, datasetVersion, meta, chunks); err != nil {
		return fmt.Errorf("record the parse baseline of dataset %s at version %d: %w", datasetID, datasetVersion, err)
	}
	return nil
}

// NewPipelineExecutor builds the executor for one document run. deps carries
// the process-wide singletons (doc engine, database handle) resolved at the
// server assembly point; the executor never resolves them itself.
func NewPipelineExecutor(
	taskCtx *TaskContext,
	canvasID string,
	docBulkSize int,
	deps *ingestion.Deps,
) (*PipelineExecutor, error) {
	if err := validateTaskContext(taskCtx); err != nil {
		return nil, err
	}
	if strings.TrimSpace(canvasID) == "" {
		return nil, fmt.Errorf("pipeline executor: empty canvas id")
	}
	if deps == nil {
		return nil, fmt.Errorf("pipeline executor: nil dependency bundle")
	}
	// The anchor only carries the number, never the row: a parse writes its version
	// when it closes and succeeds, so a failed run leaves no version behind.
	anchor := &parseBaselineAnchor{}
	svc := &PipelineExecutor{
		taskCtx:       taskCtx,
		canvasID:      canvasID,
		docBulkSize:   docBulkSize,
		deps:          deps,
		historyAnchor: anchor,
		indexWriter: newChunkIndexWriter(
			insertChunksForIngestion(deps.Engine, deps.DB, datasetLanguage(taskCtx), datasetSnapshotMeta(taskCtx), anchor),
			fmt.Sprintf("ragflow_%s", taskCtx.Tenant.ID),
			taskCtx.Doc.KbID,
			docBulkSize,
		).withFinalInsertFunc(insertFinalChunksForIngestion(deps.Engine, deps.DB, datasetLanguage(taskCtx), datasetSnapshotMeta(taskCtx), anchor)),
		deleteChunksFunc: func(ctx context.Context, condition map[string]any, baseName, datasetID string) (int64, error) {
			return deps.Engine.DeleteChunks(ctx, condition, baseName, datasetID)
		},
	}
	svc.loadDSLFunc = svc.loadDSLFromCanvas
	svc.configurePreview()
	svc.runPipelineFunc = svc.runPipelineWithDSL
	svc.purgeTaskState = func(ctx context.Context, taskID string) error {
		if deps.KV == nil {
			return nil
		}
		return mediacache.PurgeTask(ctx, deps.KV, taskID)
	}
	return svc, nil
}

// DeleteChunksFunc removes partially written rows after a failed index write.
type DeleteChunksFunc func(ctx context.Context, condition map[string]any, baseName, datasetID string) (int64, error)

func (s *PipelineExecutor) WithInsertFunc(f InsertFunc) *PipelineExecutor {
	s.indexWriter.insertFunc = f
	s.indexWriter.finalInsertFunc = f
	return s
}

// WithDeleteChunksFunc replaces index-write compensation. It is used by the
// in-memory pipeline tests; production uses the configured document engine.
func (s *PipelineExecutor) WithDeleteChunksFunc(f DeleteChunksFunc) *PipelineExecutor {
	s.deleteChunksFunc = f
	return s
}
func (s *PipelineExecutor) WithLoadDSLFunc(f func(ctx context.Context, canvasID string) (string, string, error)) *PipelineExecutor {
	s.loadDSLFunc = f
	return s
}

func (s *PipelineExecutor) WithRunPipelineFunc(f func(ctx context.Context, dsl string) (map[string]any, string, error)) *PipelineExecutor {
	s.runPipelineFunc = f
	return s
}

// WithProgressSink injects a sink that receives pipeline component progress
// events. The sink owns all document/ingestion_task_log persistence; when
// unset, the pipeline runs DB-independent (progress events are dropped).
func (s *PipelineExecutor) WithProgressSink(sink pipelinepkg.ProgressSink) *PipelineExecutor {
	s.progressSink = sink
	return s
}

func (s *PipelineExecutor) KB() *entity.Knowledgebase { return &s.taskCtx.KB }
func (s *PipelineExecutor) Doc() *entity.Document     { return &s.taskCtx.Doc }
func (s *PipelineExecutor) Tenant() *entity.Tenant    { return &s.taskCtx.Tenant }

func (s *PipelineExecutor) Execute(ctx context.Context) (*PipelineResult, error) {
	ctx = s.withProgressMessageReporter(ctx)
	ctx, finishIOProgress := agentruntime.WithIOProgress(ctx)
	defer finishIOProgress()

	start := time.Now()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	dsl, correctedID, err := s.loadDSLFunc(ctx, s.canvasID)
	if err != nil {
		return nil, err
	}
	if correctedID != "" {
		s.canvasID = correctedID
	}
	var savePreview func(context.Context)
	var run *component.ImageUploadRun
	pipelineCtx := ctx
	if !s.taskCtx.IsDebug() {
		s.persistResolvedPipeline(context.WithoutCancel(ctx))
		ctx, savePreview = component.PrepareDocumentPreview(ctx, s.deps.DB, s.taskCtx.Doc)
		var cache chunkcache.Store
		if s.deps.KV != nil {
			cache = s.deps.KV
		}
		run = component.NewImageUploadRun(s.taskCtx.IngestionTask, cache)
		pipelineCtx = component.WithImageUploadRun(ctx, run)
	}
	defer func() { s.indexWriter.embeddings = nil }()
	pipelineOutput, pipelineDSL, err := s.runPipelineFunc(pipelineCtx, dsl)
	if run != nil && run.Enabled {
		ctx = pipelineCtx
		var previous []entity.ImageRefOwner
		if doc := s.taskCtx.Doc; err == nil && doc.ChunkNum > 0 {
			var collectErr error
			previous, collectErr = chunkversion.CollectImageRefs(ctx, s.deps.Engine, s.indexWriter.baseName, doc.KbID, doc.ID)
			if collectErr != nil {
				s.finishImageRun(ctx, run, nil)
				return nil, fmt.Errorf("collect previous chunk image references: %w", collectErr)
			}
		}
		defer s.finishImageRun(ctx, run, previous)
	}
	if err != nil {
		return nil, err
	}

	if result, handled := s.previewOutput(ctx, pipelineOutput, start); handled {
		return result, nil
	}

	result, err := s.processOutput(ctx, pipelineOutput, start)
	if err != nil {
		return nil, err
	}

	if savePreview != nil {
		savePreview(ctx)
	}

	if pipelineDSL != "" && s.taskCtx.IngestionTask != nil && s.taskCtx.IngestionTask.PipelineLogID != nil && *s.taskCtx.IngestionTask.PipelineLogID != "" {
		var terminalDuration *float64
		if result != nil {
			terminalDuration = &result.Duration
		} else {
			// A successful run with no chunks never wrote a terminal duration
			// to the document, so recompute from the same process_begin_at
			// anchor here instead of letting the log copy the stale mid-run
			// value.
			d := s.terminalDuration(start)
			terminalDuration = &d
		}
		s.recordPipelineLog(context.WithoutCancel(ctx), s.deps.DB, s.taskCtx.Doc.ID, pipelineDSL, string(entity.TaskStatusDone), terminalDuration)
	}

	return result, nil
}

type pipelineMessageReporter interface {
	OnComponentMessage(ctx context.Context, taskID, documentID, component, message string)
}

func (s *PipelineExecutor) withProgressMessageReporter(ctx context.Context) context.Context {
	if s.taskCtx == nil {
		return ctx
	}
	sink, hasSink := s.progressSink.(pipelineMessageReporter)
	taskID := ""
	if s.taskCtx.IngestionTask != nil {
		taskID = s.taskCtx.IngestionTask.ID
	}
	documentID := s.taskCtx.Doc.ID
	return agentruntime.WithProgressMessageCallback(ctx, func(component, message string) {
		common.Info("component progress detail",
			zap.String("component", component),
			zap.String("task_id", taskID),
			zap.String("document_id", documentID),
			zap.String("message", message),
		)
		if !hasSink {
			return
		}
		sinkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		sink.OnComponentMessage(sinkCtx, taskID, documentID, component, message)
	})
}

func (s *PipelineExecutor) prepareIndexChunks(ctx context.Context, pipelineOutput map[string]any) ([]map[string]any, error) {
	chunks, err := indexdoc.NormalizeChunks(pipelineOutput)
	if err != nil {
		return nil, err
	}
	if err := s.prepareRecordChunks(ctx, chunks); err != nil {
		return nil, err
	}
	return chunks, nil
}

func (s *PipelineExecutor) processOutput(ctx context.Context, pipelineOutput map[string]any, start time.Time) (*PipelineResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.taskCtx != nil && s.deps != nil && !s.taskCtx.IsDebug() {
		// Queued or worker-side parses bypass StartParseDocuments, so capture the
		// pre-history baseline in the worker right before the document's rows move.
		if err := chunkversion.EnsureLegacyBaseline(ctx, s.deps.DB, s.deps.Engine, &s.taskCtx.KB, s.taskCtx.Doc.ID); err != nil {
			return nil, fmt.Errorf("capture the legacy chunk baseline before indexing: %w", err)
		}
	}

	chunks, err := s.prepareIndexChunks(ctx, pipelineOutput)
	if err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		s.purgeRunState(ctx)
		return nil, nil
	}

	embeddingTokenConsumption := indexdoc.GetEmbeddingTokenConsumption(pipelineOutput)
	// Keep only the Wiki field alive across indexing, but decode it after the
	// write so that index failures still take precedence.
	rawWikiStates := pipelineOutput[wikiActiveStatesKey]
	managedMetadataKeys := collectManagedMetadataKeys(chunks)
	metadata, err := indexdoc.ProcessChunksForPipeline(
		chunks,
		s.taskCtx.Doc.ID,
		*s.taskCtx.Doc.Name,
		time.Now(),
	)
	if err != nil {
		return nil, err
	}
	parentChunks := indexdoc.MaterializeParentChunks(s.taskCtx.Doc.KbID, chunks)

	tableMeta := indexdoc.AggregateTableDocMetadata(chunks, map[string]interface{}(s.taskCtx.Doc.ParserConfig))
	if tableMeta != nil {
		if metadata == nil {
			metadata = make(map[string]any)
		}
		for k, v := range tableMeta {
			if _, exists := metadata[k]; !exists {
				metadata[k] = v
			}
		}
	}

	// Per-document wiki products are staged as available_int=0 until the
	// dataset-level consumer merges them into available_int=1 products.
	// Final per-document structures and ordinary source chunks are written with
	// available_int=1 unless the document itself is disabled (status=0).
	markCompiledProductsHidden(chunks)
	// Reload status immediately before write: LoadFromIngestionTask copied a
	// snapshot that may be stale if BatchUpdateDocumentStatus ran mid-pipeline.
	docStatus := s.taskCtx.Doc.Status
	if s.deps.DB != nil {
		if persisted, err := dao.NewDocumentDAO().GetByID(ctx, s.deps.DB, s.taskCtx.Doc.ID); err == nil && persisted != nil {
			docStatus = persisted.Status
			s.taskCtx.Doc.Status = persisted.Status
		} else if err != nil {
			common.Warn(fmt.Sprintf("failed to reload document %s status before availability stamp: %v", s.taskCtx.Doc.ID, err))
		}
	}
	applyDocumentAvailability(chunks, docStatus)

	previous, err := s.loadDocumentIndexState(ctx)
	if err != nil {
		return nil, err
	}
	indexChunks := append(chunks, parentChunks...)
	indexdoc.StampDatasetPagerank(indexChunks, s.taskCtx.KB.Pagerank)
	indexWriteStart := time.Now()
	finishIndexWrite := agentruntime.TrackIO(ctx, "Indexer", "Write chunks", fmt.Sprintf("count=%d", len(indexChunks)))
	submitted, indexWriteErr := s.indexWriter.Write(ctx, indexChunks)
	finishIndexWrite()
	reportIndexStep(ctx, indexWriteStart, fmt.Sprintf("Write chunks | count=%d", len(indexChunks)), indexWriteErr)
	if indexWriteErr != nil {
		var baselineErr *parseBaselineError
		if errors.As(indexWriteErr, &baselineErr) {
			// Keep these indexed rows rather than compensating by deleting them;
			// the run ends failed (or cancelled upstream if ctx was cancelled).
			// Their image references are now live in the engine, so the upload
			// journal must not settle as unpublished.
			component.ImageUploadRunFromContext(ctx).DeferSettlement()
			common.Warn("Ingestion: chunks were indexed but their parse baseline could not be recorded; keeping the indexed rows for a later re-parse",
				zap.String("document_id", s.taskCtx.Doc.ID),
				zap.String("dataset_id", s.taskCtx.Doc.KbID),
				zap.Error(indexWriteErr))
			return nil, fmt.Errorf("write chunks: %w", indexWriteErr)
		}
		if cleanupErr := s.compensateFailedIndexWrite(ctx, indexChunks[:submitted], previous.ids); cleanupErr != nil {
			component.ImageUploadRunFromContext(ctx).DeferSettlement()
			return nil, fmt.Errorf("write chunks: %w; compensate partial index write: %v", indexWriteErr, cleanupErr)
		}
		return nil, fmt.Errorf("write chunks: %w", indexWriteErr)
	}
	component.ImageUploadRunFromContext(ctx).MarkPublished(indexChunks)
	if err := s.reconcileDocumentCompiledProducts(ctx, previous.compiledIDs, chunks); err != nil {
		return nil, err
	}
	// The per-document wiki page rows are the input the dataset-level merge and
	// the graph projection read, and they ride the document axis (doc_id = the
	// document). Recording them here is what makes a restore able to put the
	// pages back: without a row at the anchor the replay cannot tell a page the
	// version had from one written after it. Best effort like the chunk history
	// writes - the pages are already in the engine.
	if err := s.recordDocumentWikiStagingVersions(ctx, chunks); err != nil {
		common.Warn(fmt.Sprintf("failed to record the document wiki rows of %s: %v", s.taskCtx.Doc.ID, err))
	}
	activeStates, err := decodeWikiActiveStates(rawWikiStates)
	if err != nil {
		return nil, err
	}
	if err := putWikiActiveStates(ctx, s.deps.Engine, activeStates); err != nil {
		return nil, fmt.Errorf("persist Wiki active MAP state: %w", err)
	}
	// The active MAP state is the one compile input neither replay can produce:
	// its engine row is overwritten in place by the next compile, so the version
	// keeps its own copy. Best effort like the history writes above - the pages
	// are already in the engine, and a missing pointer only costs the next
	// compile a plan rebuild.
	if err := knowledge_compile.RecordWikiActiveVersions(ctx, s.deps.DB, s.historyAnchor.Version(), activeStates); err != nil {
		common.Warn(fmt.Sprintf("failed to record the wiki active state of %s: %v", s.taskCtx.Doc.ID, err))
	}

	// All chunks are now persisted. Defer the dataset-level post-processing
	// notification until the enclosing ingestion task reaches COMPLETED. The
	// index writes intentionally do not wait for refresh, so publishing here lets
	// the consumer race the final task bookkeeping and read an incomplete view of
	// the document's products.
	eventVariants := mergeCompiledVariants(previous.variants, compiledVariants(chunks))
	eventTaskTypes := mergeTaskTypes(previous.taskTypes, compiledTaskTypes(chunks))

	// Compilation products are derived artifacts and must not inflate the
	// document's source chunk counter shown by the document list API.
	sourceIDs := originalChunkIDs(chunks)

	builtInMetadata, autoMetaEnabled := builtInMetadataFromParserConfig(
		s.taskCtx.Doc.ParserConfig,
	)

	// Persist is now fully durable: every failure-capable step above
	// (index write, compiled-product reconcile, Wiki active-MAP state) has
	// succeeded. Only now drop the run-scoped cache entries this task produced,
	// so a failure in any of those steps leaves chunk results and parser media
	// intact for retry.
	//
	// The dataset version this run represents is recorded by the caller once the
	// counters are applied — see docStateUpdater.apply — because the version's
	// counters come from the dataset row.
	s.purgeRunState(ctx)

	return &PipelineResult{
		DocID:                 s.taskCtx.Doc.ID,
		KbID:                  s.taskCtx.Doc.KbID,
		TenantID:              s.taskCtx.Tenant.ID,
		Metadata:              metadata,
		ManagedMetadataKeys:   managedMetadataKeys,
		ChunkCount:            len(sourceIDs),
		OriginalChunkIDs:      sourceIDs,
		WrittenChunkIDs:       writtenChunkIDs(indexChunks),
		DatasetVersion:        s.historyAnchor.Version(),
		TokenConsumption:      embeddingTokenConsumption + s.indexWriter.embeddings.RecoveryTokens(),
		Duration:              s.terminalDuration(start),
		DocName:               docNameValue(s.taskCtx.Doc.Name),
		BuiltInMetadataConfig: builtInMetadata,
		AutoMetadataEnabled:   autoMetaEnabled,
		CompiledVariants:      eventVariants,
		CompiledTaskTypes:     eventTaskTypes,
	}, nil
}

func (s *PipelineExecutor) purgeRunState(ctx context.Context) {
	if s == nil || s.taskCtx == nil || s.purgeTaskState == nil {
		return
	}
	taskID := ""
	if s.taskCtx.IngestionTask != nil {
		taskID = s.taskCtx.IngestionTask.ID
	}
	if taskID == "" {
		taskID = s.previewTaskID()
	}
	if taskID == "" {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runStateCleanupTimeout)
	defer cancel()
	if err := s.purgeTaskState(cleanupCtx, taskID); err != nil {
		common.Warn("failed to purge task run state",
			zap.String("task_id", taskID),
			zap.Error(err),
		)
	}
}

func reportIndexStep(ctx context.Context, started time.Time, message string, err error) {
	message += " elapsed=" + time.Since(started).Round(time.Millisecond).String()
	if err != nil {
		message += " error=" + kccommon.CompactError(err)
	}
	agentruntime.ReportIOProgress(ctx, "Indexer", message)
}

func (s *PipelineExecutor) compensateFailedIndexWrite(ctx context.Context, chunks []map[string]any, existing map[string]struct{}) error {
	if s.deleteChunksFunc == nil || len(chunks) == 0 {
		return nil
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	started := time.Now()
	// Intermediate batches skip refresh. Make their rows visible to both
	// delete-by-query and the image owner check before compensating.
	if s.deps != nil {
		if err := chunkversion.RefreshImageOwners(cleanupCtx, s.deps.Engine, s.indexWriter.baseName); err != nil {
			return err
		}
	}
	// A reparse can upsert rows that were already live before this run.
	// Only new IDs may be deleted or marked as removed in chunk history.
	ids := slices.DeleteFunc(writtenChunkIDs(chunks), func(id string) bool {
		_, existed := existing[id]
		return existed
	})
	if len(ids) == 0 {
		return nil
	}
	finish := agentruntime.TrackIO(ctx, "Indexer", "Delete partial write", fmt.Sprintf("count=%d", len(ids)))
	_, err := s.deleteChunksFunc(
		cleanupCtx,
		map[string]any{"id": ids, "kb_id": s.taskCtx.Doc.KbID, "doc_id": s.taskCtx.Doc.ID},
		s.indexWriter.baseName,
		s.taskCtx.Doc.KbID,
	)
	finish()
	reportIndexStep(ctx, started, fmt.Sprintf("Delete partial write | count=%d", len(ids)), err)
	if err != nil {
		return err
	}
	// The rows are gone, so the chunk history has to say so. The batches before
	// the failing one already recorded their parse baseline (recordParseBaseline
	// runs per batch), and a baseline left "open" makes a content restore bring
	// those rows back into a document whose parse never completed. Tombstones are
	// what a re-parse records for the chunks it dropped, and a later successful
	// parse revives them (AppendParseBaseline writes one past a tombstone).
	//
	// The tombstones carry the number the run already reserved for its baselines:
	// a run that fails must not take a version of its own, and the removal does
	// not need one — AppendTombstones writes one past the latest row of each
	// chunk, so the chunk history already orders the removal after the baseline
	// it cancels, and carving out a fresh dataset number only pushes the
	// dataset's counter past a version nothing describes.
	//
	// A run that failed before its first batch had nothing to anchor and reserved
	// no number: there is no baseline to cancel, so nothing is written.
	if s.deps != nil && s.deps.DB != nil {
		if datasetVersion := s.historyAnchor.Version(); datasetVersion > 0 {
			// A fresh budget: the delete above may have spent most of cleanupCtx, and
			// a cancelled write would leave exactly the stale baseline this is meant
			// to clear.
			historyCtx, historyCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer historyCancel()
			// No actor: the chunks are cancelled by a failed index write, not by a
			// user's removal.
			if err := chunkversion.AppendTombstones(
				historyCtx, s.deps.DB, s.taskCtx.Doc.KbID, s.taskCtx.Doc.ID, datasetVersion, ids, ""); err != nil {
				common.Warn("Ingestion: failed to record the chunks a failed index write cancelled",
					zap.String("dataset_id", s.taskCtx.Doc.KbID),
					zap.String("document_id", s.taskCtx.Doc.ID),
					zap.Int64("dataset_version", datasetVersion),
					zap.Error(err))
			}
		}
	}
	return nil
}

// terminalDuration measures the run from the document's process_begin_at —
// the anchor PrepareValidatedRun stamped before the run and the one every
// mid-run progress-sink duration write uses — so the terminal value applied
// to document.process_duration and the value recorded in the pipeline
// operation log are the same number. Runs whose document carries no begin
// time fall back to the executor start.
func (s *PipelineExecutor) terminalDuration(start time.Time) float64 {
	if begin := s.taskCtx.Doc.ProcessBeginAt; begin != nil {
		duration := time.Since(*begin).Seconds()
		if duration < 0 {
			duration = 0
		}
		return duration
	}
	return time.Since(start).Seconds()
}

// builtInMetadataFromParserConfig extracts the built-in metadata config
// (update_time / file_name) and whether auto-metadata is enabled from the
// component-scoped Extractor node's modular metadata config. Legacy flat
// fields are intentionally not supported.
//
// The config lookup and the field-list normalisation live in common (see
// ExtractorMetadataConfig / MetadataRawFieldList) so the ingestion pipeline and the agentic
// metadata catalog read the very same shape.
func builtInMetadataFromParserConfig(parserConfig entity.JSONMap) ([]any, bool) {
	metaObj, ok := common.ExtractorMetadataConfig(parserConfig)
	if !ok {
		return nil, false
	}
	return common.MetadataRawFieldList(metaObj["built_in_metadata"]), common.ParserConfigBool(metaObj["enabled"])
}

// collectManagedMetadataKeys gathers the deduplicated managed metadata keys
// declared by pipeline components (such as Extractor in Resume mode) before
// ProcessChunksForPipeline strips the internal bookkeeping key.
func collectManagedMetadataKeys(chunks []map[string]any) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" {
			return
		}
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	for _, ck := range chunks {
		raw, ok := ck["_managed_metadata_keys"]
		if !ok || raw == nil {
			continue
		}
		switch list := raw.(type) {
		case []string:
			for _, k := range list {
				add(k)
			}
		case []any:
			for _, item := range list {
				if k, ok := item.(string); ok {
					add(k)
				}
			}
		}
	}
	return out
}

func docNameValue(name *string) string {
	if name == nil {
		return ""
	}
	return *name
}

// countOriginalChunkIDs counts source chunks for previews without indexing.
func countOriginalChunkIDs(chunks []map[string]any) int {
	return len(originalChunkIDs(chunks))
}

// originalChunkIDs lists unique source IDs in first-seen order. Identical
// chunks are upserts in the index and contribute only once to the count.
func originalChunkIDs(chunks []map[string]any) []string {
	ids := make([]string, 0, len(chunks))
	seen := make(map[string]struct{}, len(chunks))
	for _, ck := range chunks {
		if _, compiled := ck["compile_kwd"]; compiled {
			continue
		}
		id, _ := ck["id"].(string)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

// writtenChunkIDs lists every engine row id a run wrote in first-seen order:
// source chunks, the parent rows materialised from them, and the knowledge
// compiler's products. The document-state finalizer tombstones the difference
// between this set and the document's open history, so it has to be the
// complete written set — the source-only set of originalChunkIDs would mark
// the parent and compiled rows the same run wrote as deleted.
func writtenChunkIDs(rows []map[string]any) []string {
	ids := make([]string, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		id, _ := row["id"].(string)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

// markCompiledProductsHidden stages wiki per-document page rows as
// available_int=0. Only the wiki variant is hidden: its per-document page rows
// are intermediate state for the consumer's merged pages (available_int=1) and
// every wiki read path selects merged rows only.
//
// Tree / structure (page_index) / mindmap rows are the FINAL per-document
// products — writes them visible at compile time
// (_struct_to_doc_storage_doc sets no available_int, index default 1) and its
// claim recall / hybrid retrieval filter on available_int=1, so they stay
// searchable here too. Merged dataset-level products are written by the
// consumer, never here, so they are never double-marked.
func markCompiledProductsHidden(chunks []map[string]any) {
	for _, ck := range chunks {
		kwd := asCompiledKwd(ck)
		if kwd == "" {
			continue
		}
		if v, err := knowledge_compile.KwdToVariant(kwd); err == nil && v == kccommon.VariantWiki {
			ck["available_int"] = 0
		}
	}
}

// recordDocumentWikiStagingVersions puts the per-document wiki page rows a run
// wrote on the document's history axis, stamped with the dataset version the run
// belongs to.
//
// Those rows are the input the dataset-level merge and the graph projection read,
// and they carry the document's doc_id: they ride the chunk axis without being
// chunks. Without a row at the anchor a restore can only fall back to the row's
// create stamp, which cannot tell a page the version had from one written after it.
//
// Pages and sections are both recorded. A section is planned by the model and
// carries prose of its own, so it cannot be rebuilt from the page's text once the
// document is gone: without a snapshot of its own a restore would put the page back
// with nothing under it until the document is compiled again. Tree and mindmap rows
// stay out - they have their own per-document strategy and are not replayed here.
func (s *PipelineExecutor) recordDocumentWikiStagingVersions(ctx context.Context, chunks []map[string]any) error {
	if s.deps.DB == nil || s.taskCtx.KB.ID == "" || s.taskCtx.Doc.ID == "" {
		return nil
	}
	kb := &s.taskCtx.KB
	// Filter before reserving so runs without wiki rows do not consume a number.
	rows := make([]map[string]any, 0)
	for _, chunk := range chunks {
		if enginetypes.IsWikiStagingRow(chunk) {
			rows = append(rows, chunk)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	// The rows belong to the version this run reserved, not to whatever the head
	// is: the run's version row is written after the whole document is indexed, and
	// recording them under the head would put them one version too early.
	version := s.historyAnchor.number(ctx, s.deps.DB, kb.ID)
	if version <= 0 {
		return nil
	}
	language := ""
	if kb.Language != nil {
		language = *kb.Language
	}
	return chunkversion.AppendWikiStagingVersions(ctx, s.deps.DB, kb.ID, version,
		chunkversion.SnapshotMeta{EmbeddingID: kb.EmbdID, Language: language}, rows)
}

type documentIndexState struct {
	ids         map[string]struct{}
	compiledIDs []string
	variants    []string
	taskTypes   []string
}

// Snapshot all existing IDs, including hidden parents and Wiki products, in
// the same scan that identifies compiled products to reconcile on success.
func (s *PipelineExecutor) loadDocumentIndexState(ctx context.Context) (documentIndexState, error) {
	var state documentIndexState
	if s == nil || s.taskCtx == nil || s.deps == nil || s.deps.Engine == nil {
		return state, nil
	}
	// An interrupted run may have submitted batches without refreshing. Missing
	// those IDs here would let compensation delete them as new rows.
	if err := chunkversion.RefreshImageOwners(ctx, s.deps.Engine, s.indexWriter.baseName); err != nil {
		return state, fmt.Errorf("refresh before document index scan: %w", err)
	}
	state.ids = make(map[string]struct{})
	started := time.Now()
	finish := agentruntime.TrackIO(ctx, "Indexer", "Search existing document rows", "")
	err := engine.WalkRows(ctx, s.deps.Engine, &enginetypes.SearchRequest{
		IndexNames:         []string{s.indexWriter.baseName},
		KbIDs:              []string{s.taskCtx.Doc.KbID},
		SelectFields:       []string{"id", "compile_kwd", "compilation_template_kind_kwd", "type_kwd"},
		IncludeUnavailable: true,
		Filter:             map[string]any{"doc_id": []string{s.taskCtx.Doc.ID}},
	}, func(rows []map[string]any) error {
		var products []map[string]any
		for _, row := range rows {
			id := common.FirstEngineString(row["id"])
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("missing chunk ID in document index state")
			}
			state.ids[id] = struct{}{}
			if strings.TrimSpace(asCompiledKwd(row)) == "" || enginetypes.IsNavigationRow(row) {
				continue
			}
			products = append(products, row)
			state.compiledIDs = append(state.compiledIDs, id)
		}
		if len(products) > 0 {
			state.variants = mergeCompiledVariants(state.variants, compiledVariants(products))
			state.taskTypes = mergeTaskTypes(state.taskTypes, compiledTaskTypes(products))
		}
		return nil
	})
	finish()
	reportIndexStep(ctx, started, fmt.Sprintf("Search existing document rows | hits=%d", len(state.ids)), err)
	if err != nil {
		return state, fmt.Errorf("load document index state: %w", err)
	}
	return state, nil
}

// reconcileDocumentCompiledProducts advances the document-level compiler
// generation only after the new pipeline output has been persisted. Reparse
// preparation keeps the previous compiled rows so a failed run does not erase
// the last usable document Wiki; this method removes rows absent from the new
// successful generation immediately before the dataset completion event.
func (s *PipelineExecutor) reconcileDocumentCompiledProducts(ctx context.Context, oldIDs []string, chunks []map[string]any) error {
	if s == nil || s.taskCtx == nil || s.deps == nil || s.deps.Engine == nil {
		return nil
	}
	docEngine := s.deps.Engine
	newIDs := make(map[string]struct{})
	for _, chunk := range chunks {
		if strings.TrimSpace(asCompiledKwd(chunk)) == "" {
			continue
		}
		if id := strings.TrimSpace(anyString(chunk["id"])); id != "" {
			newIDs[id] = struct{}{}
		}
	}
	staleIDs := make([]string, 0, len(oldIDs))
	for _, id := range oldIDs {
		if _, keep := newIDs[id]; !keep {
			staleIDs = append(staleIDs, id)
		}
	}
	const pageSize = 1000
	indexName := fmt.Sprintf("ragflow_%s", s.taskCtx.Tenant.ID)
	for start := 0; start < len(staleIDs); start += pageSize {
		end := min(start+pageSize, len(staleIDs))
		started := time.Now()
		finish := agentruntime.TrackIO(ctx, "Indexer", "Delete stale products", fmt.Sprintf("batch=%d/%d count=%d", start/pageSize+1, (len(staleIDs)+pageSize-1)/pageSize, end-start))
		_, deleteErr := docEngine.DeleteChunks(ctx, map[string]any{
			"id":    staleIDs[start:end],
			"kb_id": s.taskCtx.Doc.KbID,
		}, indexName, s.taskCtx.Doc.KbID)
		finish()
		message := fmt.Sprintf("Delete stale products | count=%d elapsed=%s", end-start, time.Since(started).Round(time.Millisecond))
		if deleteErr != nil {
			message += " error=" + kccommon.CompactError(deleteErr)
		}
		agentruntime.ReportIOProgress(ctx, "Indexer", message)
		if deleteErr != nil {
			return fmt.Errorf("delete stale document compiler products: %w", deleteErr)
		}
		// The removal belongs on the timeline at the version this parse writes:
		// recorded under the new anchor, it is invisible to a restore of an older
		// version (which still held these rows) and visible to a restore of this
		// one. Without it the previous baseline would keep describing products the
		// parse just dropped, and a restore would resurrect them.
		if version := s.historyAnchor.Version(); version > 0 {
			if err := chunkversion.AppendTombstones(ctx, s.deps.DB, s.taskCtx.Doc.KbID, s.taskCtx.Doc.ID, version, staleIDs[start:end], ""); err != nil {
				common.Warn("Ingestion: failed to record the stale compiled rows a parse dropped",
					zap.String("dataset_id", s.taskCtx.Doc.KbID),
					zap.String("document_id", s.taskCtx.Doc.ID),
					zap.Int64("dataset_version", version),
					zap.Error(err))
			}
		}
	}
	return nil
}

// applyDocumentAvailability stamps every chunk — ordinary source chunks and
// compiled products alike — with available_int=0 when Document.status is "0"
// (disabled). Disabling before any chunks exist only updates MySQL; without
// this, later parsing would still write searchable available_int=1 rows.
// Wiki staging rows are already available_int=0 from markCompiledProductsHidden,
// so the stamp is a no-op for them; tree / structure rows become hidden
// together with their document, matching doc_id-scoped availability
// toggle.
func applyDocumentAvailability(chunks []map[string]any, status *string) {
	if status == nil || *status != "0" {
		return
	}
	for _, ck := range chunks {
		ck["available_int"] = 0
	}
}

// compiledVariants returns the sorted, de-duplicated execution variants needed
// to route document completion to the dataset consumer.
func compiledVariants(chunks []map[string]any) []string {
	seen := map[string]struct{}{}
	for _, ck := range chunks {
		if _, ok := ck["compile_kwd"]; !ok || enginetypes.IsNavigationRow(ck) {
			continue
		}
		var v kccommon.Variant
		if kind := enginetypes.CompilationKind(ck); kind != "" {
			mapped, err := kccommon.KindToVariant(kind)
			if err != nil {
				continue // unknown template kind (O2a): skip, do not mis-route
			}
			v = mapped
		} else {
			// Fallback on compile_kwd via the shared knowledge_compile mapping
			// (which folds the inferred structure kinds list/set/hypergraph into
			// VariantStructure before the KindToVariant whitelist lookup).
			mapped, err := knowledge_compile.KwdToVariant(asCompiledKwd(ck))
			if err != nil {
				continue
			}
			v = mapped
		}
		if _, dup := seen[string(v)]; dup {
			continue
		}
		seen[string(v)] = struct{}{}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// compiledTaskTypes returns the sorted, de-duplicated frontend categories of
// the compiled products in chunks. The raw template kind is preferred because
// several kinds intentionally share the structure execution variant.
func compiledTaskTypes(chunks []map[string]any) []string {
	seen := map[string]struct{}{}
	for _, ck := range chunks {
		if _, ok := ck["compile_kwd"]; !ok || enginetypes.IsNavigationRow(ck) {
			continue
		}
		taskType := ""
		if kind := enginetypes.CompilationKind(ck); kind != "" {
			if mapped, err := kccommon.KindToTaskType(kind); err == nil {
				taskType = mapped
			}
		}
		if taskType == "" {
			if mapped, err := knowledge_compile.KwdToVariant(asCompiledKwd(ck)); err == nil {
				taskType = kccommon.VariantToTaskType(mapped)
			}
		}
		if taskType != "" {
			seen[taskType] = struct{}{}
		}
	}
	return sortedTaskTypes(seen)
}

func mergeTaskTypes(groups ...[]string) []string {
	seen := map[string]struct{}{}
	for _, group := range groups {
		for _, taskType := range group {
			if taskType = strings.TrimSpace(taskType); taskType != "" {
				seen[taskType] = struct{}{}
			}
		}
	}
	return sortedTaskTypes(seen)
}

func sortedTaskTypes(seen map[string]struct{}) []string {
	if len(seen) == 0 {
		return []string{}
	}
	return slices.Sorted(maps.Keys(seen))
}

// mergeCompiledVariants returns the union of the previous and current
// document-level compiler variants. A reparse that removes a compiler template
// still needs to notify the dataset consumer so it can retract stale merged
// products; a document that never had compiler products produces an empty set
// and does not wake the dataset consumer at all.
func mergeCompiledVariants(previous, current []string) []string {
	seen := make(map[string]struct{}, len(previous)+len(current))
	for _, variants := range [][]string{previous, current} {
		for _, variant := range variants {
			variant = strings.TrimSpace(variant)
			if variant != "" {
				seen[variant] = struct{}{}
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	merged := make([]string, 0, len(seen))
	for variant := range seen {
		merged = append(merged, variant)
	}
	sort.Strings(merged)
	return merged
}

// asCompiledKwd extracts the compile_kwd keyword value from a chunk map,
// tolerating both a bare string and a list-wrapped keyword column from the
// engine. It returns "" when absent.
func asCompiledKwd(c map[string]any) string {
	switch v := c["compile_kwd"].(type) {
	case string:
		return v
	case []string:
		if len(v) > 0 {
			return v[0]
		}
	case []any:
		if len(v) > 0 {
			if s, ok := v[0].(string); ok {
				return s
			}
		}
	}
	return ""
}

const wikiActiveStatesKey = "wiki_active_map_states"

func decodeWikiActiveStates(raw any) ([]kccommon.WikiMapActiveState, error) {
	if raw == nil {
		return nil, nil
	}
	appendState := func(states []kccommon.WikiMapActiveState, value map[string]any) ([]kccommon.WikiMapActiveState, error) {
		state := kccommon.WikiMapActiveState{
			Key:        strings.TrimSpace(anyString(value["key"])),
			TenantID:   strings.TrimSpace(anyString(value["tenant_id"])),
			DatasetID:  strings.TrimSpace(anyString(value["dataset_id"])),
			DocumentID: strings.TrimSpace(anyString(value["document_id"])),
		}
		switch payload := value["payload"].(type) {
		case string:
			state.Payload = []byte(payload)
		case []byte:
			state.Payload = append([]byte(nil), payload...)
		default:
			return nil, fmt.Errorf("decode Wiki active MAP state: unsupported payload type %T", value["payload"])
		}
		if state.Key == "" || state.TenantID == "" || state.DatasetID == "" || state.DocumentID == "" {
			return nil, fmt.Errorf("decode Wiki active MAP state: incomplete scope")
		}
		return append(states, state), nil
	}

	switch values := raw.(type) {
	case []kccommon.WikiMapActiveState:
		return append([]kccommon.WikiMapActiveState(nil), values...), nil
	case []map[string]any:
		states := make([]kccommon.WikiMapActiveState, 0, len(values))
		for _, value := range values {
			var err error
			states, err = appendState(states, value)
			if err != nil {
				return nil, err
			}
		}
		return states, nil
	case []any:
		states := make([]kccommon.WikiMapActiveState, 0, len(values))
		for _, item := range values {
			value, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("decode Wiki active MAP state: unsupported item type %T", item)
			}
			var err error
			states, err = appendState(states, value)
			if err != nil {
				return nil, err
			}
		}
		return states, nil
	default:
		return nil, fmt.Errorf("decode Wiki active MAP states: unsupported type %T", raw)
	}
}

// PipelineLogInput contains the identifiers and optional snapshots needed to
// persist a pipeline operation log without constructing a PipelineExecutor.
type PipelineLogInput struct {
	TenantID   string
	KbID       string
	DocumentID string
	PipelineID string
	DSL        string
	Status     string
	Document   entity.Document
	// PipelineLogID is the id of the pipeline_operation_log row this run owns
	// (ingestion_task.pipeline_log_id). The public writer requires it and updates
	// exactly that row, never creating a second one — so a superseded run whose
	// row was deleted cannot adopt the replacement run's row.
	PipelineLogID           string
	PipelineVersionID       string
	PipelineBindingResolved bool
	// TerminalDuration, when set, is this run's final duration in seconds,
	// measured from the document's process_begin_at. updateOpenLogRow records
	// it instead of the reloaded document's last mid-run value, so
	// pipeline_operation_log and document.process_duration hold one number.
	// Writers without it (failure/cancel, or a run that produced no chunks)
	// copy the document's stored value — still the last thing any writer put
	// there, so the tables stay aligned on those paths too.
	TerminalDuration *float64
}

// ErrMissingRunIdentity reports an attempt to persist an ingestion terminal
// outcome without the run row that owns it.
var ErrMissingRunIdentity = errors.New("pipeline log id is required")

// ErrPipelineVersionMissing identifies an unavailable canvas version.
var ErrPipelineVersionMissing = service.ErrPipelineVersionMissing

// RecordPipelineLog persists a pipeline operation log without requiring
// executor setup. Callers should pass the status in Status.
//
// When the run created a queued row (CREATED/SCHEDULED), the terminal write
// advances that same row so the dataset detail page shows one entry per run.
// A missing run identity is rejected before any database lookup or fallback.
func RecordPipelineLog(ctx context.Context, db *gorm.DB, input PipelineLogInput) error {
	if strings.TrimSpace(input.PipelineLogID) == "" {
		return ErrMissingRunIdentity
	}
	return recordPipelineLog(ctx, db, input)
}

func recordPipelineLog(
	ctx context.Context,
	db *gorm.DB,
	input PipelineLogInput,
) error {
	if strings.TrimSpace(input.PipelineLogID) == "" {
		return ErrMissingRunIdentity
	}
	if db == nil {
		return errors.New("pipeline log database is required")
	}

	// The task context contains the document snapshot loaded when the task
	// started. Reload it here so the operation log reflects the final progress
	// state written by the progress sink, matching the operation-log
	// creation path.
	doc := input.Document
	if doc.ID == "" {
		doc.ID = input.DocumentID
		doc.KbID = input.KbID
	}
	if db != nil {
		if persisted, err := dao.NewDocumentDAO().GetByID(ctx, db, input.DocumentID); err == nil && persisted != nil {
			doc = *persisted
		} else if err != nil {
			common.Warn(fmt.Sprintf("failed to reload document %s for pipeline log: %v", input.DocumentID, err))
		}
	}
	if input.KbID == "" {
		input.KbID = doc.KbID
	}
	if input.TenantID == "" && db != nil && input.KbID != "" {
		if kb, err := dao.NewKnowledgebaseDAO().GetByID(ctx, db, input.KbID); err == nil && kb != nil {
			input.TenantID = kb.TenantID
		} else if err != nil {
			return fmt.Errorf("load knowledgebase %s for pipeline log: %w", input.KbID, err)
		}
	}

	// Pipeline identity for the log row. A document without a user pipeline
	// selection runs on a builtin registry pipeline: its canvasID is the
	// parser_id, not a canvas row, so the log is titled with the document's
	// parser_id, reuses the document thumbnail as avatar, and leaves
	// pipeline_id empty. The canvas lookup must not depend on the DSL: terminal
	// failure/cancel logs are recorded without a DSL, and their pipeline title
	// and avatar must still resolve from the canvas row (mirrors the
	// operation-log creation path).
	pipelineTitle := doc.ParserID
	pipelineAvatar := doc.Thumbnail
	if input.PipelineID != "" {
		if canvas, err := dao.NewUserCanvasDAO().GetByID(ctx, db, input.PipelineID); err == nil && canvas != nil {
			if canvas.Title != nil {
				pipelineTitle = *canvas.Title
			}
			pipelineAvatar = canvas.Avatar
		} else if err != nil && !errors.Is(err, dao.ErrUserCanvasNotFound) {
			common.Warn(fmt.Sprintf("failed to reload pipeline %s for operation log: %v", input.PipelineID, err))
		}
	}

	if err := updateOpenLogRow(ctx, db, input, pipelineTitle, pipelineAvatar, doc); err != nil {
		return fmt.Errorf("advance pipeline log for document %s: %w", input.DocumentID, err)
	}
	return nil
}

// updateOpenLogRow advances the row this run already owns to its terminal
// state, filling in the DSL, the pipeline identity, and the final progress
// snapshot.
//
// operationStatus / pipelineID / dslMap are derived from input here so the
// caller no longer passes the same data it already put into PipelineLogInput.
// The row is targeted by PipelineLogID, so a superseded run whose row was
// deleted with the task can never reach into the replacement run's row.
// RowsAffected is not used to decide whether to create: once a target row is
// known, the write is final — a lost CAS means another writer already finalized
// this run or the row was dropped with a superseded run, and neither may
// produce a second entry.
func updateOpenLogRow(ctx context.Context, db *gorm.DB, input PipelineLogInput, pipelineTitle string, pipelineAvatar *string, doc entity.Document) error {
	targetID := input.PipelineLogID

	operationStatus := input.Status
	statusValue := "1"
	if doc.Status != nil && *doc.Status != "" {
		statusValue = *doc.Status
	}

	var pipelineID *string
	if input.PipelineID != "" {
		pipelineID = &input.PipelineID
	}

	var dslMap entity.JSONMap
	if strings.TrimSpace(input.DSL) == "" {
		dslMap = entity.JSONMap{}
	} else if err := json.Unmarshal([]byte(input.DSL), &dslMap); err != nil {
		dslMap = entity.JSONMap{"raw": input.DSL}
	}

	updates := map[string]interface{}{
		"operation_status": operationStatus,
		"status":           statusValue,
		"dsl":              dslMap,
		"pipeline_title":   pipelineTitle,
		"avatar":           pipelineAvatar,
		"progress":         doc.Progress,
		"process_duration": doc.ProcessDuration,
		"parser_id":        doc.ParserID,
		"source_from":      strings.SplitN(doc.SourceType, "/", 2)[0],
		"document_suffix":  doc.Suffix,
		"document_type":    doc.Type,
	}
	if doc.Name != nil {
		updates["document_name"] = *doc.Name
	}
	if input.PipelineBindingResolved {
		var versionValue interface{}
		if pipelineID != nil && input.PipelineVersionID != "" {
			versionValue = input.PipelineVersionID
		}
		updates["pipeline_id"] = pipelineID
		updates["pipeline_version_id"] = versionValue
	}
	if input.TerminalDuration != nil {
		updates["process_duration"] = *input.TerminalDuration
	}
	// The open row was created with a timestamp. Keep it when the reloaded
	// document carries none (a run that never reached the progress sink), so
	// the queued entry does not lose its start time.
	if doc.ProcessBeginAt != nil {
		updates["process_begin_at"] = doc.ProcessBeginAt
	}
	result := db.WithContext(ctx).Model(&entity.PipelineOperationLog{}).
		Where("id = ? AND operation_status IN ?", targetID, dao.OpenPipelineOperationStatuses()).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	// No second entry is created for a known target, so a row that is gone or
	// already finalized means this run's outcome is not recorded anywhere. That
	// is the intended outcome for a run whose row was dropped with a superseded
	// task; log it so the missing entry is not silent.
	if result.RowsAffected == 0 {
		common.Warn(fmt.Sprintf("pipeline log %s for document %s is gone or already terminal; %s entry dropped", targetID, input.DocumentID, operationStatus))
	}
	return nil
}

func (s *PipelineExecutor) recordPipelineLog(ctx context.Context, db *gorm.DB, docID, dsl, status string, terminalDuration *float64) {
	pipelineID := ""
	if s.taskCtx.PipelineID != "" {
		pipelineID = s.canvasID
	}
	pipelineLogID := ""
	if s.taskCtx.IngestionTask != nil && s.taskCtx.IngestionTask.PipelineLogID != nil {
		pipelineLogID = *s.taskCtx.IngestionTask.PipelineLogID
	}
	if err := recordPipelineLog(ctx, db, PipelineLogInput{
		TenantID:                s.Tenant().ID,
		KbID:                    s.KB().ID,
		DocumentID:              docID,
		PipelineID:              pipelineID,
		DSL:                     dsl,
		Status:                  status,
		Document:                s.taskCtx.Doc,
		PipelineLogID:           pipelineLogID,
		PipelineVersionID:       s.resolvedVersionID,
		PipelineBindingResolved: true,
		TerminalDuration:        terminalDuration,
	}); err != nil {
		common.Warn(fmt.Sprintf("failed to record pipeline log: %v", err))
	}
}

func (s *PipelineExecutor) persistResolvedPipeline(ctx context.Context) {
	task := s.taskCtx.IngestionTask
	if task == nil || task.PipelineLogID == nil || *task.PipelineLogID == "" || s.deps == nil || s.deps.DB == nil {
		return
	}
	pipelineID := ""
	if s.taskCtx.PipelineID != "" {
		pipelineID = s.canvasID
	}
	if err := dao.NewPipelineOperationLogDAO().SetResolvedPipeline(ctx, s.deps.DB, *task.PipelineLogID, pipelineID, s.resolvedVersionID); err != nil {
		common.Warn(fmt.Sprintf("persist pipeline %s version %s for run %s: %v", pipelineID, s.resolvedVersionID, *task.PipelineLogID, err))
	}
}

func (s *PipelineExecutor) loadDSLFromCanvas(ctx context.Context, canvasID string) (string, string, error) {
	if s == nil || s.taskCtx == nil {
		return "", "", fmt.Errorf("pipeline executor: nil task context")
	}
	if canvasID == "" {
		return "", "", fmt.Errorf("pipeline executor: empty canvas id")
	}
	s.resolvedVersionID = ""
	canvas, err := dao.NewUserCanvasDAO().GetByID(ctx, s.deps.DB, canvasID)
	if err != nil {
		return "", "", fmt.Errorf("load canvas %s: %w", canvasID, err)
	}

	canvasTitle := ""
	if canvas.Title != nil {
		canvasTitle = *canvas.Title
	}
	common.Info(fmt.Sprintf("load canvas %s, name %s", canvasID, canvasTitle))

	if canvas.CanvasCategory == "dataflow_canvas" {
		// Dataflow canvases are versioned. An explicit pin resolves that exact
		// version; an empty pin resolves the latest published version. A missing
		// or mis-owned version returns ErrPipelineVersionMissing so the parse
		// task fails and the file enters an unparseable Missing state.
		raw, resolvedVersionID, verr := service.LoadCanvasVersionDSL(ctx, s.deps.DB, canvasID, s.taskCtx.PipelineVersionID)
		if verr != nil {
			return "", "", verr
		}
		s.resolvedVersionID = resolvedVersionID
		return string(raw), canvasID, nil
	}

	// Agent / non-versioned canvases: read the live draft column (out of scope
	// for multi-version; mirrors the agent read path in the service layer).
	raw, err := json.Marshal(canvas.DSL)
	if err != nil {
		return "", "", fmt.Errorf("marshal canvas dsl %s: %w", canvasID, err)
	}
	return string(raw), canvasID, nil
}

// warnUnknownComponentParams logs a warning for any component id in the
// parserConfig whose id is absent from the pipeline DSL. The runtime merge
// (component params -> override_params) silently drops such entries, so we
// surface them here for operability. API-side validation
// already rejects unknown ids on write; this is purely a defensive guard
// for legacy/stale rows.
func warnUnknownComponentParams(dsl string, parserConfig map[string]any) {
	if len(parserConfig) == 0 {
		return
	}
	// dsl arrives as the canvas ENVELOPE ({ "dsl": { "components": ... } }) in
	// production, so it must be unwrapped before ExtractAllComponentParams
	// runs (that helper expects the inner DSL). The previous direct call
	// passed the enveloped DSL, whose "components" key is nested under "dsl",
	// so it silently returned an error and made this guard a no-op.
	inner, err := pipelinepkg.UnwrapCanvasDSL([]byte(dsl))
	if err != nil {
		common.Warn(fmt.Sprintf("warnUnknownComponentParams: cannot parse DSL to validate component params: %v", err))
		return
	}
	innerJSON, err := json.Marshal(inner)
	if err != nil {
		common.Warn(fmt.Sprintf("warnUnknownComponentParams: cannot re-encode DSL: %v", err))
		return
	}
	schemas, err := pipelinepkg.ExtractAllComponentParams(innerJSON)
	if err != nil {
		common.Warn(fmt.Sprintf("warnUnknownComponentParams: cannot parse DSL to validate component params: %v", err))
		return
	}
	dslCPNs := make(map[string]struct{}, len(schemas))
	for _, s := range schemas {
		dslCPNs[s.CpnID] = struct{}{}
	}
	for cpnID := range parserConfig {
		if _, ok := dslCPNs[cpnID]; !ok {
			common.Warn(fmt.Sprintf(
				"parser_config references cpnID %q not present in the pipeline DSL; it will be ignored at runtime", cpnID))
		}
	}
}

func (s *PipelineExecutor) runPipelineWithDSL(ctx context.Context, dsl string) (map[string]any, string, error) {
	if s == nil || s.taskCtx == nil {
		return nil, dsl, fmt.Errorf("pipeline executor: nil task context")
	}

	parserConfig := map[string]interface{}(s.taskCtx.Doc.ParserConfig)
	if parserConfig == nil {
		parserConfig = map[string]interface{}{}
	}
	// Legacy parser_config rows saved by the -era frontend nest the
	// Parser's setups under a "setups" key. Lift them BEFORE the runtime
	// merges this map over the DSL-baked params (override-wins on top-level
	// key): a nested entry merged as-is would lose to the DSL's flat families
	// when NewParserComponent applies its own flattening.
	parserConfig = pipelinepkg.NormalizeParserConfigSetups(parserConfig)

	// Surface component params whose cpnID is absent from the DSL. The
	// runtime merge (override_params) silently drops such entries;
	// API-side validation already rejects unknown ids on write, so this is a
	// defensive guard for legacy/stale rows.
	warnUnknownComponentParams(dsl, parserConfig)

	pipelineID := "pipeline_" + s.taskCtx.Doc.ID
	if s.taskCtx.IngestionTask != nil && s.taskCtx.IngestionTask.ID != "" {
		pipelineID = s.taskCtx.IngestionTask.ID
	}
	runID := ""
	if s.taskCtx.IngestionTask != nil && s.taskCtx.IngestionTask.PipelineLogID != nil {
		runID = *s.taskCtx.IngestionTask.PipelineLogID
	}
	pipe, err := pipelinepkg.NewPipelineFromDSL([]byte(dsl), pipelineID,
		pipelinepkg.WithProgressSink(s.progressSink),
		pipelinepkg.WithDocumentID(s.taskCtx.Doc.ID),
		pipelinepkg.WithRunID(runID),
		pipelinepkg.WithKV(s.deps.KV))
	if err != nil {
		return nil, dsl, fmt.Errorf("compile pipeline dsl: %w", err)
	}
	if embeddingModel := knowledgeCompilerEmbeddingModelForDataset(&s.taskCtx.KB); embeddingModel != "" {
		ctx = knowledgecompiler.WithDatasetEmbeddingModel(ctx, embeddingModel)
	}
	inputs := s.pipelineInputs()
	parserConfig = s.preparePreviewInputs(dsl, inputs, parserConfig)

	// Component params from Doc.ParserConfig — including the tenant LLM id
	// injected into Extractor components above — are passed to Run as
	// override_params, keyed by cpnID with override-wins. The DSL itself is
	// compiled unchanged.
	if !s.taskCtx.IsDebug() && s.deps.KV != nil && pipe.HasTerminalTokenizer() {
		ctx, s.indexWriter.embeddings = component.WithIndexEmbeddings(ctx, s.deps.KV)
	}
	output, err := pipe.Run(ctx, inputs, parserConfig)
	if err != nil {
		return nil, dsl, err
	}

	logDSL := s.buildLogDSL(dsl, output)

	payload, err := pipe.ExtractPayload(output)
	if err != nil {
		return nil, dsl, err
	}
	return payload, logDSL, nil
}

func (s *PipelineExecutor) pipelineInputs() map[string]any {
	task := s.taskCtx
	inputs := map[string]any{"tenant_id": task.Tenant.ID, "kb_id": task.KB.ID}
	if task.Doc.ID != "" {
		inputs["doc_id"] = task.Doc.ID
	}
	if task.KB.Language != nil {
		inputs["lang"] = *task.KB.Language
	}
	if task.File != nil {
		inputs["file"] = task.File
	}
	return inputs
}

// buildLogDSL keeps operation logs definition-only, excluding component outputs.
func (s *PipelineExecutor) buildLogDSL(dsl string, output map[string]any) string {
	// Start from the static dsl: log recording must never fail a run, so on any
	// build error we fall back to the static dsl unchanged rather than a
	// half-written payload. The input dsl is the canvas DEFINITION (no runtime
	// outputs), so the fallback is not a business-data leak (CWE-200) — the
	// persisted copy stays definition-only and the log row is preserved for
	// observability.
	logDSL := dsl
	if persisted, e := buildPipelineLogDSL(dsl); e == nil {
		if raw, e := json.Marshal(persisted); e == nil {
			logDSL = string(raw)
		} else {
			common.Warn(fmt.Sprintf("marshal run-result dsl for pipeline log: %v", e))
		}
	} else {
		common.Warn(fmt.Sprintf("build run-result dsl for pipeline log: %v", e))
	}
	s.publishPreviewResult(dsl, output)
	return logDSL
}

const runStateCleanupTimeout = 5 * time.Second

// datasetLanguage is the language of the dataset being ingested, or "" when it
// is unset. It selects the fulltext analyzer on engines that fix it when the
// chunk store is created.
func datasetLanguage(taskCtx *TaskContext) string {
	if taskCtx == nil || taskCtx.KB.Language == nil {
		return ""
	}
	return *taskCtx.KB.Language
}

// datasetSnapshotMeta names how the derived fields of a parse baseline were
// produced, so a replay can tell whether the stored tokens and vector are still
// the ones this dataset's queries read.
//
// The embedding model is the dataset's embd_id, the same id the editor records
// when it rewrites a chunk: a baseline and an edit of the same chunk must agree
// about their producer, or a restore would refuse one of the two rows and
// silently re-embed it.
func datasetSnapshotMeta(taskCtx *TaskContext) chunkversion.SnapshotMeta {
	if taskCtx == nil {
		return chunkversion.SnapshotMeta{}
	}
	return chunkversion.SnapshotMeta{
		EmbeddingID: taskCtx.KB.EmbdID,
		Language:    datasetLanguage(taskCtx),
	}
}

func (s *PipelineExecutor) finishImageRun(ctx context.Context, run *component.ImageUploadRun, previous []entity.ImageRefOwner) {
	doc := s.taskCtx.Doc
	index := s.indexWriter.baseName
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	reclaim := func(refs []entity.ImageRefOwner) error {
		return chunkversion.ReclaimImageRefs(cleanupCtx, s.deps.Engine, index, doc.KbID, doc.ID, refs)
	}
	if err := run.Settle(cleanupCtx, reclaim); err != nil {
		common.Warn("Failed to settle chunk image uploads", zap.Error(err))
	}
	if err := reclaim(previous); err != nil {
		common.Warn("Could not reclaim replaced chunk image references", zap.Error(err))
	}
}
