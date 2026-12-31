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
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	pipelinepkg "ragflow/internal/ingestion/pipeline"
	indexdoc "ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/testutil"
)

// =============================================================================
// Test helpers
// =============================================================================

func strPtr(s string) *string { return &s }

func TestProcessOutputPurgesRunStateOnSuccessfulNoOutput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		output map[string]any
	}{
		{name: "nil output", output: nil},
		{name: "empty output", output: map[string]any{}},
		{name: "empty with invalid Wiki state", output: map[string]any{wikiActiveStatesKey: 42}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			taskCtx := &TaskContext{
				Doc:           entity.Document{ID: "doc-1"},
				IngestionTask: &entity.IngestionTask{ID: "task-1"},
			}
			var purgedTaskID string
			exec := &PipelineExecutor{
				taskCtx: taskCtx,
				purgeTaskState: func(ctx context.Context, taskID string) error {
					purgedTaskID = taskID
					return nil
				},
			}
			if _, err := exec.processOutput(context.Background(), tc.output, time.Now()); err != nil {
				t.Fatalf("processOutput: %v", err)
			}
			if purgedTaskID != "task-1" {
				t.Fatalf("purged task id = %q, want task-1", purgedTaskID)
			}
		})
	}
}

// TestMarkCompiledProductsHidden verifies the pipeline caller stages ONLY the
// wiki variant's per-document rows as available_int=0 (they are intermediate
// state for the consumer's merged pages). Tree / structure (page_index) /
// mindmap rows are the final per-document products — Python writes them visible
// at compile time — so they keep the index default available_int=1, as do
// ordinary source chunks.
func TestMarkCompiledProductsHidden(t *testing.T) {
	chunks := []map[string]any{
		{"id": "src-1", "content_with_weight": "ordinary source chunk"},
		{"id": "tree-1", "compile_kwd": "tree", "content_with_weight": "tree node"},
		{"id": "struct-1", "compile_kwd": "page_index", "content_with_weight": "entity A"},
		{"id": "wiki-1", "compile_kwd": "wiki_page", "content_with_weight": "page X"},
		{"id": "wiki-2", "compile_kwd": "wiki_section", "content_with_weight": "section X"},
		{"id": "src-2", "content_with_weight": "another source chunk"},
	}
	markCompiledProductsHidden(chunks)

	if v, ok := chunks[0]["available_int"]; ok {
		t.Fatalf("ordinary source chunk should keep default available_int, got %v", v)
	}
	if v, ok := chunks[1]["available_int"]; ok {
		t.Fatalf("tree row should stay visible (Python parity), got available_int=%v", v)
	}
	if v, ok := chunks[2]["available_int"]; ok {
		t.Fatalf("page_index row should stay visible (Python parity), got available_int=%v", v)
	}
	if chunks[3]["available_int"] != 0 {
		t.Fatalf("wiki page staging row should be available_int=0, got %v", chunks[3]["available_int"])
	}
	if chunks[4]["available_int"] != 0 {
		t.Fatalf("wiki section staging row should be available_int=0, got %v", chunks[4]["available_int"])
	}
	if v, ok := chunks[5]["available_int"]; ok {
		t.Fatalf("source chunk without compile_kwd should keep default available_int, got %v", v)
	}
}

func TestWikiActiveStatesDecodeCheckpointValues(t *testing.T) {
	want := []kccommon.WikiMapActiveState{{
		Key: "state-1", TenantID: "tenant-1", DatasetID: "kb-1", DocumentID: "doc-1", Payload: []byte(`{"plan":[]}`),
	}}
	state := map[string]any{
		"key": "state-1", "tenant_id": "tenant-1", "dataset_id": "kb-1", "document_id": "doc-1", "payload": `{"plan":[]}`,
	}
	for _, raw := range []any{want, []map[string]any{state}, []any{state}} {
		got, err := decodeWikiActiveStates(raw)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("decode %T: states = %#v, err = %v", raw, got, err)
		}
	}
	payload := slices.Clone(want[0].Payload)
	state["payload"] = payload
	got, err := decodeWikiActiveStates([]map[string]any{state})
	payload[0] = 'X'
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded Wiki state must own its payload: states = %#v, err = %v", got, err)
	}
	for _, raw := range []any{
		[]any{42},
		[]any{state, map[string]any{"payload": true}},
		[]map[string]any{{"payload": true}},
		[]map[string]any{{"payload": "ok"}},
	} {
		if _, err := decodeWikiActiveStates(raw); err == nil {
			t.Errorf("accepted invalid Wiki state: %#v", raw)
		}
	}
}

func TestPipelineExecutor_DecodesWikiStateAfterWrite(t *testing.T) {
	var wrote bool
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0).
		WithInsertFunc(func(context.Context, []map[string]any, string, string) ([]string, error) {
			wrote = true
			return nil, nil
		})
	_, err := svc.processOutput(t.Context(), map[string]any{
		"chunks": []map[string]any{{"text": "child"}}, wikiActiveStatesKey: 42,
	}, time.Now())
	if !wrote || err == nil || !strings.Contains(err.Error(), "unsupported type int") {
		t.Fatalf("wrote = %t, err = %v; want a Wiki decode error after writing", wrote, err)
	}
}

// TestApplyDocumentAvailability verifies disabled documents (status=0) force
// every row — source chunks AND compiled products — to available_int=0
// (matching Python's doc_id-scoped availability toggle). Wiki staging rows are
// already 0 from markCompiledProductsHidden; the stamp is a no-op for them.
func TestApplyDocumentAvailability(t *testing.T) {
	chunks := []map[string]any{
		{"id": "src-1", "content_with_weight": "ordinary source chunk"},
		{"id": "tree-1", "compile_kwd": "tree", "content_with_weight": "tree node"},
		{"id": "wiki-1", "compile_kwd": "wiki_page", "content_with_weight": "page X", "available_int": 0},
		{"id": "src-2", "content_with_weight": "another source chunk"},
	}
	markCompiledProductsHidden(chunks)
	applyDocumentAvailability(chunks, strPtr("0"))

	if chunks[0]["available_int"] != 0 {
		t.Fatalf("disabled doc source chunk should be available_int=0, got %v", chunks[0]["available_int"])
	}
	if chunks[1]["available_int"] != 0 {
		t.Fatalf("disabled doc compiled row should be available_int=0, got %v", chunks[1]["available_int"])
	}
	if chunks[2]["available_int"] != 0 {
		t.Fatalf("wiki staging row should stay available_int=0, got %v", chunks[2]["available_int"])
	}
	if chunks[3]["available_int"] != 0 {
		t.Fatalf("disabled doc source chunk should be available_int=0, got %v", chunks[3]["available_int"])
	}

	enabled := []map[string]any{
		{"id": "src-3", "content_with_weight": "enabled source"},
	}
	applyDocumentAvailability(enabled, strPtr("1"))
	if v, ok := enabled[0]["available_int"]; ok {
		t.Fatalf("enabled doc should keep default available_int, got %v", v)
	}
	applyDocumentAvailability(enabled, nil)
	if v, ok := enabled[0]["available_int"]; ok {
		t.Fatalf("nil status should keep default available_int, got %v", v)
	}
}

func makeTaskCtx() *TaskContext {
	return &TaskContext{
		IngestionTask: &entity.IngestionTask{
			ID:         "task-1",
			DocumentID: "doc-1",
		},
		Doc: entity.Document{
			ID:     "doc-1",
			KbID:   "kb-1",
			Name:   strPtr("test-doc.pdf"),
			Suffix: ".pdf",
			Type:   "pdf",
		},
		KB: entity.Knowledgebase{
			ID:       "kb-1",
			TenantID: "tenant-1",
			EmbdID:   "embd-1",
		},
		Tenant: entity.Tenant{
			ID: "tenant-1",
		},
	}
}

func setupPipelineExecutorTestDB(t *testing.T) func() {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.UserCanvas{}, &entity.PipelineOperationLog{}, &entity.Document{}, &entity.IngestionTask{}); err != nil {
		t.Fatalf("auto-migrate sqlite: %v", err)
	}
	origDB := dao.DB
	dao.DB = db
	return func() { dao.DB = origDB }
}

// testPipelineDeps builds the dependency bundle the package tests use: the
// swapped-in test database (see setupPipelineExecutorDB) and no engine —
// executor tests stub the index writer with WithInsertFunc, and the
// engine-touching paths guard a nil engine.
func testPipelineDeps() *ingestion.Deps {
	return &ingestion.Deps{DB: dao.DB}
}

func mustNewPipelineExecutor(t *testing.T, taskCtx *TaskContext, canvasID string, docBulkSize int) *PipelineExecutor {
	t.Helper()
	svc, err := NewPipelineExecutor(taskCtx, canvasID, docBulkSize, testPipelineDeps())
	if err != nil {
		t.Fatalf("NewPipelineExecutor: %v", err)
	}
	return svc
}

// =============================================================================
// NewPipelineExecutor — constructor
// =============================================================================

func TestNewPipelineExecutor_Basic(t *testing.T) {
	svc, err := NewPipelineExecutor(makeTaskCtx(), "flow-1", 0, testPipelineDeps())
	if err != nil {
		t.Fatalf("NewPipelineExecutor: %v", err)
	}
	if svc == nil {
		t.Fatal("NewPipelineExecutor returned nil")
	}
	if svc.taskCtx == nil {
		t.Error("taskCtx should not be nil")
	}
	if svc.indexWriter == nil || svc.loadDSLFunc == nil || svc.runPipelineFunc == nil {
		t.Fatal("expected production dependencies to be fully initialized")
	}
}

func TestNewPipelineExecutor_RejectsNilTaskContext(t *testing.T) {
	_, err := NewPipelineExecutor(nil, "flow-1", 0, testPipelineDeps())
	if err == nil {
		t.Fatal("expected error for nil task context")
	}
}

func TestNewPipelineExecutor_RejectsEmptyCanvasID(t *testing.T) {
	_, err := NewPipelineExecutor(makeTaskCtx(), "", 0, testPipelineDeps())
	if err == nil {
		t.Fatal("expected error for empty canvas id")
	}
}

func TestNewPipelineExecutor_RejectsIncompleteTaskContext(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*TaskContext)
	}{
		{name: "missing doc id", mutate: func(ctx *TaskContext) { ctx.Doc.ID = "" }},
		{name: "missing kb id", mutate: func(ctx *TaskContext) { ctx.Doc.KbID = "" }},
		{name: "missing doc name", mutate: func(ctx *TaskContext) { ctx.Doc.Name = nil }},
		{name: "missing tenant id", mutate: func(ctx *TaskContext) { ctx.Tenant.ID = "" }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := makeTaskCtx()
			tt.mutate(ctx)
			_, err := NewPipelineExecutor(ctx, "flow-1", 0, testPipelineDeps())
			if err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestNewPipelineExecutor_DocBulkSize(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 128)
	if svc.docBulkSize != 128 {
		t.Errorf("docBulkSize = %d, want 128", svc.docBulkSize)
	}
}

func TestNewPipelineExecutor_CanvasID(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "my-flow-id", 0)
	if svc.canvasID != "my-flow-id" {
		t.Errorf("canvasID = %q, want %q", svc.canvasID, "my-flow-id")
	}
}

func TestKB_Doc_Tenant_Accessors(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0)
	if svc.KB().ID != "kb-1" {
		t.Errorf("KB().ID = %q, want \"kb-1\"", svc.KB().ID)
	}
	if svc.Doc().ID != "doc-1" {
		t.Errorf("Doc().ID = %q, want \"doc-1\"", svc.Doc().ID)
	}
	if svc.Tenant().ID != "tenant-1" {
		t.Errorf("Tenant().ID = %q, want \"tenant-1\"", svc.Tenant().ID)
	}
}

// =============================================================================
// processChunks
// =============================================================================

func TestPipelineExecutor_ProcessChunks_WrapsProcessChunksForPipeline(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0)
	chunks := []map[string]any{{"text": "hello world"}}
	meta, err := indexdoc.ProcessChunksForPipeline(chunks, svc.taskCtx.Doc.ID, *svc.taskCtx.Doc.Name, time.Now())
	if err != nil {
		t.Fatalf("ProcessChunksForPipeline: %v", err)
	}

	// Verify the wrapper method works correctly and chunks are processed
	if chunks[0]["doc_id"] != "doc-1" {
		t.Errorf("doc_id = %q, want \"doc-1\"", chunks[0]["doc_id"])
	}
	if meta != nil {
		// No need to verify the detailed content of meta as ProcessChunksForPipeline already has comprehensive tests
	}
}

// =============================================================================
// insertChunks
// =============================================================================

func TestInsertChunks_EmptyChunks(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0).WithInsertFunc(
		func(ctx context.Context, chunks []map[string]any, baseName, datasetID string) ([]string, error) {
			return nil, nil
		},
	)
	ctx := t.Context()
	_, err := svc.indexWriter.Write(ctx, nil)
	if err != nil {
		t.Errorf("expected no error for nil chunks, got %v", err)
	}
}

func TestInsertChunks_BaseNameAndDatasetID(t *testing.T) {
	var capturedBaseName, capturedDatasetID string
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0).WithInsertFunc(
		func(ctx context.Context, chunks []map[string]any, baseName, datasetID string) ([]string, error) {
			capturedBaseName = baseName
			capturedDatasetID = datasetID
			return nil, nil
		},
	)
	ctx := t.Context()
	chunks := []map[string]any{{"text": "hello"}}
	_, err := svc.indexWriter.Write(ctx, chunks)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedBaseName != "ragflow_tenant-1" {
		t.Errorf("baseName = %q, want \"ragflow_tenant-1\"", capturedBaseName)
	}
	if capturedDatasetID != "kb-1" {
		t.Errorf("datasetID = %q, want \"kb-1\"", capturedDatasetID)
	}
}

func TestRecordPipelineLog_SharedWriterTerminalWithoutDSL(t *testing.T) {
	cleanup := setupPipelineExecutorTestDB(t)
	defer cleanup()
	if err := dao.DB.Create(&entity.PipelineOperationLog{
		ID:              "run-1",
		DocumentID:      "doc-1",
		TenantID:        "tenant-1",
		KbID:            "kb-1",
		OperationStatus: "5",
	}).Error; err != nil {
		t.Fatalf("seed pipeline log: %v", err)
	}

	docName := "terminal.pdf"
	if err := RecordPipelineLog(t.Context(), dao.DB, PipelineLogInput{
		TenantID:   "tenant-1",
		KbID:       "kb-1",
		DocumentID: "doc-1",
		Status:     "3",
		Document: entity.Document{
			ID:           "doc-1",
			KbID:         "kb-1",
			ParserID:     "naive",
			ParserConfig: entity.JSONMap{},
			SourceType:   "local",
			Type:         "pdf",
			Name:         &docName,
			Suffix:       ".pdf",
		},
		PipelineLogID: "run-1",
	}); err != nil {
		t.Fatalf("RecordPipelineLog: %v", err)
	}

	var log entity.PipelineOperationLog
	if err := dao.DB.First(&log, "document_id = ?", "doc-1").Error; err != nil {
		t.Fatalf("load pipeline log: %v", err)
	}
	if log.OperationStatus != "3" {
		t.Fatalf("OperationStatus = %q, want explicit terminal status", log.OperationStatus)
	}
	if len(log.DSL) != 0 {
		t.Fatalf("DSL = %v, want empty object for terminal writer without DSL", log.DSL)
	}
}

func TestRecordPipelineLogKeepsResolvedVersionWhenTerminalWriterHasNone(t *testing.T) {
	cleanup := setupPipelineExecutorTestDB(t)
	defer cleanup()
	version := "ver-1"
	if err := dao.DB.Create(&entity.PipelineOperationLog{
		ID:                "run-1",
		DocumentID:        "doc-1",
		TenantID:          "tenant-1",
		KbID:              "kb-1",
		OperationStatus:   string(entity.TaskStatusRunning),
		PipelineVersionID: &version,
	}).Error; err != nil {
		t.Fatalf("seed pipeline log: %v", err)
	}

	docName := "terminal.pdf"
	if err := RecordPipelineLog(t.Context(), dao.DB, PipelineLogInput{
		TenantID:   "tenant-1",
		KbID:       "kb-1",
		DocumentID: "doc-1",
		Status:     string(entity.TaskStatusFail),
		Document: entity.Document{
			ID:           "doc-1",
			KbID:         "kb-1",
			ParserID:     "naive",
			ParserConfig: entity.JSONMap{},
			SourceType:   "local",
			Type:         "pdf",
			Name:         &docName,
			Suffix:       ".pdf",
		},
		PipelineLogID: "run-1",
	}); err != nil {
		t.Fatalf("RecordPipelineLog: %v", err)
	}

	var log entity.PipelineOperationLog
	if err := dao.DB.First(&log, "id = ?", "run-1").Error; err != nil {
		t.Fatalf("load pipeline log: %v", err)
	}
	if log.PipelineVersionID == nil || *log.PipelineVersionID != version {
		t.Fatalf("PipelineVersionID = %v, want the mid-run version %q", log.PipelineVersionID, version)
	}
}

func TestRecordPipelineLogRejectsMissingRunIdentity(t *testing.T) {
	err := RecordPipelineLog(t.Context(), nil, PipelineLogInput{DocumentID: "doc-1", Status: "3"})
	if !errors.Is(err, ErrMissingRunIdentity) {
		t.Fatalf("RecordPipelineLog error = %v, want ErrMissingRunIdentity", err)
	}
}

func TestRecordPipelineLogInternalWriterRejectsMissingRunIdentity(t *testing.T) {
	err := recordPipelineLog(t.Context(), nil, PipelineLogInput{DocumentID: "doc-1", Status: "3"})
	if !errors.Is(err, ErrMissingRunIdentity) {
		t.Fatalf("recordPipelineLog error = %v, want ErrMissingRunIdentity", err)
	}
}

func TestRecordPipelineLog_TerminalWithoutDSLResolvesCanvasTitle(t *testing.T) {
	cleanup := setupPipelineExecutorTestDB(t)
	defer cleanup()

	if err := dao.DB.Create(&entity.UserCanvas{
		ID:     "canvas-1",
		UserID: "tenant-1",
		Title:  strPtr("My Pipeline"),
		Avatar: strPtr("a.png"),
	}).Error; err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := dao.DB.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatalf("migrate knowledgebase: %v", err)
	}
	if err := dao.DB.Create(&entity.Knowledgebase{
		ID:       "kb-1",
		TenantID: "tenant-1",
	}).Error; err != nil {
		t.Fatalf("seed knowledgebase: %v", err)
	}
	if err := dao.DB.Create(&entity.PipelineOperationLog{
		ID:              "run-1",
		DocumentID:      "doc-1",
		TenantID:        "tenant-1",
		KbID:            "kb-1",
		OperationStatus: "5",
	}).Error; err != nil {
		t.Fatalf("seed pipeline log: %v", err)
	}
	docName := "sample.avi"
	if err := dao.DB.Create(&entity.Document{
		ID:           "doc-1",
		KbID:         "kb-1",
		PipelineID:   strPtr("canvas-1"),
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		Name:         &docName,
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	if err := RecordPipelineLog(t.Context(), dao.DB, PipelineLogInput{
		KbID:                    "kb-1",
		DocumentID:              "doc-1",
		PipelineID:              "canvas-1",
		Status:                  "3",
		PipelineLogID:           "run-1",
		PipelineBindingResolved: true,
	}); err != nil {
		t.Fatalf("RecordPipelineLog: %v", err)
	}

	var log entity.PipelineOperationLog
	if err := dao.DB.First(&log, "document_id = ?", "doc-1").Error; err != nil {
		t.Fatalf("load pipeline log: %v", err)
	}
	if log.OperationStatus != "3" {
		t.Fatalf("OperationStatus = %q, want terminal status", log.OperationStatus)
	}
	if log.PipelineID == nil || *log.PipelineID != "canvas-1" {
		t.Fatalf("PipelineID = %v, want \"canvas-1\"", log.PipelineID)
	}
	if log.PipelineTitle == nil || *log.PipelineTitle != "My Pipeline" {
		t.Fatalf("PipelineTitle = %v, want \"My Pipeline\"", log.PipelineTitle)
	}
	if log.Avatar == nil || *log.Avatar != "a.png" {
		t.Fatalf("Avatar = %v, want \"a.png\"", log.Avatar)
	}
}

func TestRecordPipelineLog_ReusesOpenPreTerminalRow(t *testing.T) {
	cleanup := setupPipelineExecutorTestDB(t)
	defer cleanup()

	queuedMsg := "Task is queued..."
	openLog := &entity.PipelineOperationLog{
		ID:              "open-log",
		DocumentID:      "doc-1",
		TenantID:        "tenant-1",
		KbID:            "kb-1",
		ParserID:        "naive",
		DocumentName:    "test-doc.pdf",
		DocumentSuffix:  ".pdf",
		DocumentType:    "pdf",
		SourceFrom:      "local",
		TaskType:        "Parse",
		OperationStatus: "5",
		ProgressMsg:     &queuedMsg,
	}
	if err := dao.DB.Create(openLog).Error; err != nil {
		t.Fatalf("seed open log: %v", err)
	}

	progress := 1.0
	finalMsg := "Parser Done"
	if err := dao.DB.Create(&entity.Document{
		ID:           "doc-1",
		KbID:         "kb-1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		SourceType:   "local",
		Type:         "pdf",
		CreatedBy:    "tenant-1",
		Name:         strPtr("test-doc.pdf"),
		Suffix:       ".pdf",
		Progress:     progress,
		ProgressMsg:  &finalMsg,
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	if err := RecordPipelineLog(t.Context(), dao.DB, PipelineLogInput{
		TenantID:      "tenant-1",
		KbID:          "kb-1",
		DocumentID:    "doc-1",
		Status:        "3",
		PipelineLogID: "open-log",
	}); err != nil {
		t.Fatalf("RecordPipelineLog: %v", err)
	}

	var count int64
	if err := dao.DB.Model(&entity.PipelineOperationLog{}).Where("document_id = ?", "doc-1").Count(&count).Error; err != nil {
		t.Fatalf("count pipeline logs: %v", err)
	}
	if count != 1 {
		t.Fatalf("pipeline log rows = %d, want 1 (terminal must reuse the bound queued row)", count)
	}
	var log entity.PipelineOperationLog
	if err := dao.DB.First(&log, "id = ?", "open-log").Error; err != nil {
		t.Fatalf("load open log: %v", err)
	}
	if log.OperationStatus != "3" {
		t.Fatalf("OperationStatus = %q, want terminal status", log.OperationStatus)
	}
	if log.Progress != progress {
		t.Fatalf("Progress = %v, want %v", log.Progress, progress)
	}
	if log.ProgressMsg == nil || *log.ProgressMsg != queuedMsg {
		t.Fatalf("ProgressMsg = %v, want unchanged queued message", log.ProgressMsg)
	}
	if len(log.DSL) != 0 {
		t.Fatalf("DSL = %v, want empty object for terminal writer without DSL", log.DSL)
	}
}

// TestRecordPipelineLog_KeepsEarlyTimestampWhenDocumentHasNone locks the
// timestamp handover: the terminal snapshot must not blank the start time the
// queued row was opened with when the document carries none (a run that never
// reached the progress sink).
func TestRecordPipelineLog_KeepsEarlyTimestampWhenDocumentHasNone(t *testing.T) {
	cleanup := setupPipelineExecutorTestDB(t)
	defer cleanup()

	openedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)
	queuedMsg := "Task is queued..."
	if err := dao.DB.Create(&entity.PipelineOperationLog{
		ID:              "open-log",
		DocumentID:      "doc-1",
		TenantID:        "tenant-1",
		KbID:            "kb-1",
		ParserID:        "naive",
		TaskType:        "Parse",
		OperationStatus: string(entity.TaskStatusRunning),
		ProgressMsg:     &queuedMsg,
		ProcessBeginAt:  &openedAt,
	}).Error; err != nil {
		t.Fatalf("seed open log: %v", err)
	}

	if err := dao.DB.Create(&entity.Document{
		ID:           "doc-1",
		KbID:         "kb-1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		SourceType:   "local",
		Type:         "pdf",
		CreatedBy:    "tenant-1",
		Suffix:       ".pdf",
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	if err := RecordPipelineLog(t.Context(), dao.DB, PipelineLogInput{
		TenantID:      "tenant-1",
		KbID:          "kb-1",
		DocumentID:    "doc-1",
		Status:        "4",
		PipelineLogID: "open-log",
	}); err != nil {
		t.Fatalf("RecordPipelineLog: %v", err)
	}

	var log entity.PipelineOperationLog
	if err := dao.DB.First(&log, "id = ?", "open-log").Error; err != nil {
		t.Fatalf("load open log: %v", err)
	}
	if log.OperationStatus != "4" {
		t.Fatalf("OperationStatus = %q, want terminal status", log.OperationStatus)
	}
	if log.ProcessBeginAt == nil || !log.ProcessBeginAt.Equal(openedAt) {
		t.Fatalf("ProcessBeginAt = %v, want the queued row's %v", log.ProcessBeginAt, openedAt)
	}
	if log.SourceFrom != "local" || log.DocumentSuffix != ".pdf" || log.DocumentType != "pdf" {
		t.Fatalf("terminal write did not refresh document metadata: source_from=%q suffix=%q type=%q",
			log.SourceFrom, log.DocumentSuffix, log.DocumentType)
	}
}

// TestTerminalDurationAnchorsToProcessBeginAt pins the single duration anchor:
// a persisted run measures from the document's process_begin_at (the value
// PrepareValidatedRun stamped), not from executor start, so the document and
// the pipeline operation log record one number. A begin time in the future
// (DB/worker clock skew) clamps to zero like UpdateRunState does; a missing
// begin time falls back to the executor start.
func TestTerminalDurationAnchorsToProcessBeginAt(t *testing.T) {
	begin := time.Now().Add(-2 * time.Second)
	exec := &PipelineExecutor{taskCtx: &TaskContext{Doc: entity.Document{ProcessBeginAt: &begin}}}
	start := time.Now()
	if d := exec.terminalDuration(start); d < 2.0 || d > 3.0 {
		t.Fatalf("terminalDuration = %v, want ~2s measured from process_begin_at", d)
	}

	future := time.Now().Add(time.Minute)
	execFuture := &PipelineExecutor{taskCtx: &TaskContext{Doc: entity.Document{ProcessBeginAt: &future}}}
	if d := execFuture.terminalDuration(start); d != 0 {
		t.Fatalf("terminalDuration with future begin = %v, want 0", d)
	}

	execNoBegin := &PipelineExecutor{taskCtx: &TaskContext{}}
	if d := execNoBegin.terminalDuration(start); d < 0 || d > 1.0 {
		t.Fatalf("terminalDuration without begin = %v, want executor-start fallback", d)
	}
}

// TestRecordPipelineLog_TerminalDurationOverridesDocumentCopy locks the
// unification handover: when the run passes its measured terminal duration,
// the operation log records exactly that value — not the reloaded document's
// stale mid-run progress-sink value — so the final ApplyDocCounts write to
// document.process_duration and the log row agree.
func TestRecordPipelineLog_TerminalDurationOverridesDocumentCopy(t *testing.T) {
	cleanup := setupPipelineExecutorTestDB(t)
	defer cleanup()

	if err := dao.DB.Create(&entity.PipelineOperationLog{
		ID:              "open-log",
		DocumentID:      "doc-1",
		TenantID:        "tenant-1",
		KbID:            "kb-1",
		ParserID:        "naive",
		TaskType:        "Parse",
		OperationStatus: string(entity.TaskStatusRunning),
	}).Error; err != nil {
		t.Fatalf("seed open log: %v", err)
	}
	if err := dao.DB.Create(&entity.Document{
		ID:              "doc-1",
		KbID:            "kb-1",
		ParserID:        "naive",
		ParserConfig:    entity.JSONMap{},
		SourceType:      "local",
		Type:            "pdf",
		CreatedBy:       "tenant-1",
		Suffix:          ".pdf",
		ProcessDuration: 0.719,
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	terminal := 0.627
	if err := RecordPipelineLog(t.Context(), dao.DB, PipelineLogInput{
		TenantID:         "tenant-1",
		KbID:             "kb-1",
		DocumentID:       "doc-1",
		Status:           "3",
		PipelineLogID:    "open-log",
		TerminalDuration: &terminal,
	}); err != nil {
		t.Fatalf("RecordPipelineLog: %v", err)
	}

	var log entity.PipelineOperationLog
	if err := dao.DB.First(&log, "id = ?", "open-log").Error; err != nil {
		t.Fatalf("load open log: %v", err)
	}
	if log.ProcessDuration != terminal {
		t.Fatalf("ProcessDuration = %v, want the run's terminal value %v, not the document's mid-run 0.719",
			log.ProcessDuration, terminal)
	}
}

// TestRecordPipelineLog_DoesNotAdoptAnotherRunsRow locks the run-isolation
// contract: a terminal write is bound to the row its own run opened, so a late
// write from a superseded run (whose row was replaced) can neither finalize nor
// even touch an open row belonging to another run of the same document.
func TestRecordPipelineLog_DoesNotAdoptAnotherRunsRow(t *testing.T) {
	cleanup := setupPipelineExecutorTestDB(t)
	defer cleanup()

	// An open row for the document that belongs to a different run: either the
	// superseded run's row (cleanup failed) or the replacement run's fresh
	// queued row. It must survive the write below untouched.
	otherMsg := "Task is queued..."
	other := &entity.PipelineOperationLog{
		ID:              "other-run-log",
		DocumentID:      "doc-1",
		TenantID:        "tenant-1",
		KbID:            "kb-1",
		ParserID:        "naive",
		TaskType:        "Parse",
		OperationStatus: "5",
		ProgressMsg:     &otherMsg,
	}
	if err := dao.DB.Create(other).Error; err != nil {
		t.Fatalf("seed other run's log: %v", err)
	}

	finalMsg := "Parser Done"
	if err := dao.DB.Create(&entity.Document{
		ID:           "doc-1",
		KbID:         "kb-1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
		SourceType:   "local",
		Type:         "pdf",
		CreatedBy:    "tenant-1",
		Suffix:       ".pdf",
		ProgressMsg:  &finalMsg,
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	// This run's own row was deleted along with the superseded task.
	if err := RecordPipelineLog(t.Context(), dao.DB, PipelineLogInput{
		TenantID:      "tenant-1",
		KbID:          "kb-1",
		DocumentID:    "doc-1",
		Status:        "3",
		PipelineLogID: "superseded-log",
	}); err != nil {
		t.Fatalf("RecordPipelineLog: %v", err)
	}

	var reloaded entity.PipelineOperationLog
	if err := dao.DB.First(&reloaded, "id = ?", "other-run-log").Error; err != nil {
		t.Fatalf("reload other run's log: %v", err)
	}
	if reloaded.OperationStatus != "5" {
		t.Fatalf("other run's row OperationStatus = %q, want %q (must not be touched)", reloaded.OperationStatus, "5")
	}
	var count int64
	if err := dao.DB.Model(&entity.PipelineOperationLog{}).Where("document_id = ?", "doc-1").Count(&count).Error; err != nil {
		t.Fatalf("count pipeline logs: %v", err)
	}
	if count != 1 {
		t.Fatalf("pipeline log rows = %d, want 1 (a bound missing row must not create a duplicate)", count)
	}
}

// =============================================================================
// updateDocumentMetadata
// =============================================================================

func TestRunPipeline_NilOutput(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0)
	ctx := t.Context()
	_, err := svc.processOutput(ctx, nil, time.Now())
	if err != nil {
		t.Errorf("expected nil error for nil output, got %v", err)
	}
}

func TestRunPipeline_EmptyOutput(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0)
	ctx := t.Context()
	_, err := svc.processOutput(ctx, map[string]any{}, time.Now())
	if err != nil {
		t.Errorf("expected nil error for empty output, got %v", err)
	}
}

func TestRunPipeline_NormalizedEmpty(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0)
	ctx := t.Context()
	_, err := svc.processOutput(ctx, map[string]any{"markdown": ""}, time.Now())
	if err != nil {
		t.Errorf("expected nil error for empty normalized output, got %v", err)
	}
}

func TestRunPipeline_FullFlow(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0).
		WithInsertFunc(func(ctx context.Context, chunks []map[string]any, baseName, datasetID string) ([]string, error) {
			return nil, nil
		})
	output := map[string]any{
		"chunks": []map[string]any{
			{"text": "hello"},
			{"text": "world"},
		},
	}
	ctx := t.Context()
	_, err := svc.processOutput(ctx, output, time.Now())
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestPipelineExecutor_ProcessOutputMaterializesParentChunk verifies the
// persistence boundary turns chunker-level mom text into one hidden parent row
// and links every child to it. Removing that materialization would leave only
// independently retrievable child rows, which is the parent-child regression.
func TestPipelineExecutor_ProcessOutputMaterializesParentChunk(t *testing.T) {
	var inserted []map[string]any
	writeCalls := 0
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0).WithInsertFunc(
		func(_ context.Context, chunks []map[string]any, _, _ string) ([]string, error) {
			writeCalls++
			inserted = append(inserted, chunks...)
			return nil, nil
		},
	)

	_, err := svc.processOutput(t.Context(), map[string]any{
		"chunks": []map[string]any{
			{"text": "child one", "mom": "full parent passage", "q_2_vec": []float64{1, 2}},
			{"text": "child two", "mom": "full parent passage"},
		},
	}, time.Now())
	if err != nil {
		t.Fatalf("processOutput: %v", err)
	}
	if len(inserted) != 3 {
		t.Fatalf("persisted rows = %d, want two children and one parent", len(inserted))
	}
	if writeCalls != 1 {
		t.Fatalf("write calls = %d, want children and parents in one write", writeCalls)
	}

	var parent map[string]any
	children := make([]map[string]any, 0, 2)
	for _, row := range inserted {
		if row["available_int"] == 0 && row["content_with_weight"] == "full parent passage" {
			parent = row
			continue
		}
		children = append(children, row)
	}
	if parent == nil {
		t.Fatal("hidden parent row was not persisted")
	}
	if _, ok := parent["q_2_vec"]; ok {
		t.Fatal("parent inherited a child vector")
	}
	parentID, _ := parent["id"].(string)
	if parentID == "" {
		t.Fatalf("parent id = %#v, want deterministic non-empty id", parent["id"])
	}
	for _, child := range children {
		if child["mom_id"] != parentID {
			t.Errorf("child mom_id = %#v, want parent id %q", child["mom_id"], parentID)
		}
		if _, exists := child["mom"]; exists {
			t.Errorf("child retained pipeline-only mom field: %#v", child)
		}
	}
}

type previousIndexEngine struct {
	engine.DocEngine
	refreshes  int
	refreshErr error
	searchErr  error
	failOffset int
}

func (*previousIndexEngine) GetType() string { return string(engine.EngineElasticsearch) }

func (e *previousIndexEngine) RefreshChunkIndex(context.Context, string) error {
	e.refreshes++
	return e.refreshErr
}

func (e *previousIndexEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	// A previous worker stopped after a bulk write with refresh disabled.
	if e.refreshes == 0 {
		return &enginetypes.SearchResult{}, nil
	}
	if e.searchErr != nil && req.Offset == e.failOffset {
		return nil, e.searchErr
	}
	rows := []map[string]any{{"id": "source"}}
	if req.IncludeUnavailable {
		rows = append(rows, map[string]any{"id": "parent"}, map[string]any{"id": "wiki", "compile_kwd": "wiki_page"})
	}
	// Simulate an engine that returns fewer rows per page than requested.
	start := min(req.Offset, len(rows))
	return &enginetypes.SearchResult{Chunks: rows[start:min(start+2, len(rows))], Total: int64(len(rows))}, nil
}

func TestPipelineExecutorKeepsExistingIDsOnFailedReparse(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow", 2)
	previous := &previousIndexEngine{}
	svc.deps.Engine = previous
	var deleted []string
	svc.WithInsertFunc(func(_ context.Context, batch []map[string]any, _, _ string) ([]string, error) {
		if batch[0]["id"] == "wiki" {
			return nil, errors.New("partial insert")
		}
		return nil, nil
	}).WithDeleteChunksFunc(func(_ context.Context, filter map[string]any, _, _ string) (int64, error) {
		if previous.refreshes != 2 || filter["doc_id"] != svc.taskCtx.Doc.ID || filter["kb_id"] != svc.taskCtx.Doc.KbID {
			t.Errorf("want refresh before scan and cleanup: refreshes=%d filter=%v", previous.refreshes, filter)
		}
		deleted = append(deleted, filter["id"].([]string)...)
		return int64(len(deleted)), nil
	})
	_, err := svc.processOutput(t.Context(), map[string]any{"chunks": []map[string]any{
		{"id": "source", "text": "source"}, {"id": "parent", "text": "hidden"},
		{"id": "wiki", "text": "page", "compile_kwd": "wiki_page"}, {"id": "new", "text": "new"},
		{"id": "unattempted", "text": "last"},
	}}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "partial insert") || !slices.Equal(deleted, []string{"new"}) {
		t.Fatalf("deleted %v, error %v", deleted, err)
	}
}

func TestPipelineExecutorStopsOnIncompleteIndexSnapshot(t *testing.T) {
	failure := errors.New("snapshot unavailable")
	for name, previous := range map[string]*previousIndexEngine{
		"refresh":    {refreshErr: failure},
		"first page": {searchErr: failure},
		"later page": {searchErr: failure, failOffset: 2},
	} {
		t.Run(name, func(t *testing.T) {
			svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow", 2)
			svc.deps.Engine = previous
			svc.WithInsertFunc(func(context.Context, []map[string]any, string, string) ([]string, error) {
				t.Fatal("inserted with an incomplete snapshot")
				return nil, nil
			}).WithDeleteChunksFunc(func(context.Context, map[string]any, string, string) (int64, error) {
				t.Fatal("compensated without a write")
				return 0, nil
			})
			_, err := svc.processOutput(t.Context(), map[string]any{
				"chunks": []map[string]any{{"id": "source", "text": "replacement"}},
			}, time.Now())
			if !errors.Is(err, failure) {
				t.Fatalf("expected snapshot failure, got %v", err)
			}
		})
	}
}

// TestPipelineExecutorDoesNotCompensateWhenBaselineFails pins the split between
// an index write failure and a history baseline failure: the chunks already
// landed in the engine, so the compensation path must not delete them (and leave
// tombstones at an anchor no version will close).
func TestPipelineExecutorDoesNotCompensateWhenBaselineFails(t *testing.T) {
	deleteCalled := false
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0).
		WithInsertFunc(func(context.Context, []map[string]any, string, string) ([]string, error) {
			return nil, &parseBaselineError{err: errors.New("history write refused")}
		}).
		WithDeleteChunksFunc(func(_ context.Context, _ map[string]any, _, _ string) (int64, error) {
			deleteCalled = true
			return 0, nil
		})

	_, err := svc.processOutput(t.Context(), map[string]any{
		"chunks": []map[string]any{{"text": "child", "mom": "parent"}},
	}, time.Now())
	if err == nil {
		t.Fatal("processOutput succeeded after a baseline failure")
	}
	if deleteCalled {
		t.Fatal("compensation deleted engine chunks after a baseline-only failure")
	}
	var baselineErr *parseBaselineError
	if !errors.As(err, &baselineErr) {
		t.Fatalf("error = %v, want the typed baseline error preserved", err)
	}
}

func TestPipelineExecutorCompensatesAfterExhaustingCombinedWriteRetries(t *testing.T) {
	var deleted map[string]any
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0).
		WithInsertFunc(func(context.Context, []map[string]any, string, string) ([]string, error) {
			return nil, errors.New("index unavailable")
		}).
		WithDeleteChunksFunc(func(_ context.Context, condition map[string]any, _, _ string) (int64, error) {
			deleted = condition
			return 0, nil
		})

	_, err := svc.processOutput(t.Context(), map[string]any{
		"chunks":            []map[string]any{{"text": "child", "mom": "parent"}},
		wikiActiveStatesKey: 42, // A later Wiki error must not hide the write failure.
	}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "index unavailable") {
		t.Fatalf("expected index failure, got %v", err)
	}
	ids, ok := deleted["id"].([]string)
	if !ok || len(ids) != 2 {
		t.Fatalf("compensation ids = %#v, want child and parent IDs", deleted)
	}
}

func TestPipelineExecutorBoundsCompensationCleanup(t *testing.T) {
	var cleanupCtx context.Context
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0).
		WithInsertFunc(func(context.Context, []map[string]any, string, string) ([]string, error) {
			return nil, errors.New("index unavailable")
		}).
		WithDeleteChunksFunc(func(ctx context.Context, _ map[string]any, _, _ string) (int64, error) {
			cleanupCtx = ctx
			return 0, nil
		})

	_, err := svc.processOutput(t.Context(), map[string]any{
		"chunks": []map[string]any{{"text": "child", "mom": "parent"}},
	}, time.Now())
	if err == nil {
		t.Fatal("processOutput succeeded after exhausted writes")
	}
	deadline, ok := cleanupCtx.Deadline()
	if !ok {
		t.Fatal("compensation cleanup context has no deadline")
	}
	if remaining := time.Until(deadline); remaining <= 0 || remaining > 5*time.Second {
		t.Fatalf("compensation cleanup deadline remaining = %s, want (0, 5s]", remaining)
	}
}

func TestRunPipeline_PreservesVectorsAcrossRetries(t *testing.T) {
	taskCtx := makeTaskCtx()
	taskCtx.Doc.Status = strPtr("0")
	taskCtx.KB.Pagerank = 7
	rows := []map[string]any{
		{"text": "first", "q_2_vec": []float64{1, 2}},
		{"text": "second", "q_2_vec": []float64{3, 4}},
		{"text": "last", "q_2_vec": []float64{5, 6}},
	}
	want := map[string][]float64{"first": {1, 2}, "second": {3, 4}, "last": {5, 6}}
	var writes []string
	svc := mustNewPipelineExecutor(t, taskCtx, "flow-1", 1).
		WithInsertFunc(func(_ context.Context, batch []map[string]any, _, _ string) ([]string, error) {
			row := batch[0]
			text := row["content_with_weight"].(string)
			writes = append(writes, text)
			if !slices.Equal(row["q_2_vec"].([]float64), want[text]) {
				t.Fatalf("unexpected vector for %q: %v", text, row["q_2_vec"])
			}
			if row["available_int"] != 0 || row[common.PAGERANK_FLD] != int64(7) {
				t.Fatalf("unexpected index fields: %v", row)
			}
			if text == "second" && len(writes) == 2 {
				return nil, errors.New("transient write error")
			}
			return nil, nil
		})
	if _, err := svc.processOutput(t.Context(), map[string]any{"chunks": rows}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(writes, []string{"first", "second", "second", "last"}) {
		t.Fatalf("unexpected write sequence: %v", writes)
	}
	for i, row := range rows {
		if row["text"] == nil || row["doc_id"] != nil || !slices.Equal(row["q_2_vec"].([]float64), want[row["text"].(string)]) {
			t.Fatalf("input row %d changed: %v", i, row)
		}
	}
}

func TestPipelineExecutor_CancelAfterFirstVectorBatch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	vec := []float64{1, 2}
	rows := []map[string]any{
		{"id": "a", "text": "first", "q_2_vec": vec},
		{"id": "b", "text": "second", "q_2_vec": []float64{3, 4}},
	}
	var deleted []string
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 1).
		WithInsertFunc(func(_ context.Context, batch []map[string]any, _, _ string) ([]string, error) {
			if len(batch) != 1 || batch[0]["id"] != "a" || &batch[0]["q_2_vec"].([]float64)[0] != &vec[0] {
				t.Fatal("expected only the first row with its original vector")
			}
			cancel()
			return nil, nil
		}).
		WithDeleteChunksFunc(func(cleanup context.Context, condition map[string]any, _, _ string) (int64, error) {
			if err := cleanup.Err(); err != nil {
				t.Fatalf("cleanup inherited cancellation: %v", err)
			}
			deleted = condition["id"].([]string)
			return 1, nil
		})
	svc.purgeTaskState = func(context.Context, string) error {
		t.Fatal("canceled runs must retain their retry cache")
		return nil
	}
	_, err := svc.processOutput(ctx, map[string]any{"chunks": rows, wikiActiveStatesKey: 42}, time.Now())
	if !errors.Is(err, context.Canceled) || !slices.Contains(deleted, "a") {
		t.Fatalf("err = %v, deleted = %v", err, deleted)
	}
	if !slices.Equal(vec, []float64{1, 2}) || rows[0]["doc_id"] != nil {
		t.Fatal("partial write changed the input")
	}
}

func TestRunPipeline_ContextCanceled(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := svc.processOutput(ctx, map[string]any{
		"chunks": []map[string]any{{"text": "hello"}},
	}, time.Now())
	if err == nil {
		t.Error("expected context canceled error")
	}
}

func TestPipelineExecutor_Run_MainFlowWithStubs(t *testing.T) {
	inserted := false

	taskCtx := makeTaskCtx()
	taskCtx.PipelineID = "flow-1"

	svc := mustNewPipelineExecutor(t, taskCtx, "flow-1", 0).
		WithLoadDSLFunc(func(ctx context.Context, canvasID string) (string, string, error) {
			return `{"nodes":[{"id":"n1"}],"edges":[]}`, "flow-corrected", nil
		}).
		WithRunPipelineFunc(func(ctx context.Context, dsl string) (map[string]any, string, error) {
			return map[string]any{
				"chunks": []map[string]any{
					{"text": "hello world"},
				},
			}, dsl, nil
		}).
		WithInsertFunc(func(ctx context.Context, chunks []map[string]any, baseName, datasetID string) ([]string, error) {
			inserted = true
			return nil, nil
		})

	_, err := svc.Execute(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !inserted {
		t.Fatal("expected insertChunks to be called")
	}
}

func TestPipelineExecutor_Execute_DoesNotLogFailedRun(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0).
		WithLoadDSLFunc(func(ctx context.Context, canvasID string) (string, string, error) {
			return `{"nodes":[{"id":"n1"}],"edges":[]}`, canvasID, nil
		}).
		WithRunPipelineFunc(func(ctx context.Context, dsl string) (map[string]any, string, error) {
			return nil, dsl, errors.New("pipeline failed")
		})

	if _, err := svc.Execute(context.Background()); err == nil {
		t.Fatal("Execute error = nil, want failure")
	}
}

func TestPipelineExecutor_Execute_DoesNotLogCanceledRun(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0).
		WithLoadDSLFunc(func(ctx context.Context, canvasID string) (string, string, error) {
			return `{"nodes":[{"id":"n1"}],"edges":[]}`, canvasID, nil
		}).
		WithRunPipelineFunc(func(ctx context.Context, dsl string) (map[string]any, string, error) {
			return nil, dsl, context.Canceled
		})

	if _, err := svc.Execute(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Execute error = %v, want context.Canceled", err)
	}
}

// TestPipelineExecutor_Execute_PropagatesContext verifies the ctx passed to
// Execute is the ctx received by runPipelineFunc - the task context must flow
// through to the pipeline run.
func TestPipelineExecutor_Execute_PropagatesContext(t *testing.T) {
	const key string = "trace"
	taskCtx := makeTaskCtx()
	ctx := t.Context()
	taskCtx.Ctx = context.WithValue(ctx, key, "task-ctx")

	svc := mustNewPipelineExecutor(t, taskCtx, "flow-1", 0).
		WithLoadDSLFunc(func(ctx context.Context, canvasID string) (string, string, error) {
			return `{"nodes":[{"id":"n1"}],"edges":[]}`, canvasID, nil
		}).
		WithRunPipelineFunc(func(runCtx context.Context, dsl string) (map[string]any, string, error) {
			if got := runCtx.Value(key); got != "task-ctx" {
				t.Fatalf("runCtx value = %v, want task-ctx", got)
			}
			return map[string]any{"chunks": []map[string]any{{"text": "hello world"}}}, dsl, nil
		}).
		WithInsertFunc(func(ctx context.Context, chunks []map[string]any, baseName, datasetID string) ([]string, error) {
			return nil, nil
		})

	if _, err := svc.Execute(taskCtx.Ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPipelineExecutor_Execute_RecordsDoneOperationStatus(t *testing.T) {
	taskCtx := makeTaskCtx()
	taskCtx.Ctx = t.Context()

	svc := mustNewPipelineExecutor(t, taskCtx, "flow-1", 0).
		WithLoadDSLFunc(func(ctx context.Context, canvasID string) (string, string, error) {
			return `{"nodes":[{"id":"n1"}],"edges":[]}`, canvasID, nil
		}).
		WithRunPipelineFunc(func(runCtx context.Context, dsl string) (map[string]any, string, error) {
			return map[string]any{"chunks": []map[string]any{{"text": "hello world"}}}, dsl, nil
		}).
		WithInsertFunc(func(ctx context.Context, chunks []map[string]any, baseName, datasetID string) ([]string, error) {
			return nil, nil
		})

	if _, err := svc.Execute(taskCtx.Ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestPipelineExecutor_Execute_EmptyOutputRecordsTerminalDuration pins the
// no-chunk success branch: such a run never writes a terminal duration to the
// document (processOutput returns before ApplyDocCounts), so Execute must
// recompute from the same process_begin_at anchor and hand that value to the
// operation log instead of letting the row keep the stale mid-run
// progress-sink duration.
func TestPipelineExecutor_Execute_EmptyOutputRecordsTerminalDuration(t *testing.T) {
	cleanup := setupPipelineExecutorTestDB(t)
	defer cleanup()

	begin := time.Now().Add(-2 * time.Second)
	if err := dao.DB.Create(&entity.PipelineOperationLog{
		ID:              "open-log",
		DocumentID:      "doc-1",
		TenantID:        "tenant-1",
		KbID:            "kb-1",
		ParserID:        "naive",
		TaskType:        "Parse",
		OperationStatus: string(entity.TaskStatusRunning),
	}).Error; err != nil {
		t.Fatalf("seed open log: %v", err)
	}
	if err := dao.DB.Create(&entity.Document{
		ID:              "doc-1",
		KbID:            "kb-1",
		ParserID:        "naive",
		ParserConfig:    entity.JSONMap{},
		SourceType:      "local",
		Type:            "pdf",
		CreatedBy:       "tenant-1",
		Suffix:          ".pdf",
		ProcessBeginAt:  &begin,
		ProcessDuration: 0.719,
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	logID := "open-log"
	taskCtx := makeTaskCtx()
	taskCtx.Ctx = t.Context()
	taskCtx.IngestionTask.PipelineLogID = &logID
	taskCtx.Doc.ProcessBeginAt = &begin

	svc := mustNewPipelineExecutor(t, taskCtx, "flow-1", 0).
		WithLoadDSLFunc(func(ctx context.Context, canvasID string) (string, string, error) {
			return `{"nodes":[{"id":"n1"}],"edges":[]}`, canvasID, nil
		}).
		WithRunPipelineFunc(func(runCtx context.Context, dsl string) (map[string]any, string, error) {
			return map[string]any{"chunks": []map[string]any{}}, dsl, nil
		})

	if _, err := svc.Execute(taskCtx.Ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var log entity.PipelineOperationLog
	if err := dao.DB.First(&log, "id = ?", "open-log").Error; err != nil {
		t.Fatalf("load log row: %v", err)
	}
	if log.OperationStatus != string(entity.TaskStatusDone) {
		t.Fatalf("OperationStatus = %q, want DONE", log.OperationStatus)
	}
	if log.ProcessDuration < 2.0 || log.ProcessDuration > 3.0 {
		t.Fatalf("ProcessDuration = %v, want ~2s measured from process_begin_at, not the stale 0.719", log.ProcessDuration)
	}
}

// =============================================================================
// Stub implementations for testing
// =============================================================================

// recordingProgressSink captures progress events for asserting the executor
// forwards its sink through runPipelineWithDSL into the pipeline.
type recordingProgressSink struct {
	mu       sync.Mutex
	total    int
	totalSet bool
	events   []pipelinepkg.ProgressEvent
}

func (r *recordingProgressSink) OnComponentTotal(ctx context.Context, taskID string, total int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.total = total
	r.totalSet = true
}

func (r *recordingProgressSink) OnComponentProgress(ctx context.Context, ev pipelinepkg.ProgressEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
}

type sinkPassthroughStage struct{}

func (sinkPassthroughStage) Invoke(_ context.Context, _ *gorm.DB, inputs map[string]any) (map[string]any, error) {
	return inputs, nil
}

// TestPipelineExecutorRunPipelineWithDSLForwardsSink verifies the sink set via
// WithProgressSink is threaded through runPipelineWithDSL into the pipeline,
// which reports the component total and lifecycle events back to the sink.
func TestPipelineExecutorRunPipelineWithDSLForwardsSink(t *testing.T) {
	const nameA = "task.SinkPassthroughA"
	runtime.MustRegister(nameA, runtime.CategoryIngestion,
		func(_ string, _ map[string]any) (runtime.Component, error) { return sinkPassthroughStage{}, nil },
		runtime.Metadata{Version: "1.0.0"})

	sink := &recordingProgressSink{}
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-1", 0)
	svc.WithProgressSink(sink)

	dsl := `{"dsl":{"components":{"begin":{"obj":{"component_name":"Begin","params":{}},"downstream":["a"]},"a":{"obj":{"component_name":"` + nameA + `","params":{}},"upstream":["begin"]}},"path":["begin","a"],"graph":{"nodes":[]}}}`
	ctx := t.Context()

	if _, _, err := svc.runPipelineWithDSL(ctx, dsl); err != nil {
		t.Fatalf("runPipelineWithDSL: %v", err)
	}

	sink.mu.Lock()
	defer sink.mu.Unlock()
	if !sink.totalSet || sink.total != 2 {
		t.Fatalf("OnComponentTotal = (%d, set=%v), want 2", sink.total, sink.totalSet)
	}
	if len(sink.events) == 0 {
		t.Fatal("expected progress events forwarded to sink, got none")
	}
	for _, ev := range sink.events {
		if ev.TaskID != "task-1" {
			t.Fatalf("event TaskID = %q, want task-1", ev.TaskID)
		}
		if ev.DocumentID != "doc-1" {
			t.Fatalf("event DocumentID = %q, want doc-1", ev.DocumentID)
		}
	}
}

func TestOriginalChunkIDs(t *testing.T) {
	if ids := originalChunkIDs(nil); len(ids) != 0 {
		t.Fatalf("empty input returned %v", ids)
	}
	chunks := []map[string]any{
		{"id": "b"}, {"id": "a"}, {"id": "b"}, {"text": "no id"},
		{"id": "wiki-page-1", "compile_kwd": "wiki_page"},
		{"id": "wiki-section-1", "compile_kwd": "wiki_section"},
		{"id": "c"}, {"id": "a"},
	}
	if ids := originalChunkIDs(chunks); !slices.Equal(ids, []string{"b", "a", "c"}) {
		t.Fatalf("expected unique source IDs in first-seen order, got %v", ids)
	}
	if n := countOriginalChunkIDs(chunks); n != 3 {
		t.Fatalf("preview counted %d source chunks, want 3", n)
	}
}

// TestWrittenChunkIDsCoversEveryRowTheRunWrote pins the set the history
// finalizer diffs against. A run writes source chunks, the parent rows
// materialised from them and the compiler's products, and all of them exist in
// the document's open chunk history. Diffing the source-only set would
// tombstone the parent and compiled rows the same run just created, and
// AppendParseBaseline never rewrites version 0, so that damage would be
// permanent.
func TestWrittenChunkIDsCoversEveryRowTheRunWrote(t *testing.T) {
	chunks := []map[string]any{
		{"id": "source-1"},
		{"id": "source-1"}, // duplicate text: one engine row
		{"id": "wiki-page-1", "compile_kwd": "wiki_page"},
	}
	parents := []map[string]any{
		{"id": "parent-1"},
		{"id": "parent-1"},
	}
	indexChunks := make([]map[string]any, 0, len(chunks)+len(parents))
	indexChunks = append(indexChunks, chunks...)
	indexChunks = append(indexChunks, parents...)

	want := []string{"source-1", "wiki-page-1", "parent-1"}
	got := writtenChunkIDs(indexChunks)
	if len(got) != len(want) {
		t.Fatalf("written ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("written ids = %v, want %v", got, want)
		}
	}

	// The document counter keeps counting source chunks only: parent rows and
	// compiled products are derived artifacts.
	if n := len(originalChunkIDs(chunks)); n != 1 {
		t.Fatalf("source chunk count = %d, want 1", n)
	}
}

func TestMergeCompiledVariants(t *testing.T) {
	if got := mergeCompiledVariants(nil, nil); got != nil {
		t.Fatalf("empty variants = %v, want nil", got)
	}

	got := mergeCompiledVariants([]string{"wiki", "structure"}, []string{"wiki", "tree"})
	want := []string{"structure", "tree", "wiki"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("merged variants = %v, want %v", got, want)
	}
}

// TestRunPipelineWithDSL_LogDSLStripsOutputs locks the "no business data in
// the pipeline operation log" contract: the DSL runPipelineWithDSL returns for
// the log (Execute passes it straight to recordPipelineLog) must NOT carry any
// component's runtime outputs under obj.params.outputs. The log keeps the DSL
// DEFINITION only (component structure, static params, downstream, graph,
// path) so a historical run can be reconstructed and the dataset "View result"
// / rerun UI no longer renders chunk business data. Dry-run previews still
// carry outputs via ResultSink; only the persisted log is kept output-free
// (buildLogDSL passes includeOutputs=false before recordPipelineLog).
//
// It drives the REAL runPipelineWithDSL with stub ingestion components, so
// the log DSL is built from an actual run output (nested under
// output["state"][<id>] by finalizeResult), not a hand-built one, and the
// enveloped {"dsl": {...}} input is unwrapped to the front-end shape
// (top-level components).
func TestRunPipelineWithDSL_LogDSLStripsOutputs(t *testing.T) {
	const (
		compC = "logdsl.RealStubChunks"
		compD = "logdsl.RealStubD"
	)
	runtime.MustRegister(compC, runtime.CategoryIngestion,
		func(_ string, _ map[string]any) (runtime.Component, error) { return traceChunkComponent{}, nil },
		runtime.Metadata{Version: "1.0.0"})
	runtime.MustRegister(compD, runtime.CategoryIngestion,
		func(_ string, _ map[string]any) (runtime.Component, error) { return traceStubComponent{}, nil },
		runtime.Metadata{Version: "1.0.0"})

	dsl := `{"dsl":{"components":{
		"begin":{"obj":{"component_name":"Begin","params":{}},"downstream":["c"]},
		"c":{"obj":{"component_name":"` + compC + `","params":{"setups":{"pdf":{"parse_method":"general"}}}},"upstream":["begin"],"downstream":["d"]},
		"d":{"obj":{"component_name":"` + compD + `","params":{}},"upstream":["c"]}
	},"path":["begin","c","d"],"graph":{"nodes":[{"id":"begin","data":{"name":"开始"}},{"id":"c","data":{"name":"解析"}},{"id":"d","data":{"name":"分词"}}]}}}`

	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-logdsl", 0)
	_, logDSL, err := svc.runPipelineWithDSL(t.Context(), dsl)
	if err != nil {
		t.Fatalf("runPipelineWithDSL: %v", err)
	}

	var doc map[string]any
	if err := json.Unmarshal([]byte(logDSL), &doc); err != nil {
		t.Fatalf("log DSL is not valid JSON: %v body=%s", err, logDSL)
	}
	// The enveloped canvas DSL must come back unwrapped: the front-end reads
	// dsl.components at the top level.
	components, ok := doc["components"].(map[string]any)
	if !ok {
		t.Fatalf("log DSL must carry top-level components (unwrapped canvas envelope): %s", logDSL)
	}

	// Chunk-emitting component: the persisted log must carry the DSL DEFINITION
	// only — NO runtime outputs under obj.params.outputs (the "no business data
	// in the log" contract, Req 1). The dry-run preview (ResultSink/Redis) still
	// carries full outputs for the dataset "View result" page; the persisted row
	// must not. Static params survive so the rerun/canvas flow can reconstruct
	// the component.
	cParams, ok := components["c"].(map[string]any)["obj"].(map[string]any)["params"].(map[string]any)
	if !ok {
		t.Fatalf("log DSL components.c.obj.params missing: %s", logDSL)
	}
	if _, ok := cParams["outputs"]; ok {
		t.Errorf("REGRESSION: persisted log DSL must NOT carry business data (obj.params.outputs) "+
			"for chunk component c, got %#v", cParams["outputs"])
	}
	if _, ok := cParams["setups"]; !ok {
		t.Errorf("persisted log DSL must keep static params.setups for c, got %#v", cParams)
	}
	// Non-components top-level keys are carried verbatim; this fixture's DSL
	// declares "path" — the round-tripped log must keep it for rerun-flow
	// consumers.
	if p, _ := doc["path"].([]any); len(p) != 3 || p[0] != "begin" || p[2] != "d" {
		t.Errorf("log DSL path=%#v want [begin c d]", doc["path"])
	}
}

// TestBuildLogDSL_FallbackToStaticDSL pins the guarantee that log recording
// never fails a run: when the run-result DSL cannot be built (a malformed
// canvas), buildLogDSL must return the static dsl unchanged rather than a
// half-written payload. The input dsl is the canvas definition (no runtime
// outputs), so the fallback is not a business-data leak and the log row is
// preserved for observability (recordPipelineLog still receives a valid,
// definition-only DSL).
//
// Note: business-data payloads (e.g. NaN inside a chunk value) no longer reach
// the persisted copy at all — the persist path passes includeOutputs=false, so
// the outputs wrapper is never constructed and cannot break marshaling. The
// realistic fallback trigger is therefore a malformed DSL, tested below.
func TestBuildLogDSL_FallbackToStaticDSL(t *testing.T) {
	svc := mustNewPipelineExecutor(t, makeTaskCtx(), "flow-logdsl-fallback", 0)

	// Build failure: a DSL without a components map cannot produce a
	// run-result DSL at all. The static dsl is returned unchanged.
	badDSL := `{"dsl":{"path":["a"]}}`
	if got := svc.buildLogDSL(badDSL, nil); got != badDSL {
		t.Errorf("build failure: log DSL must fall back to the static dsl\n got: %s\nwant: %s", got, badDSL)
	}
}

// persistOnlySink simulates the real-parse (DB-backed) sink: it implements
// pipeline.ProgressSink but NOT task.ResultSink, so buildLogDSL must NOT call
// SetResult and the persisted DSL must carry no business data.
type persistOnlySink struct{}

func (persistOnlySink) OnComponentTotal(context.Context, string, int)                  {}
func (persistOnlySink) OnComponentProgress(context.Context, pipelinepkg.ProgressEvent) {}

// capturingSink simulates the dry-run (DebugLogSink) sink: it implements BOTH
// ProgressSink and ResultSink, so buildLogDSL hands it the full result DSL
// (business data) via SetResult for the Redis END marker.
type capturingSink struct {
	got    map[string]any
	gotOut map[string]any
}

func (c *capturingSink) OnComponentTotal(context.Context, string, int)                  {}
func (c *capturingSink) OnComponentProgress(context.Context, pipelinepkg.ProgressEvent) {}
func (c *capturingSink) SetResult(dsl map[string]any, output map[string]any) {
	c.got = dsl
	c.gotOut = output
}

// TestBuildLogDSL_PersistStripsOutputs locks the core contract of the change:
// the DSL string buildLogDSL returns for a NON-ResultSink (real-parse) sink
// carries the DSL definition only — no component has obj.params.outputs, while
// static params / graph / path survive. This is exactly what recordPipelineLog
// persists to pipeline_operation_log.
func TestBuildLogDSL_PersistStripsOutputs(t *testing.T) {
	const dsl = `{"components": {"a": {"obj": {"component_name": "my.Parser", "params": {"setups": {"pdf": {"parse_method": "general"}}}}, "downstream": ["b"]}}, "graph": {"nodes": [{"id": "a"}]}, "path": ["a"]}`
	output := map[string]any{
		"a": map[string]any{"chunks": []any{map[string]any{"text": "hello"}}, "_elapsed_time": 0.35},
	}

	exec := &PipelineExecutor{progressSink: persistOnlySink{}}
	logDSL := exec.buildLogDSL(dsl, output)

	var parsed map[string]any
	if err := json.Unmarshal([]byte(logDSL), &parsed); err != nil {
		t.Fatalf("persisted log DSL must be valid JSON: %v (raw=%s)", err, logDSL)
	}
	comps, _ := parsed["components"].(map[string]any)
	a, _ := comps["a"].(map[string]any)
	aObj, _ := a["obj"].(map[string]any)
	aParams, _ := aObj["params"].(map[string]any)
	if _, ok := aParams["outputs"]; ok {
		t.Errorf("persisted log DSL must NOT carry business data (obj.params.outputs), got %#v", aParams["outputs"])
	}
	// DSL definition preserved.
	if _, ok := aParams["setups"]; !ok {
		t.Error("persisted log DSL must keep static params.setups")
	}
	if _, ok := parsed["graph"]; !ok {
		t.Error("persisted log DSL must keep graph")
	}
	if _, ok := parsed["path"]; !ok {
		t.Error("persisted log DSL must keep path")
	}
}

func TestExecutePersistsResolvedVersionBeforeRun(t *testing.T) {
	restore := setupPipelineExecutorTestDB(t)
	defer restore()
	db := dao.DB
	if err := db.AutoMigrate(&entity.UserCanvas{}, &entity.UserCanvasVersion{}); err != nil {
		t.Fatalf("migrate canvas tables: %v", err)
	}
	release := true
	if err := db.Create(&entity.UserCanvas{
		ID:             "canvas-1",
		UserID:         "user-1",
		CanvasCategory: "dataflow_canvas",
	}).Error; err != nil {
		t.Fatalf("seed canvas: %v", err)
	}
	if err := db.Create(&entity.UserCanvasVersion{
		ID:           "ver-1",
		UserCanvasID: "canvas-1",
		DSL:          entity.JSONMap{"nodes": []any{}, "edges": []any{}},
		Release:      release,
		BaseModel:    entity.BaseModel{CreateTime: int64PtrForTest(1000)},
	}).Error; err != nil {
		t.Fatalf("seed canvas version: %v", err)
	}

	logID := "run-1"
	if err := db.Create(&entity.PipelineOperationLog{
		ID:              logID,
		DocumentID:      "doc-1",
		TenantID:        "tenant-1",
		KbID:            "kb-1",
		ParserID:        "naive",
		DocumentName:    "test-doc.pdf",
		DocumentSuffix:  ".pdf",
		DocumentType:    "pdf",
		SourceFrom:      "local",
		OperationStatus: string(entity.TaskStatusRunning),
		TaskType:        string(entity.PipelineTaskTypeParse),
	}).Error; err != nil {
		t.Fatalf("seed pipeline log: %v", err)
	}

	taskCtx := makeTaskCtx()
	taskCtx.PipelineID = "canvas-1"
	taskCtx.IngestionTask.PipelineLogID = &logID
	exec := mustNewPipelineExecutor(t, taskCtx, "canvas-1", 0)
	exec.WithRunPipelineFunc(func(context.Context, string) (map[string]any, string, error) {
		return nil, "", errors.New("pipeline failed")
	})

	if _, err := exec.Execute(t.Context()); err == nil {
		t.Fatal("expected the injected pipeline failure")
	}

	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", logID).Error; err != nil {
		t.Fatalf("load pipeline log: %v", err)
	}
	if run.PipelineID == nil || *run.PipelineID != "canvas-1" {
		t.Fatalf("PipelineID = %v, want canvas-1 after a failed run", run.PipelineID)
	}
	if run.PipelineVersionID == nil || *run.PipelineVersionID != "ver-1" {
		t.Fatalf("PipelineVersionID = %v, want the latest resolved version after a failed run", run.PipelineVersionID)
	}
}

func int64PtrForTest(v int64) *int64 { return &v }

func TestExecuteClearsStaleBindingForBuiltinRun(t *testing.T) {
	restore := setupPipelineExecutorTestDB(t)
	defer restore()
	db := dao.DB

	oldPipelineID := "canvas-1"
	oldVersionID := "ver-1"
	logID := "run-1"
	if err := db.Create(&entity.PipelineOperationLog{
		ID:                logID,
		DocumentID:        "doc-1",
		TenantID:          "tenant-1",
		KbID:              "kb-1",
		ParserID:          "naive",
		DocumentName:      "test-doc.pdf",
		DocumentSuffix:    ".pdf",
		DocumentType:      "pdf",
		SourceFrom:        "local",
		OperationStatus:   string(entity.TaskStatusRunning),
		TaskType:          string(entity.PipelineTaskTypeParse),
		PipelineID:        &oldPipelineID,
		PipelineVersionID: &oldVersionID,
	}).Error; err != nil {
		t.Fatalf("seed pipeline log: %v", err)
	}

	taskCtx := makeTaskCtx()
	taskCtx.IngestionTask.PipelineLogID = &logID
	exec := mustNewPipelineExecutor(t, taskCtx, "naive", 0)
	exec.WithLoadDSLFunc(func(_ context.Context, canvasID string) (string, string, error) {
		return `{"nodes":[],"edges":[]}`, canvasID, nil
	})
	exec.WithRunPipelineFunc(func(context.Context, string) (map[string]any, string, error) {
		return nil, "", errors.New("pipeline failed")
	})

	if _, err := exec.Execute(t.Context()); err == nil {
		t.Fatal("expected the injected pipeline failure")
	}

	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", logID).Error; err != nil {
		t.Fatalf("load pipeline log: %v", err)
	}
	if run.PipelineID != nil || run.PipelineVersionID != nil {
		t.Fatalf("pipeline binding = (%v, %v), want both nil after a builtin run", run.PipelineID, run.PipelineVersionID)
	}
}

func TestRecordPipelineLogClearsStaleBindingForResolvedVersionlessRun(t *testing.T) {
	restore := setupPipelineExecutorTestDB(t)
	defer restore()
	db := dao.DB

	oldPipelineID := "canvas-1"
	oldVersionID := "ver-1"
	if err := db.Create(&entity.PipelineOperationLog{
		ID:                "run-1",
		DocumentID:        "doc-1",
		TenantID:          "tenant-1",
		KbID:              "kb-1",
		ParserID:          "naive",
		DocumentName:      "test-doc.pdf",
		DocumentSuffix:    ".pdf",
		DocumentType:      "pdf",
		SourceFrom:        "local",
		OperationStatus:   string(entity.TaskStatusRunning),
		TaskType:          string(entity.PipelineTaskTypeParse),
		PipelineID:        &oldPipelineID,
		PipelineVersionID: &oldVersionID,
	}).Error; err != nil {
		t.Fatalf("seed pipeline log: %v", err)
	}
	currentPipelineID := "canvas-2"
	docName := "test-doc.pdf"
	if err := db.Create(&entity.Document{
		ID: "doc-1", KbID: "kb-1", ParserID: "naive", ParserConfig: entity.JSONMap{},
		Name: &docName, Suffix: ".pdf", Type: "pdf", SourceType: "local", Status: strPtr("1"),
		PipelineID: &currentPipelineID,
	}).Error; err != nil {
		t.Fatalf("seed document: %v", err)
	}

	if err := RecordPipelineLog(t.Context(), db, PipelineLogInput{
		TenantID:                "tenant-1",
		KbID:                    "kb-1",
		DocumentID:              "doc-1",
		Status:                  string(entity.TaskStatusDone),
		PipelineLogID:           "run-1",
		PipelineBindingResolved: true,
	}); err != nil {
		t.Fatalf("RecordPipelineLog: %v", err)
	}

	var run entity.PipelineOperationLog
	if err := db.First(&run, "id = ?", "run-1").Error; err != nil {
		t.Fatalf("load pipeline log: %v", err)
	}
	if run.PipelineID != nil || run.PipelineVersionID != nil {
		t.Fatalf("pipeline binding = (%v, %v), want both nil for a versionless run", run.PipelineID, run.PipelineVersionID)
	}
}
