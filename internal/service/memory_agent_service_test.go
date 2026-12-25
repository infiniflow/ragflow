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
	"ragflow/internal/memoryagent"
	"ragflow/internal/permission"
)

// agentTestDocEngine is a minimal in-memory engine covering the capture and
// read paths. It stores rows by id and applies simple filters so unit tests do
// not need external services.
type agentTestDocEngine struct {
	fakeChatDocEngine
	mu            sync.Mutex
	engineType    string
	rows          map[string]map[string]interface{}
	storeSizes    []int
	failStoreSize bool
	updates       []map[string]interface{}
	createdStores []string
}

func newAgentTestDocEngine(engineType string) *agentTestDocEngine {
	return &agentTestDocEngine{engineType: engineType, rows: map[string]map[string]interface{}{}}
}

func (e *agentTestDocEngine) GetType() string { return e.engineType }

func (e *agentTestDocEngine) CreateChunkStore(_ context.Context, baseName, _ string, vectorSize int, _, _ string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.failStoreSize && vectorSize <= 0 {
		return context.DeadlineExceeded
	}
	e.storeSizes = append(e.storeSizes, vectorSize)
	e.createdStores = append(e.createdStores, baseName)
	return nil
}

func (e *agentTestDocEngine) InsertChunks(_ context.Context, chunks []map[string]interface{}, _, _ string, _ string) ([]string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, chunk := range chunks {
		copyRow := cloneAgentTestRow(chunk)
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

func (e *agentTestDocEngine) GetChunk(_ context.Context, _ string, chunkID string, _ []string) (interface{}, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	row := e.rows[chunkID]
	if row == nil {
		return nil, enginetypes.ErrDocumentNotFound
	}
	return cloneAgentTestRow(row), nil
}

func (e *agentTestDocEngine) UpdateChunks(_ context.Context, condition map[string]interface{}, newValue map[string]interface{}, _, _ string) error {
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

func (e *agentTestDocEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var rows []map[string]interface{}
	for _, row := range e.rows {
		if !matchAgentTestFilter(row, req.Filter) {
			continue
		}
		rows = append(rows, cloneAgentTestRow(row))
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
	return &enginetypes.SearchResult{Chunks: rows, Total: int64(len(rows))}, nil
}

func matchAgentTestFilter(row map[string]interface{}, filter map[string]interface{}) bool {
	if filter == nil {
		return true
	}
	for key, want := range filter {
		switch key {
		case "must_not":
			continue
		case "memory_id", "message_type", "host", "agent_id", "session_id", "user_id":
			switch values := want.(type) {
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
			if !memoryAgentRowVisible(row) {
				return false
			}
		}
	}
	if strings.TrimSpace(memoryStringParam(row["forget_at"])) != "" {
		return false
	}
	return true
}

func TestAgentCaptureServerRedactionAttributionAndSearchFilters(t *testing.T) {
	db, svc, eng := setupAgentCaptureTest(t, int64(dao.MemoryTypeRaw), "elasticsearch")
	ctx := agentOwnerCtx()
	base := func(key, host, agentID, sessionID, text string) *memoryagent.CaptureRequest {
		return &memoryagent.CaptureRequest{
			IdempotencyKey: key, Host: host, AgentID: agentID, SessionID: sessionID,
			Messages: []memoryagent.Turn{{
				UserInput:      text + " https://bucket.example/object?X-Amz-Signature=abcdef data:text/plain;base64,QUJDRA==",
				AgentResponse:  "answer password=supersecretvalue",
				ConversationAt: "2026-12-24T10:00:00Z",
				Progress:       []string{"progress sk-supersecretkey1234567890"},
				Execution: []memoryagent.ExecutionItem{{
					Type: "test", Command: "go test", Status: "completed",
					Output: "https://bucket.example/object?X-Amz-Signature=abcdef data:text/plain;base64,QUJDRA==",
				}},
				Attachments: []memoryagent.Attachment{{Count: 1, Filename: "shot.png", Note: "api_key=supersecretnote"}},
			}},
		}
	}
	mismatch := base("batch:mismatch", "codex", "codex", "s1", "hello")
	mismatch.UserID = "someone-else"
	if _, err := svc.SaveAgentCapture(ctx, "mem-1", mismatch); err == nil || err.Code != memoryagent.ErrAccessDenied {
		t.Fatalf("mismatched attribution error = %+v", err)
	}
	if _, err := svc.SaveAgentCapture(ctx, "mem-1", base("batch:r1", "codex", "codex-agent", "s-codex", "codex raw")); err != nil {
		t.Fatalf("capture codex: %+v", err)
	}
	if _, err := svc.SaveAgentCapture(ctx, "mem-1", base("batch:r2", "workbuddy", "wb-agent", "s-wb", "workbuddy raw")); err != nil {
		t.Fatalf("capture workbuddy: %+v", err)
	}
	for id, row := range eng.rows {
		serialized, _ := json.Marshal(row)
		for _, secret := range []string{"supersecretvalue", "supersecretkey1234567890", "supersecretnote", "X-Amz-Signature=abcdef", "data:text/plain;base64"} {
			if strings.Contains(string(serialized), secret) {
				t.Fatalf("row %s leaked %q: %s", id, secret, serialized)
			}
		}
		if !strings.Contains(string(serialized), memoryagent.RedactedPlaceholder) {
			t.Fatalf("row %s missing redaction marker: %s", id, serialized)
		}
	}
	search := func(req memoryagent.SearchRequest) []string {
		req.Scope = memoryagent.ScopeRaw
		res, err := svc.SearchAgentMemory(ctx, "mem-1", &req)
		if err != nil {
			t.Fatalf("search %+v: %+v", req, err)
		}
		var out []string
		for _, item := range res.Results {
			out = append(out, item.ID)
		}
		return out
	}
	if got := search(memoryagent.SearchRequest{Host: "codex", Limit: 10}); len(got) != 1 {
		t.Fatalf("host filter results = %v", got)
	}
	if got := search(memoryagent.SearchRequest{AgentID: "wb-agent", Limit: 10}); len(got) != 1 {
		t.Fatalf("agent filter results = %v", got)
	}
	if got := search(memoryagent.SearchRequest{SessionID: "s-codex", Limit: 10}); len(got) != 1 {
		t.Fatalf("session filter results = %v", got)
	}
	if got := search(memoryagent.SearchRequest{SessionID: "missing", Limit: 10}); len(got) != 0 {
		t.Fatalf("missing session filter results = %v", got)
	}
	_ = db
}

func cloneAgentTestRow(row map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(row))
	for k, v := range row {
		out[k] = v
	}
	return out
}

func setupAgentCaptureTest(t *testing.T, memoryType int64, engineType string) (*gorm.DB, *MemoryService, *agentTestDocEngine) {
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
	eng := newAgentTestDocEngine(engineType)
	svc := NewMemoryService(db, eng)
	return db, svc, eng
}

func agentOwnerCtx() context.Context {
	return permission.WithIdentity(context.Background(), "user-1", "user-1")
}

func TestAgentCapturePersistsRawWithoutModelAndIsIdempotent(t *testing.T) {
	db, svc, eng := setupAgentCaptureTest(t, int64(dao.MemoryTypeRaw), "elasticsearch")
	ctx := agentOwnerCtx()
	req := &memoryagent.CaptureRequest{
		IdempotencyKey: "batch:test-1",
		Host:           memoryagent.HostCodex,
		AgentID:        "codex",
		SessionID:      "session-1",
		Messages: []memoryagent.Turn{{
			UserInput: "run tests", ConversationAt: "2026-12-24T10:00:00+08:00",
			AgentResponse: "tests pass",
			Execution: []memoryagent.ExecutionItem{
				{Type: "test", Command: "go test ./...", Status: "completed"},
				{Type: "read", Path: "a.go"},
			},
			Attachments: []memoryagent.Attachment{{Count: 1, Filename: "diagram.png", MimeType: "image/png"}},
		}},
	}
	receipt, err := svc.SaveAgentCapture(ctx, "mem-1", req)
	if err != nil {
		t.Fatalf("SaveAgentCapture: %+v", err)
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
	rawID, _ := parseMemoryAgentMessageID(receipt.ID)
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
	again, err := svc.SaveAgentCapture(ctx, "mem-1", req)
	if err != nil || again.ID != receipt.ID || !again.Deduplicated {
		t.Fatalf("replay = %+v, err %+v", again, err)
	}
	// Same key different payload is a conflict.
	conflict := *req
	conflict.Messages = append([]memoryagent.Turn(nil), req.Messages...)
	conflict.Messages[0].AgentResponse = "different"
	if _, err := svc.SaveAgentCapture(ctx, "mem-1", &conflict); err == nil || err.Code != memoryagent.ErrIdempotency {
		t.Fatalf("conflict err = %+v", err)
	}
	// New key saves a new raw id.
	other := *req
	other.IdempotencyKey = "batch:test-2"
	receipt2, err := svc.SaveAgentCapture(ctx, "mem-1", &other)
	if err != nil || receipt2.ID == receipt.ID {
		t.Fatalf("second receipt = %+v, err %+v", receipt2, err)
	}

	// Agent raw search works offline and browse returns newest first.
	resp, sErr := svc.SearchAgentMemory(ctx, "mem-1", &memoryagent.SearchRequest{Scope: memoryagent.ScopeRaw, Query: "tests", Limit: 10, PreviewChars: 20})
	if sErr != nil || len(resp.Results) != 2 || resp.Results[0].ID == "" || !resp.Results[0].Truncated {
		t.Fatalf("raw search = %+v, err %+v", resp, sErr)
	}
	browse, sErr := svc.SearchAgentMemory(ctx, "mem-1", &memoryagent.SearchRequest{Query: "", Limit: 10, PreviewChars: 1000})
	if sErr != nil || len(browse.Results) != 2 || browse.Results[0].Truncated || (browse.Results[0].ID != receipt.ID && browse.Results[0].ID != receipt2.ID) {
		t.Fatalf("raw browse = %+v, err %+v", browse, sErr)
	}
	// Default scope for a Raw-only memory is raw.
	def, sErr := svc.SearchAgentMemory(ctx, "mem-1", &memoryagent.SearchRequest{Query: "", Limit: 10})
	if sErr != nil || def.Results[0].Type != "raw" {
		t.Fatalf("raw default = %+v, err %+v", def, sErr)
	}
	decodedEmpty, decodeErr := memoryagent.DecodeSearchRequest([]byte(`{}`), false)
	if decodeErr != nil {
		t.Fatalf("decode empty search: %+v", decodeErr)
	}
	defDecoded, sErr := svc.SearchAgentMemory(ctx, "mem-1", decodedEmpty)
	if sErr != nil || defDecoded.Results[0].Type != "raw" {
		t.Fatalf("raw default decoded = %+v, err %+v", defDecoded, sErr)
	}
	// Explicit facts scope is disabled.
	if _, sErr := svc.SearchAgentMemory(ctx, "mem-1", &memoryagent.SearchRequest{Scope: memoryagent.ScopeFacts}); sErr == nil || sErr.Code != memoryagent.ErrPipelineDisabled {
		t.Fatalf("facts scope err = %+v", sErr)
	}
	// Detail readback checks the source ledger.
	rec, gErr := svc.GetAgentMemoryMessage(ctx, "mem-1", receipt.ID)
	if gErr != nil || rec.Type != "raw" || !strings.Contains(rec.Content, "run tests") {
		t.Fatalf("get = %+v, err %+v", rec, gErr)
	}
}

func TestAgentCaptureFactsTaskVisibilityLedgerAndFailClosed(t *testing.T) {
	db, svc, eng := setupAgentCaptureTest(t, int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts), "elasticsearch")
	ctx := agentOwnerCtx()
	req := &memoryagent.CaptureRequest{
		IdempotencyKey: "batch:facts", Host: memoryagent.HostDSH, AgentID: "dsh", SessionID: "s-1",
		Messages: []memoryagent.Turn{{
			UserInput: "deploy", ConversationAt: "2026-12-24T11:00:00Z", AgentResponse: "done",
			TurnStatus: memoryagent.TurnStatusInterrupted,
			Execution:  []memoryagent.ExecutionItem{{Type: "test", Command: "go test", Status: "failed", Error: "boom"}},
		}},
	}
	// An interrupted turn without a response is invalid if it has no response
	// only when interrupted; this one declares a response, so switch to a normal
	// completed turn for this capture.
	req.Messages[0].TurnStatus = ""
	receipt, err := svc.SaveAgentCapture(ctx, "mem-1", req)
	if err != nil {
		t.Fatalf("SaveAgentCapture: %+v", err)
	}
	var task entity.MemoryTask
	if err := db.Where("memory_id = ?", "mem-1").Take(&task).Error; err != nil {
		t.Fatalf("extraction task missing: %v", err)
	}
	if task.State != entity.MemoryTaskStatePending || task.Input["raw_source"] != true || memoryFloatParam(task.Input["source_version"], 0) != 1 {
		t.Fatalf("task = %+v input=%+v", task, task.Input)
	}

	rawID, _ := parseMemoryAgentMessageID(receipt.ID)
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
	if _, err := svc.GetAgentMemoryMessage(ctx, "mem-1", receipt.ID); err == nil || err.Code != memoryagent.ErrNotFound {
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

func TestAgentCaptureRejectsEngineWithoutAsyncRawAndChecksAccess(t *testing.T) {
	_, svc, _ := setupAgentCaptureTest(t, int64(dao.MemoryTypeRaw), "infinity")
	req := &memoryagent.CaptureRequest{IdempotencyKey: "k1", Host: "codex", AgentID: "a", SessionID: "s", Messages: []memoryagent.Turn{{UserInput: "x", AgentResponse: "y", ConversationAt: "2026-12-24T10:00:00Z"}}}
	// Infinity is supported; a foreign identity is denied.
	foreign := permission.WithIdentity(context.Background(), "user-2", "tenant-1")
	if _, err := svc.SaveAgentCapture(foreign, "mem-1", req); err == nil || err.Code == "" {
		t.Fatalf("foreign access err = %+v", err)
	}
	svc2 := NewMemoryService(svc.db, newAgentTestDocEngine("fake"))
	if _, err := svc2.SaveAgentCapture(agentOwnerCtx(), "mem-1", req); err == nil || err.Code != memoryagent.ErrUnavailable {
		t.Fatalf("unsupported engine err = %+v", err)
	}
}

func TestAgentRawVectorSizeOfflineResolution(t *testing.T) {
	_, svc, _ := setupAgentCaptureTest(t, int64(dao.MemoryTypeRaw), "elasticsearch")
	var mem entity.Memory
	if err := svc.db.Where("id = ?", "mem-1").Take(&mem).Error; err != nil {
		t.Fatal(err)
	}
	size, err := svc.resolveRawVectorSize(agentOwnerCtx(), &mem)
	if err != nil || size <= 0 {
		t.Fatalf("vector size = %d, err %v", size, err)
	}
	if _, err := rawVectorSize(&models.ModelInfo{}); err == nil {
		t.Fatal("empty catalog accepted")
	}
}

var _ = json.Marshal

func TestAgentCaptureFactsExtractionFromRawSource(t *testing.T) {
	t.Setenv("ALLOW_ANY_HOST", "1")
	db, svc, eng := setupAgentCaptureTest(t, int64(dao.MemoryTypeRaw|dao.MemoryTypeFacts), "elasticsearch")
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
	ctx := agentOwnerCtx()
	req := &memoryagent.CaptureRequest{
		IdempotencyKey: "batch:extract", Host: "codex", AgentID: "codex", SessionID: "s-extract",
		Messages: []memoryagent.Turn{{
			UserInput:      "We decided to move the launch to Kyoto in April. Temporarily read secret.go.",
			ConversationAt: "2026-12-24T10:00:00+08:00", AgentResponse: "Recorded.",
			Execution:   []memoryagent.ExecutionItem{{Type: "read", Path: "secret.go"}, {Type: "test", Command: "go test ./...", Status: "completed"}},
			Attachments: []memoryagent.Attachment{{Filename: "plan.png", MimeType: "image/png", Count: 1}},
		}},
	}
	receipt, err := svc.SaveAgentCapture(ctx, "mem-1", req)
	if err != nil {
		t.Fatalf("SaveAgentCapture: %+v", err)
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
	res, agentErr := svc.SearchAgentMemory(ctx, "mem-1", &memoryagent.SearchRequest{Query: "", Limit: 10, PreviewChars: 200})
	if agentErr != nil {
		t.Fatalf("facts default search: %+v", agentErr)
	}
	foundType := false
	for _, item := range res.Results {
		if item.Type == memoryagent.RecordTypeFact || item.Type == memoryagent.RecordTypeObservation {
			foundType = true
		}
	}
	if !foundType {
		t.Fatalf("facts default search returned no fact rows: %+v (receipt=%s)", res, receipt.ID)
	}
}

func TestAgentRawVectorReconcileSuccessRetryAndReservedRecovery(t *testing.T) {
	t.Setenv("ALLOW_ANY_HOST", "1")
	db, svc, eng := setupAgentCaptureTest(t, int64(dao.MemoryTypeRaw), "elasticsearch")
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
	ctx := agentOwnerCtx()
	mkReq := func(key, text string) *memoryagent.CaptureRequest {
		return &memoryagent.CaptureRequest{
			IdempotencyKey: key, Host: "codex", AgentID: "codex", SessionID: "s-vector",
			Messages: []memoryagent.Turn{{UserInput: text, AgentResponse: "ok", ConversationAt: "2026-12-24T10:00:00Z"}},
		}
	}
	first, err := svc.SaveAgentCapture(ctx, "mem-1", mkReq("batch:vec-1", "first vector turn Kyoto"))
	if err != nil {
		t.Fatalf("capture first: %+v", err)
	}
	firstID, _ := parseMemoryAgentMessageID(first.ID)
	firstDocID := memoryRawSourceID("mem-1", firstID)
	firstRow := cloneAgentTestRow(eng.rows[firstDocID])
	if err := svc.ReconcileRawVectors(ctx, 10); err != nil {
		t.Fatalf("ReconcileRawVectors success: %v", err)
	}
	var source entity.MemoryRawSource
	if err := db.Where("id = ?", firstDocID).Take(&source).Error; err != nil || !source.VectorReady || source.VectorSize != 4096 {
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
	second, err := svc.SaveAgentCapture(ctx, "mem-1", mkReq("batch:vec-2", "second vector turn"))
	if err != nil {
		t.Fatalf("capture second: %+v", err)
	}
	secondID, _ := parseMemoryAgentMessageID(second.ID)
	secondDocID := memoryRawSourceID("mem-1", secondID)
	if err := svc.ReconcileRawVectors(ctx, 10); err == nil {
		t.Fatal("failing embedding endpoint did not surface reconciliation error")
	}
	var retrySource entity.MemoryRawSource
	if err := db.Where("id = ?", secondDocID).Take(&retrySource).Error; err != nil || retrySource.VectorReady || retrySource.NextVectorRetryAt == nil {
		t.Fatalf("retry source = %+v, err %v", retrySource, err)
	}
	rec, getErr := svc.GetAgentMemoryMessage(ctx, "mem-1", second.ID)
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
	validAt := "2026-12-24 10:00:00"
	if err := db.Create(&entity.MemoryCaptureOperation{
		ID: "op-recover", MemoryID: "mem-1", TenantID: "user-1", PrincipalID: "user-1",
		PayloadHash: "hash", RawID: recoverID, UserID: "user-1", AgentID: "codex",
		SessionID: "s-recover", Host: "codex", ValidAt: validAt, Origin: "hook", State: "reserved",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.MemoryCaptureOperation{
		ID: "op-missing", MemoryID: "mem-1", TenantID: "user-1", PrincipalID: "user-1",
		PayloadHash: "hash2", RawID: 555002, UserID: "user-1", AgentID: "codex",
		SessionID: "s-missing", Host: "codex", ValidAt: validAt, Origin: "hook", State: "reserved",
	}).Error; err != nil {
		t.Fatal(err)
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
