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

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/entity/models"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/testutil"
	memorypkg "ragflow/internal/memory"
	"ragflow/internal/permission"
)

// memoryTestDocEngine is a minimal in-memory engine covering the capture and
// read paths. It stores rows by id and applies simple filters so unit tests do
// not need external services.
type memoryTestDocEngine struct {
	fakeChatDocEngine
	mu            sync.Mutex
	engineType    string
	rows          map[string]map[string]interface{}
	storeSizes    []int
	failStoreSize bool
	updates       []map[string]interface{}
	createdStores []string
}

func newMemoryTestDocEngine(engineType string) *memoryTestDocEngine {
	return &memoryTestDocEngine{engineType: engineType, rows: map[string]map[string]interface{}{}}
}

func (e *memoryTestDocEngine) GetType() string { return e.engineType }

func (e *memoryTestDocEngine) CreateChunkStore(_ context.Context, baseName, _ string, vectorSize int, _, _ string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.failStoreSize && vectorSize <= 0 {
		return context.DeadlineExceeded
	}
	e.storeSizes = append(e.storeSizes, vectorSize)
	e.createdStores = append(e.createdStores, baseName)
	return nil
}

func (e *memoryTestDocEngine) InsertChunks(_ context.Context, chunks []map[string]interface{}, _, _ string, _ string) ([]string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, chunk := range chunks {
		copyRow := cloneMemoryTestRow(chunk)
		id, _ := copyRow["id"].(string)
		if id == "" {
			if mid, ok := copyRow["message_id"].(int64); ok {
				id = "x_" + string(rune('0'+mid%10))
			}
		}
		e.rows[id] = copyRow
	}
	return nil, nil
}

func (e *memoryTestDocEngine) GetChunk(_ context.Context, _ string, chunkID string, _ []string) (interface{}, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	row := e.rows[chunkID]
	if row == nil {
		return nil, enginetypes.ErrDocumentNotFound
	}
	return cloneMemoryTestRow(row), nil
}

func (e *memoryTestDocEngine) UpdateChunks(_ context.Context, condition map[string]interface{}, newValue map[string]interface{}, _, _ string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.updates = append(e.updates, newValue)
	if id, ok := condition["id"].(string); ok {
		row := e.rows[id]
		if row == nil {
			return enginetypes.ErrDocumentNotFound
		}
		for k, v := range newValue {
			row[k] = v
		}
	}
	return nil
}

func (e *memoryTestDocEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var rows []map[string]interface{}
	for _, row := range e.rows {
		if !matchMemoryTestFilter(row, req.Filter) {
			continue
		}
		rows = append(rows, cloneMemoryTestRow(row))
	}
	if len(req.MatchExprs) > 0 {
		if textExpr, ok := req.MatchExprs[0].(*enginetypes.MatchTextExpr); ok {
			needle := ""
			if textExpr.ExtraOptions != nil {
				needle = strings.ToLower(memoryStringParam(textExpr.ExtraOptions["original_query"]))
			}
			var filtered []map[string]interface{}
			for _, row := range rows {
				content := strings.ToLower(memoryStringParam(row["content"]))
				if needle == "" || strings.Contains(content, needle) {
					filtered = append(filtered, row)
				}
			}
			rows = filtered
		}
	}
	sortMemoryRecordRowsByTimeAndIDDesc(rows)
	total := len(rows)
	rows = rows[min(req.Offset, total):]
	if req.Limit > 0 && len(rows) > req.Limit {
		rows = rows[:req.Limit]
	}
	return &enginetypes.SearchResult{Chunks: rows, Total: int64(total)}, nil
}

func matchMemoryTestFilter(row map[string]interface{}, filter map[string]interface{}) bool {
	if filter == nil {
		return true
	}
	for key, want := range filter {
		switch key {
		case "must_not":
			continue
		case "memory_id", "message_type", "host", "agent_id", "session_id", "user_id":
			switch values := want.(type) {
			case string:
				if memoryStringParam(row[key]) != values {
					return false
				}
			case []string:
				got := memoryStringParam(row[key])
				found := false
				for _, v := range values {
					if v == got {
						found = true
					}
				}
				if !found {
					return false
				}
			case []interface{}:
				got := memoryStringParam(row[key])
				found := false
				for _, raw := range values {
					if memoryStringParam(raw) == got {
						found = true
					}
				}
				if !found {
					return false
				}
			}
		case "status":
			if !memoryRecordVisible(row) {
				return false
			}
		}
	}
	if strings.TrimSpace(memoryStringParam(row["forget_at"])) != "" {
		return false
	}
	return true
}

func TestMemoryCaptureServerRedactionAttributionAndSearchFilters(t *testing.T) {
	db, svc, eng := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw), "elasticsearch")
	ctx := memoryOwnerCtx()
	base := func(key, host, agentID, sessionID, text string) *memorypkg.CaptureRequest {
		return &memorypkg.CaptureRequest{
			IdempotencyKey: key, Host: host, AgentID: agentID, SessionID: sessionID,
			Messages: []memorypkg.Turn{{
				UserInput:      text + " https://bucket.example/object?X-Amz-Signature=abcdef data:text/plain;base64,QUJDRA==",
				AgentResponse:  "answer password=supersecretvalue",
				ConversationAt: "2026-12-24T10:00:00Z",
				Progress:       []string{"progress sk-supersecretkey1234567890"},
				Execution: []memorypkg.ExecutionItem{{
					Type: "test", Command: "go test", Status: "completed",
					Output: "https://bucket.example/object?X-Amz-Signature=abcdef data:text/plain;base64,QUJDRA==",
				}},
				Attachments: []memorypkg.Attachment{{Count: 1, Filename: "shot.png", Note: "api_key=supersecretnote"}},
			}},
		}
	}
	mismatch := base("batch:mismatch", "codex", "codex", "s1", "hello")
	mismatch.UserID = "someone-else"
	if _, err := svc.SaveMemoryCapture(ctx, "mem-1", mismatch); err == nil || err.Code != memorypkg.ErrAccessDenied {
		t.Fatalf("mismatched attribution error = %+v", err)
	}
	if _, err := svc.SaveMemoryCapture(ctx, "mem-1", base("batch:r1", "codex", "codex-agent", "s-codex", "codex raw")); err != nil {
		t.Fatalf("capture codex: %+v", err)
	}
	if _, err := svc.SaveMemoryCapture(ctx, "mem-1", base("batch:r2", "workbuddy", "wb-agent", "s-wb", "workbuddy raw")); err != nil {
		t.Fatalf("capture workbuddy: %+v", err)
	}
	for id, row := range eng.rows {
		serialized, _ := json.Marshal(row)
		for _, secret := range []string{"supersecretvalue", "supersecretkey1234567890", "supersecretnote", "X-Amz-Signature=abcdef", "data:text/plain;base64"} {
			if strings.Contains(string(serialized), secret) {
				t.Fatalf("row %s leaked %q: %s", id, secret, serialized)
			}
		}
		if !strings.Contains(string(serialized), memorypkg.RedactedPlaceholder) {
			t.Fatalf("row %s missing redaction marker: %s", id, serialized)
		}
	}
	search := func(req memorypkg.SearchRequest) []string {
		req.Types = []string{memorypkg.MessageTypeRaw}
		res, err := svc.SearchMemoryRecords(ctx, "mem-1", &req)
		if err != nil {
			t.Fatalf("search %+v: %+v", req, err)
		}
		var out []string
		for _, item := range res.Results {
			out = append(out, item.ID)
		}
		return out
	}
	if got := search(memorypkg.SearchRequest{Host: "codex", Limit: 10}); len(got) != 1 {
		t.Fatalf("host filter results = %v", got)
	}
	if got := search(memorypkg.SearchRequest{AgentID: "wb-agent", Limit: 10}); len(got) != 1 {
		t.Fatalf("agent filter results = %v", got)
	}
	if got := search(memorypkg.SearchRequest{SessionID: "s-codex", Limit: 10}); len(got) != 1 {
		t.Fatalf("session filter results = %v", got)
	}
	if got := search(memorypkg.SearchRequest{SessionID: "missing", Limit: 10}); len(got) != 0 {
		t.Fatalf("missing session filter results = %v", got)
	}
	_ = db
}

func cloneMemoryTestRow(row map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(row))
	for k, v := range row {
		out[k] = v
	}
	return out
}

func setupMemoryCaptureTest(t *testing.T, memoryType int64, engineType string) (*gorm.DB, *MemoryService, *memoryTestDocEngine) {
	t.Helper()
	db := setupConsolidationTestDB(t)
	cleanupDB := testutil.ReplaceDBForTest(t, db)
	t.Cleanup(cleanupDB)
	if err := db.AutoMigrate(&entity.MemoryCaptureOperation{}, &entity.MemoryRawSource{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.TenantModelProvider{ID: "prov-agent", UserID: "user-1", TenantID: "user-1", ProviderName: "SILICONFLOW"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.TenantModelInstance{ID: "inst-agent", InstanceName: "default", ProviderID: "prov-agent", APIKey: "test", Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.TenantModel{ID: "model-agent", ModelName: "Qwen/Qwen3-VL-Embedding-8B", ProviderID: "prov-agent", InstanceID: "inst-agent", ModelType: int(entity.ModelTypeEmbedding), Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&entity.Memory{}).Where("id = ?", "mem-1").Updates(map[string]any{
		"memory_type": memoryType,
		"embd_id":     "Qwen/Qwen3-VL-Embedding-8B@default@SILICONFLOW",
		"llm_id":      "llm",
		"user_id":     "user-1",
		"tenant_id":   "user-1",
	}).Error; err != nil {
		t.Fatal(err)
	}
	eng := newMemoryTestDocEngine(engineType)
	svc := NewMemoryService(db, eng)
	return db, svc, eng
}

func memoryOwnerCtx() context.Context {
	return permission.WithIdentity(context.Background(), "user-1", "user-1")
}

func TestMemoryCapturePersistsRawWithoutModelAndIsIdempotent(t *testing.T) {
	db, svc, eng := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw), "elasticsearch")
	ctx := memoryOwnerCtx()
	req := &memorypkg.CaptureRequest{
		IdempotencyKey: "batch:test-1",
		Host:           memorypkg.HostCodex,
		AgentID:        "codex",
		SessionID:      "session-1",
		Messages: []memorypkg.Turn{{
			UserInput: "run tests", ConversationAt: "2026-12-24T10:00:00+08:00",
			AgentResponse: "tests pass",
			Execution: []memorypkg.ExecutionItem{
				{Type: "test", Command: "go test ./...", Status: "completed"},
				{Type: "read", Path: "a.go"},
			},
			Attachments: []memorypkg.Attachment{{Count: 1, Filename: "diagram.png", MimeType: "image/png"}},
		}},
	}
	receipt, err := svc.SaveMemoryCapture(ctx, "mem-1", req)
	if err != nil {
		t.Fatalf("SaveMemoryCapture: %+v", err)
	}
	if receipt.Type != "raw" || receipt.Status != "saved" || receipt.Deduplicated {
		t.Fatalf("receipt = %+v", receipt)
	}
	docID := "mem-1_" + receipt.ID
	row := eng.rows[docID]
	if row == nil {
		t.Fatal("raw document not stored")
	}
	content := memoryStringParam(row["content"])
	for _, want := range []string{"User Input: run tests", "Agent Response: tests pass", "[test] completed: go test ./...", "[read] a.go", "User Attachments: count=1, diagram.png, image/png"} {
		if !strings.Contains(content, want) {
			t.Fatalf("raw content missing %q:\n%s", want, content)
		}
	}
	if memoryStringParam(row["origin"]) != "hook" || memoryStringParam(row["raw_input_json"]) == "" {
		t.Fatalf("raw metadata missing: %+v", row)
	}
	var source entity.MemoryRawSource
	if err := db.Where("id = ?", docID).Take(&source).Error; err != nil || !source.Visible || source.Forgotten || source.Version != 1 || source.VectorReady {
		t.Fatalf("source = %+v, err %v", source, err)
	}
	rawID, _ := parseMemoryRecordID(receipt.ID)
	var op entity.MemoryCaptureOperation
	if err := db.Where("memory_id = ? AND raw_id = ?", "mem-1", rawID).Take(&op).Error; err != nil || op.State != "saved" {
		t.Fatalf("capture operation = %+v, err %v", op, err)
	}
	var taskCount int64
	db.Model(&entity.MemoryTask{}).Count(&taskCount)
	if taskCount != 0 {
		t.Fatalf("raw-only capture created %d extraction tasks", taskCount)
	}
	if len(eng.storeSizes) == 0 || eng.storeSizes[0] <= 0 {
		t.Fatalf("create store sizes = %v", eng.storeSizes)
	}

	// Same key and payload returns the same raw id and deduplicates.
	again, err := svc.SaveMemoryCapture(ctx, "mem-1", req)
	if err != nil || again.ID != receipt.ID || !again.Deduplicated {
		t.Fatalf("replay = %+v, err %+v", again, err)
	}
	// Same key different payload is a conflict.
	conflict := *req
	conflict.Messages = append([]memorypkg.Turn(nil), req.Messages...)
	conflict.Messages[0].AgentResponse = "different"
	if _, err := svc.SaveMemoryCapture(ctx, "mem-1", &conflict); err == nil || err.Code != memorypkg.ErrIdempotency {
		t.Fatalf("conflict err = %+v", err)
	}
	// New key saves a new raw id.
	other := *req
	other.IdempotencyKey = "batch:test-2"
	receipt2, err := svc.SaveMemoryCapture(ctx, "mem-1", &other)
	if err != nil || receipt2.ID == receipt.ID {
		t.Fatalf("second receipt = %+v, err %+v", receipt2, err)
	}

	// Agent raw search works offline and browse returns newest first.
	resp, sErr := svc.SearchMemoryRecords(ctx, "mem-1", &memorypkg.SearchRequest{Types: []string{memorypkg.MessageTypeRaw}, Query: "tests", Limit: 10, PreviewChars: 20})
	if sErr != nil || len(resp.Results) != 2 || resp.Results[0].ID == "" || !resp.Results[0].Truncated {
		t.Fatalf("raw search = %+v, err %+v", resp, sErr)
	}
	browse, sErr := svc.SearchMemoryRecords(ctx, "mem-1", &memorypkg.SearchRequest{Query: "", Limit: 10, PreviewChars: 1000})
	if sErr != nil || len(browse.Results) != 2 || browse.Results[0].Truncated || (browse.Results[0].ID != receipt.ID && browse.Results[0].ID != receipt2.ID) {
		t.Fatalf("raw browse = %+v, err %+v", browse, sErr)
	}
	// Default scope for a Raw-only memory is raw.
	def, sErr := svc.SearchMemoryRecords(ctx, "mem-1", &memorypkg.SearchRequest{Query: "", Limit: 10})
	if sErr != nil || def.Results[0].Type != "raw" {
		t.Fatalf("raw default = %+v, err %+v", def, sErr)
	}
	// Explicit facts scope is disabled.
	if _, sErr := svc.SearchMemoryRecords(ctx, "mem-1", &memorypkg.SearchRequest{Types: []string{memorypkg.MessageTypeFacts, memorypkg.MessageTypeObservation}}); sErr == nil || sErr.Code != memorypkg.ErrPipelineDisabled {
		t.Fatalf("facts scope err = %+v", sErr)
	}
	// Detail readback checks the source ledger.
	rec, gErr := svc.GetMemoryRecord(ctx, "mem-1", receipt.ID)
	if gErr != nil || rec.Type != "raw" || !strings.Contains(rec.Content, "run tests") {
		t.Fatalf("get = %+v, err %+v", rec, gErr)
	}
}

func TestMemoryCaptureFactsTaskVisibilityLedgerAndFailClosed(t *testing.T) {
	db, svc, eng := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts), "elasticsearch")
	ctx := memoryOwnerCtx()
	req := &memorypkg.CaptureRequest{
		IdempotencyKey: "batch:facts", Host: memorypkg.HostDSH, AgentID: "dsh", SessionID: "s-1",
		Messages: []memorypkg.Turn{{
			UserInput: "deploy", ConversationAt: "2026-12-24T11:00:00Z", AgentResponse: "done",
			TurnStatus: memorypkg.TurnStatusInterrupted,
			Execution:  []memorypkg.ExecutionItem{{Type: "test", Command: "go test", Status: "failed", Error: "boom"}},
		}},
	}
	// An interrupted turn without a response is invalid if it has no response
	// only when interrupted; this one declares a response, so switch to a normal
	// completed turn for this capture.
	req.Messages[0].TurnStatus = ""
	receipt, err := svc.SaveMemoryCapture(ctx, "mem-1", req)
	if err != nil {
		t.Fatalf("SaveMemoryCapture: %+v", err)
	}
	var task entity.MemoryTask
	if err := db.Where("memory_id = ?", "mem-1").Take(&task).Error; err != nil {
		t.Fatalf("extraction task missing: %v", err)
	}
	if task.State != entity.MemoryTaskStatePending || task.Input["raw_source"] != true || task.Input["host"] != req.Host ||
		task.Input["origin"] != memorypkg.OriginHook || task.Input["user_id"] != "user-1" ||
		task.Input["agent_id"] != "dsh" || task.Input["session_id"] != "s-1" ||
		memoryFloatParam(task.Input["source_version"], 0) != 1 {
		t.Fatalf("task = %+v input=%+v", task, task.Input)
	}

	rawID, _ := parseMemoryRecordID(receipt.ID)
	// Disable -> disabled; restore -> restored; forget -> forgotten. Versions advance.
	var mem entity.Memory
	if err := db.Where("id = ?", "mem-1").Take(&mem).Error; err != nil {
		t.Fatal(err)
	}
	// Avoid updating the fake row's status changing visibility before ledger test:
	// use transitionRawSource directly through the public message status path.
	assertSourceState := func(step string, wantVersion int64, wantVisible, wantForgotten bool) {
		t.Helper()
		var source entity.MemoryRawSource
		if err := db.Where("id = ?", memoryRawSourceID("mem-1", rawID)).Take(&source).Error; err != nil {
			t.Fatal(err)
		}
		if source.Version != wantVersion || source.Visible != wantVisible || source.Forgotten != wantForgotten {
			t.Fatalf("source after %s = %+v, want version=%d visible=%t forgotten=%t", step, source, wantVersion, wantVisible, wantForgotten)
		}
	}
	if ok, err := svc.UpdateMessageStatus(ctx, "mem-1", rawID, false); !ok || err != nil {
		t.Fatalf("disable: ok=%t err=%v", ok, err)
	}
	assertSourceState("disable", 2, false, false)
	if ok, err := svc.UpdateMessageStatus(ctx, "mem-1", rawID, true); !ok || err != nil {
		t.Fatalf("restore: ok=%t err=%v", ok, err)
	}
	assertSourceState("restore", 3, true, false)
	if err := svc.ForgetMessage(ctx, "mem-1", rawID); err != nil {
		t.Fatalf("forget: %v", err)
	}
	assertSourceState("forget", 4, false, true)
	if _, err := svc.GetMemoryRecord(ctx, "mem-1", receipt.ID); err == nil || err.Code != memorypkg.ErrNotFound {
		t.Fatalf("forgotten get err = %+v", err)
	}
	// The old extraction task must fail closed without calling any model.
	msgSvc := NewMemoryMessageService(svc)
	_, runErr := msgSvc.HandleSaveToMemoryTask(ctx, task.TaskID, "worker")
	if runErr == nil || !strings.Contains(runErr.Error(), "withdrawn") && !strings.Contains(runErr.Error(), "superseded") {
		t.Fatalf("withdrawn task run err = %v", runErr)
	}
	var failed entity.MemoryTask
	db.Where("task_id = ?", task.TaskID).Take(&failed)
	if failed.State != entity.MemoryTaskStateFailed {
		t.Fatalf("task state after withdrawn source = %s (%s)", failed.State, failed.LastError)
	}
	if len(eng.updates) == 0 {
		t.Fatal("expected message status updates from disable/restore")
	}
}

func TestMemoryCaptureRejectsEngineWithoutAsyncRawAndChecksAccess(t *testing.T) {
	_, svc, _ := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw), "infinity")
	req := &memorypkg.CaptureRequest{IdempotencyKey: "k1", Host: "codex", AgentID: "a", SessionID: "s", Messages: []memorypkg.Turn{{UserInput: "x", AgentResponse: "y", ConversationAt: "2026-12-24T10:00:00Z"}}}
	// Infinity is supported; a foreign identity is denied.
	foreign := permission.WithIdentity(context.Background(), "user-2", "tenant-1")
	if _, err := svc.SaveMemoryCapture(foreign, "mem-1", req); err == nil || err.Code == "" {
		t.Fatalf("foreign access err = %+v", err)
	}
	svc2 := NewMemoryService(svc.db, newMemoryTestDocEngine("fake"))
	if _, err := svc2.SaveMemoryCapture(memoryOwnerCtx(), "mem-1", req); err == nil || err.Code != memorypkg.ErrUnavailable {
		t.Fatalf("unsupported engine err = %+v", err)
	}
}

func TestAgentRawVectorSizeOfflineResolution(t *testing.T) {
	_, svc, _ := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw), "elasticsearch")
	var mem entity.Memory
	if err := svc.db.Where("id = ?", "mem-1").Take(&mem).Error; err != nil {
		t.Fatal(err)
	}
	size, err := svc.resolveRawVectorSize(memoryOwnerCtx(), &mem)
	if err != nil || size <= 0 {
		t.Fatalf("vector size = %d, err %v", size, err)
	}
	if _, err := rawVectorSize(&models.ModelInfo{}); err == nil {
		t.Fatal("empty catalog accepted")
	}
}

var _ = json.Marshal

func TestMemoryCaptureFactsExtractionFromRawSource(t *testing.T) {
	t.Setenv("ALLOW_ANY_HOST", "1")
	db, svc, eng := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts), "elasticsearch")
	embedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			data = append(data, map[string]any{"object": "embedding", "index": i, "embedding": make([]float64, 4096)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "embed", "object": "list", "model": "Qwen/Qwen3-VL-Embedding-8B", "data": data,
			"usage": map[string]any{"prompt_tokens": 1, "total_tokens": 1},
		})
	}))
	defer embedServer.Close()
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "inst-agent").
		Update("extra", `{"base_url":"`+embedServer.URL+`/v1"}`).Error; err != nil {
		t.Fatal(err)
	}
	chat := &memoryCompileTestChat{reply: `{"items":[{"name":"The team decided to move the launch to Kyoto in April 2026.","description":"We decided to move the launch to Kyoto in April.","fact_type":"world","fact_kind":"event","occurred_start":"2026-04-01","occurred_end":"2026-04-30","entities":["team","Kyoto","launch"]}]}`}
	kccommon.SetDepsResolver(func(context.Context, string, string, string) (kccommon.Deps, error) {
		return kccommon.Deps{Chat: chat, Embed: memoryCompileTestEmbedder{}}, nil
	})
	t.Cleanup(func() { kccommon.SetDepsResolver(nil) })
	ctx := memoryOwnerCtx()
	req := &memorypkg.CaptureRequest{
		IdempotencyKey: "batch:extract", Host: "codex", AgentID: "codex", SessionID: "s-extract",
		Messages: []memorypkg.Turn{{
			UserInput:      "We decided to move the launch to Kyoto in April. Temporarily read secret.go.",
			ConversationAt: "2026-12-24T10:00:00+08:00", AgentResponse: "Recorded.",
			Execution:   []memorypkg.ExecutionItem{{Type: "read", Path: "secret.go"}, {Type: "test", Command: "go test ./...", Status: "completed"}},
			Attachments: []memorypkg.Attachment{{Filename: "plan.png", MimeType: "image/png", Count: 1}},
		}},
	}
	receipt, err := svc.SaveMemoryCapture(ctx, "mem-1", req)
	if err != nil {
		t.Fatalf("SaveMemoryCapture: %+v", err)
	}
	var task entity.MemoryTask
	if err := db.Where("memory_id = ?", "mem-1").Take(&task).Error; err != nil {
		t.Fatal(err)
	}
	msgSvc := NewMemoryMessageService(svc)
	msgSvc.taskPublisher = &recordingTaskPublisher{}
	disposition, runErr := msgSvc.HandleSaveToMemoryTask(ctx, task.TaskID, "worker-extract")
	if runErr != nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("HandleSaveToMemoryTask disposition=%v err=%v", disposition, runErr)
	}
	var finished entity.MemoryTask
	if err := db.Where("task_id = ?", task.TaskID).Take(&finished).Error; err != nil {
		t.Fatal(err)
	}
	if finished.State != entity.MemoryTaskStateCompleted {
		t.Fatalf("task state = %s (%s)", finished.State, finished.LastError)
	}
	if len(chat.requests) == 0 {
		t.Fatal("Facts extraction never called the chat model")
	}
	foundFact := false
	for _, row := range eng.rows {
		if memoryStringParam(row["message_type"]) == "memory_facts" && strings.Contains(memoryStringParam(row["content"]), "Kyoto") {
			foundFact = true
			if memoryStringParam(row["source_id"]) == "" {
				t.Fatalf("fact row missing source id: %+v", row)
			}
		}
	}
	if !foundFact {
		t.Fatalf("no fact row stored from raw source; rows=%+v", eng.rows)
	}
	// Raw-only facts pipeline stays empty; default search on facts-enabled memory
	// returns the extracted fact.
	res, agentErr := svc.SearchMemoryRecords(ctx, "mem-1", &memorypkg.SearchRequest{Query: "", Limit: 10, PreviewChars: 200})
	if agentErr != nil {
		t.Fatalf("facts default search: %+v", agentErr)
	}
	foundType := false
	for _, item := range res.Results {
		if item.Type == memorypkg.RecordTypeFact || item.Type == memorypkg.RecordTypeObservation {
			foundType = true
		}
	}
	if !foundType {
		t.Fatalf("facts default search returned no fact rows: %+v (receipt=%s)", res, receipt.ID)
	}
}

func TestAgentRawVectorReconcileSuccessRetryAndReservedRecovery(t *testing.T) {
	t.Setenv("ALLOW_ANY_HOST", "1")
	db, svc, eng := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw), "elasticsearch")
	failEmbed := false
	embedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failEmbed {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			vec := make([]float64, 4096)
			vec[0] = 0.5
			data = append(data, map[string]any{"object": "embedding", "index": i, "embedding": vec})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "embed", "object": "list", "model": "Qwen/Qwen3-VL-Embedding-8B", "data": data,
			"usage": map[string]any{"prompt_tokens": 1, "total_tokens": 1},
		})
	}))
	defer embedServer.Close()
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "inst-agent").
		Update("extra", `{"base_url":"`+embedServer.URL+`/v1"}`).Error; err != nil {
		t.Fatal(err)
	}
	ctx := memoryOwnerCtx()
	mkReq := func(key, text string) *memorypkg.CaptureRequest {
		return &memorypkg.CaptureRequest{
			IdempotencyKey: key, Host: "codex", AgentID: "codex", SessionID: "s-vector",
			Messages: []memorypkg.Turn{{UserInput: text, AgentResponse: "ok", ConversationAt: "2026-12-24T10:00:00Z"}},
		}
	}
	first, err := svc.SaveMemoryCapture(ctx, "mem-1", mkReq("batch:vec-1", "first vector turn Kyoto"))
	if err != nil {
		t.Fatalf("capture first: %+v", err)
	}
	firstID, _ := parseMemoryRecordID(first.ID)
	firstDocID := memoryRawSourceID("mem-1", firstID)
	firstRow := cloneMemoryTestRow(eng.rows[firstDocID])
	if err := svc.ReconcileRawVectors(ctx, 10); err != nil {
		t.Fatalf("ReconcileRawVectors success: %v", err)
	}
	var source entity.MemoryRawSource
	if err := db.Where("id = ?", firstDocID).Take(&source).Error; err != nil || !source.VectorReady {
		t.Fatalf("vector source after fill = %+v, err %v", source, err)
	}
	if memoryStringParam(eng.rows[firstDocID]["content"]) != memoryStringParam(firstRow["content"]) {
		t.Fatal("vector backfill replaced raw content")
	}
	foundVector := false
	for _, update := range eng.updates {
		if vec, ok := update[common.VectorColumnName(4096)].([]float64); ok && len(vec) == 4096 {
			foundVector = true
		}
	}
	if !foundVector {
		t.Fatal("vector column was not written onto the same raw document")
	}

	// A failing embedding endpoint leaves the Raw readable and schedules retry.
	failEmbed = true
	second, err := svc.SaveMemoryCapture(ctx, "mem-1", mkReq("batch:vec-2", "second vector turn"))
	if err != nil {
		t.Fatalf("capture second: %+v", err)
	}
	secondID, _ := parseMemoryRecordID(second.ID)
	secondDocID := memoryRawSourceID("mem-1", secondID)
	if err := svc.ReconcileRawVectors(ctx, 10); err == nil {
		t.Fatal("failing embedding endpoint did not surface reconciliation error")
	}
	var retrySource entity.MemoryRawSource
	if err := db.Where("id = ?", secondDocID).Take(&retrySource).Error; err != nil || retrySource.VectorReady || retrySource.NextVectorRetryAt == nil {
		t.Fatalf("retry source = %+v, err %v", retrySource, err)
	}
	rec, getErr := svc.GetMemoryRecord(ctx, "mem-1", second.ID)
	if getErr != nil || !strings.Contains(rec.Content, "second vector turn") {
		t.Fatalf("raw unreadable while vector retry pending: %+v %+v", rec, getErr)
	}

	// Reserved operation with a durable Raw document is completed by the
	// reconciler with the same Raw ID; a reservation without Raw rotates retry.
	recoverID := int64(555001)
	msg := MemoryMessage{
		UserID: "user-1", AgentID: "codex", SessionID: "s-recover",
		Origin: "hook", Host: "codex",
		Turns: []MemoryTurn{{UserInput: "recover me", AgentResponse: "ok", CreatedAt: "2026-12-24 10:00:00"}},
	}
	doc := buildCapturedRawMessage(recoverID, "mem-1", msg, 4096)
	doc["raw_input_json"] = string(mustJSON(storedRawCapture{MemoryMessage: msg, VectorSize: 4096}))
	recoverDocID := memoryRawSourceID("mem-1", recoverID)
	eng.rows[recoverDocID] = doc
	for _, op := range []entity.MemoryCaptureOperation{
		{ID: "op-recover", MemoryID: "mem-1", PayloadHash: "hash", RawID: recoverID, State: "reserved"},
		{ID: "op-missing", MemoryID: "mem-1", PayloadHash: "hash2", RawID: 555002, State: "reserved"},
	} {
		if err := db.Create(&op).Error; err != nil {
			t.Fatal(err)
		}
	}
	_ = svc.ReconcileRawWrites(ctx, 10)
	var recovered entity.MemoryCaptureOperation
	if err := db.Where("id = ?", "op-recover").Take(&recovered).Error; err != nil || recovered.State != "saved" {
		t.Fatalf("recovered operation = %+v, err %v", recovered, err)
	}
	var recoveredSource entity.MemoryRawSource
	if err := db.Where("id = ?", recoverDocID).Take(&recoveredSource).Error; err != nil || !recoveredSource.Visible || recoveredSource.Version != 1 {
		t.Fatalf("recovered source = %+v, err %v", recoveredSource, err)
	}
	var missing entity.MemoryCaptureOperation
	if err := db.Where("id = ?", "op-missing").Take(&missing).Error; err != nil || missing.State != "reserved" || missing.NextCheckAt == nil {
		t.Fatalf("missing doc reservation = %+v, err %v", missing, err)
	}
}

func TestMemoryCaptureRecoveryPreservesHostAndAttribution(t *testing.T) {
	db, svc, eng := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts), "elasticsearch")
	ctx := memoryOwnerCtx()
	recoverID := int64(555101)
	msg := MemoryMessage{
		UserID: "user-1", AgentID: "dsh-agent", SessionID: "s-recover",
		Origin: memorypkg.OriginHook, Host: memorypkg.HostDSH,
		Turns: []MemoryTurn{{UserInput: "recover attribution", AgentResponse: "ok", CreatedAt: "2026-12-24 10:00:00"}},
	}
	doc := buildCapturedRawMessage(recoverID, "mem-1", msg, 4096)
	doc["raw_input_json"] = string(mustJSON(storedRawCapture{MemoryMessage: msg, VectorSize: 4096}))
	recoverDocID := memoryRawSourceID("mem-1", recoverID)
	eng.rows[recoverDocID] = doc
	if err := db.Create(&entity.MemoryCaptureOperation{
		ID: "op-recover-attribution", MemoryID: "mem-1", PayloadHash: "hash", RawID: recoverID, State: "reserved",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.ReconcileRawWrites(ctx, 10); err != nil {
		t.Fatalf("ReconcileRawWrites: %v", err)
	}
	var task entity.MemoryTask
	if err := db.Where("memory_id = ? AND source_id = ?", "mem-1", recoverID).Take(&task).Error; err != nil {
		t.Fatalf("recovered task missing: %v", err)
	}
	if task.State != entity.MemoryTaskStatePending ||
		task.Input["host"] != memorypkg.HostDSH ||
		task.Input["origin"] != memorypkg.OriginHook ||
		task.Input["user_id"] != "user-1" ||
		task.Input["agent_id"] != "dsh-agent" ||
		task.Input["session_id"] != "s-recover" {
		t.Fatalf("recovered task input lost attribution: %+v", task.Input)
	}
}

func TestMemoryRetrieveHostOfflineRawVisibilityAndFactsDisabled(t *testing.T) {
	db, svc, eng := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw), "elasticsearch")
	ctx := memoryOwnerCtx()
	mk := func(key, host, text string) *memorypkg.CaptureRequest {
		return &memorypkg.CaptureRequest{
			IdempotencyKey: key, Host: host, AgentID: host, SessionID: "s-" + host,
			Messages: []memorypkg.Turn{{UserInput: text, AgentResponse: "ok", ConversationAt: "2026-12-24T10:00:00Z"}},
		}
	}
	codex, capErr := svc.SaveMemoryCapture(ctx, "mem-1", mk("batch:scope-codex", memorypkg.HostCodex, "codex alpha"))
	if capErr != nil {
		t.Fatalf("capture codex: %+v", capErr)
	}
	workbuddy, capErr := svc.SaveMemoryCapture(ctx, "mem-1", mk("batch:scope-wb", memorypkg.HostWorkBuddy, "workbuddy beta"))
	if capErr != nil {
		t.Fatalf("capture workbuddy: %+v", capErr)
	}
	bmd25 := "bm25"
	rows, code, err := svc.Retrieve(ctx, "mem-1", MemoryRetrieveRequest{
		Query: "alpha", Types: []string{memorypkg.MessageTypeRaw}, Host: memorypkg.HostCodex, Limit: 10,
		Overrides: MemoryRetrieveOverrides{Arms: &bmd25},
	})
	if err != nil || code != common.CodeSuccess || len(rows) != 1 || memoryRecordIDString(rows[0], 0) != codex.ID {
		t.Fatalf("offline raw keyword host filter rows=%v code=%v err=%v", rows, code, err)
	}
	recent, code, err := svc.Retrieve(ctx, "mem-1", MemoryRetrieveRequest{
		Types: []string{memorypkg.MessageTypeRaw}, Host: memorypkg.HostWorkBuddy, Limit: 10,
	})
	if err != nil || code != common.CodeSuccess || len(recent) != 1 || memoryRecordIDString(recent[0], 0) != workbuddy.ID {
		t.Fatalf("empty-query recent host filter rows=%v code=%v err=%v", recent, code, err)
	}
	// The authoritative Raw visibility ledger hides a withdrawn source even
	// before its search projection catches up.
	codexID, _ := parseMemoryRecordID(codex.ID)
	if err := db.Model(&entity.MemoryRawSource{}).
		Where("id = ?", memoryRawSourceID("mem-1", codexID)).
		Updates(map[string]any{"visible": false, "version": 2}).Error; err != nil {
		t.Fatal(err)
	}
	allRecent, code, err := svc.Retrieve(ctx, "mem-1", MemoryRetrieveRequest{
		Types: []string{memorypkg.MessageTypeRaw}, Limit: 10,
	})
	if err != nil || code != common.CodeSuccess || len(allRecent) != 1 {
		t.Fatalf("ledger-hidden raw remained searchable: rows=%v code=%v err=%v", allRecent, code, err)
	}
	if _, code, err := svc.Retrieve(ctx, "mem-1", MemoryRetrieveRequest{
		Types: []string{memorypkg.MessageTypeRaw}, Limit: 10,
	}); err != nil || code != common.CodeSuccess {
		t.Fatalf("retrieve after ledger hide code=%v err=%v", code, err)
	}
	if _, code, err := svc.Retrieve(ctx, "mem-1", MemoryRetrieveRequest{
		Types: []string{memorypkg.MessageTypeFacts, memorypkg.MessageTypeObservation}, Limit: 10,
	}); err == nil || code != common.CodeConflict || !strings.Contains(err.Error(), "Facts pipeline is disabled") {
		t.Fatalf("facts-disabled retrieve code=%v err=%v", code, err)
	}
	// Hidden hook Raw content is not readable; ordinary memory rows keep the
	// existing content behavior and never expose raw_input_json.
	if _, hiddenErr := svc.GetMessageContent(ctx, "mem-1", codexID); hiddenErr == nil {
		t.Fatal("ledger-hidden raw content was readable")
	}
	ordinaryID := int64(999)
	eng.rows[memoryRawSourceID("mem-1", ordinaryID)] = map[string]any{
		"message_id": ordinaryID, "message_type": "raw", "content": "ordinary content",
		"forget_at": "2026-12-24 10:00:00", "status": true, "raw_input_json": `{"secret":"hidden"}`,
	}
	content, getErr := svc.GetMessageContent(ctx, "mem-1", ordinaryID)
	if getErr != nil || memoryStringParam(content["content"]) != "ordinary content" {
		t.Fatalf("ordinary content read = %v, err %v", content, getErr)
	}
	if _, leaked := content["raw_input_json"]; leaked {
		t.Fatalf("content response leaked raw_input_json: %v", content)
	}
	workID, _ := parseMemoryRecordID(workbuddy.ID)
	content, getErr = svc.GetMessageContent(ctx, "mem-1", workID)
	if getErr != nil || memoryStringParam(content["content"]) == "" {
		t.Fatalf("visible hook content read = %v, err %v", content, getErr)
	}
	if _, leaked := content["raw_input_json"]; leaked {
		t.Fatalf("hook content response leaked raw_input_json: %v", content)
	}
}

func TestMemoryRetrieveVisibleRawPages(t *testing.T) {
	db, svc, eng := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw), "elasticsearch")
	ctx := memoryOwnerCtx()
	for id := int64(1); id <= 4; id++ {
		key := memoryRawSourceID("mem-1", id)
		eng.rows[key] = map[string]any{"message_id": id, "message_type": "raw", "memory_id": "mem-1", "status": true, "content": "meeting " + key, "valid_at": "2026-12-24 10:00:00"}
		if id >= 3 {
			if err := db.Create(&entity.MemoryRawSource{ID: key, MemoryID: "mem-1", RawID: id, Version: 2, Visible: id == 3, Forgotten: id == 3}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	bm25 := "bm25"
	for _, query := range []string{"", "meeting"} {
		for offset, want := range []string{"2", "1", ""} {
			rows, code, err := svc.Retrieve(ctx, "mem-1", MemoryRetrieveRequest{Types: []string{"raw"}, Query: query, Limit: 1, Offset: offset, Overrides: MemoryRetrieveOverrides{Arms: &bm25}})
			if err != nil || code != common.CodeSuccess {
				t.Fatalf("query %q offset %d: %v (%v)", query, offset, err, code)
			}
			if want == "" && len(rows) == 0 {
				continue
			}
			if len(rows) != 1 || memoryRecordIDString(rows[0], 0) != want {
				t.Fatalf("query %q offset %d: expected %q, got %v", query, offset, want, rows)
			}
		}
	}
	result, searchErr := svc.SearchMemoryRecords(ctx, "mem-1", &memorypkg.SearchRequest{Types: []string{"raw"}, Limit: 1})
	if searchErr != nil || len(result.Results) != 1 || result.Results[0].ID != "2" {
		t.Fatalf("recent Raw page: %+v, %v", result, searchErr)
	}
	for _, types := range [][]string{{"raw", "memory_facts", "observation"}, {"observation", "memory_facts", "raw"}} {
		rows, code, err := svc.Retrieve(ctx, "mem-1", MemoryRetrieveRequest{Types: types, Limit: 10})
		if err != nil || code != common.CodeSuccess || len(rows) != 2 {
			t.Fatalf("mixed %v: %v code=%v err=%v", types, rows, code, err)
		}
	}
	if _, code, err := svc.Retrieve(ctx, "mem-1", MemoryRetrieveRequest{Types: []string{"observation", "memory_facts"}}); err == nil || code != common.CodeConflict {
		t.Fatalf("disabled Facts pair: %v %v", code, err)
	}
}

func TestMemoryObservationSourcesOnRetrieveAndRead(t *testing.T) {
	db, svc, eng := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts), "elasticsearch")
	ctx := memoryOwnerCtx()
	eng.rows["mem-1_20"] = map[string]any{"memory_id": "mem-1", "message_id": 20, "message_type": "observation", "status": true, "content": "meeting", "meta": `{"source_ids":[11,12]}`}
	for _, id := range []int64{11, 12} {
		eng.rows[memoryRawSourceID("mem-1", id)] = map[string]any{"memory_id": "mem-1", "message_id": id, "message_type": "memory_facts", "status": true, "source_id": id - 10, "content": "decision"}
	}
	if err := db.Create(&entity.MemoryRawSource{ID: "mem-1_2", MemoryID: "mem-1", RawID: 2, Version: 2, Forgotten: true}).Error; err != nil {
		t.Fatal(err)
	}
	check := func(row map[string]any) {
		t.Helper()
		data, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		var wire struct {
			Sources []memorypkg.ObservationSource `json:"sources"`
		}
		if err := json.Unmarshal(data, &wire); err != nil {
			t.Fatal(err)
		}
		src := wire.Sources
		if len(src) != 2 || src[0].FactID != "11" || src[0].RawID != "1" || src[1].FactID != "12" || src[1].RawID != "" {
			t.Fatalf("unexpected observation: %s", data)
		}
	}
	arms := "bm25"
	for _, q := range []string{"", "meeting"} {
		rows, _, err := svc.Retrieve(ctx, "mem-1", MemoryRetrieveRequest{Types: []string{"memory_facts", "observation"}, Query: q, Limit: 10, Overrides: MemoryRetrieveOverrides{Arms: &arms}})
		if err != nil || len(rows) == 0 {
			t.Fatalf("query %q: %v %v", q, rows, err)
		}
		found := false
		for _, row := range rows {
			if row["message_type"] == "observation" {
				check(row)
				found = true
			}
		}
		if !found {
			t.Fatalf("missing observation in %v", rows)
		}
	}
	row, err := svc.GetMessageContent(ctx, "mem-1", 20)
	if err != nil {
		t.Fatal(err)
	}
	check(row)
}

func TestMemoryRawVisibilityQueryCount(t *testing.T) {
	db, svc, eng := setupMemoryCaptureTest(t, int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts), "elasticsearch")
	ctx := memoryOwnerCtx()
	for id := int64(1); id <= 100; id++ {
		eng.rows[memoryRawSourceID("mem-1", id)] = map[string]any{"memory_id": "mem-1", "message_type": "raw", "message_id": id, "status": true, "content": "meeting"}
		eng.rows[memoryRawSourceID("mem-1", id+100)] = map[string]any{"memory_id": "mem-1", "message_type": "memory_facts", "message_id": id + 100, "status": true, "source_id": id}
		meta, err := json.Marshal(map[string]any{"source_ids": []int64{id + 100}})
		if err != nil {
			t.Fatal(err)
		}
		eng.rows[memoryRawSourceID("mem-1", id+200)] = map[string]any{"memory_id": "mem-1", "message_type": "observation", "message_id": id + 200, "status": true, "meta": string(meta)}
	}
	for _, kind := range []string{"raw", "observation"} {
		for _, limit := range []int{1, 100} {
			capture := &batchSQLCapture{}
			svc.db = db.Session(&gorm.Session{Logger: capture})
			rows, _, err := svc.Retrieve(ctx, "mem-1", MemoryRetrieveRequest{Types: []string{kind}, Limit: limit})
			if err != nil || len(rows) != limit {
				t.Fatalf("%s limit %d: got %d rows, err=%v", kind, limit, len(rows), err)
			}
			var lookups, checks int
			for _, stmt := range capture.sqls {
				if !strings.Contains(stmt, "memory_raw_source") {
					continue
				}
				if strings.Contains(stmt, "sqlite_master") {
					checks++
				} else {
					lookups++
				}
			}
			t.Logf("%s limit %d: %d schema checks, %d ledger reads", kind, limit, checks, lookups)
			if checks > 1 || lookups != 1 {
				t.Fatalf("unexpected ledger queries: %v", capture.sqls)
			}
		}
	}
}
