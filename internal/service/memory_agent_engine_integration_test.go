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

//go:build integration

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/engine/infinity"
	"ragflow/internal/engine/opensearch"
	"ragflow/internal/entity"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/memoryagent"
	"ragflow/internal/permission"
	"ragflow/internal/server/config"
	"ragflow/internal/testutil"
)

// TestAgentMemoryCaptureAcrossEngines exercises the real capture write path,
// offline Raw keyword search/readback, asynchronous vector backfill with the
// same Raw document ID, visibility withdrawal, and fail-closed extraction task
// handling against MySQL plus Elasticsearch, OpenSearch and Infinity.
//
// Required environment:
//
//	RAGFLOW_TEST_MYSQL_DSN='user:pass@tcp(host:3306)/?charset=utf8mb4&parseTime=True&loc=Local'
//	ES_TEST=1 ES_HOST=http://host:9200 ES_USERNAME=... ES_PASSWORD=...
//	OS_TEST=1 OS_HOST=http://host:9201 OS_USERNAME=... OS_PASSWORD=...
//	RAGFLOW_INFINITY_URI=host:23817
//
// Each available engine runs in its own subtest and uses a disposable MySQL
// schema plus a unique tenant/index prefix.
func TestAgentMemoryCaptureAcrossEngines(t *testing.T) {
	dsn := os.Getenv("RAGFLOW_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set RAGFLOW_TEST_MYSQL_DSN (and ES_TEST/OS_TEST/RAGFLOW_INFINITY_URI) to run real engine fixtures")
	}
	type engineCase struct {
		name      string
		available func() bool
		open      func(t *testing.T, ctx context.Context) engine.DocEngine
	}
	cases := []engineCase{
		{
			name:      "elasticsearch",
			available: func() bool { return os.Getenv("ES_TEST") == "1" },
			open: func(t *testing.T, ctx context.Context) engine.DocEngine {
				hosts := envOr("ES_HOST", "http://localhost:1200")
				eng, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{
					Hosts: hosts, Username: envOr("ES_USERNAME", "elastic"), Password: envOr("ES_PASSWORD", "infini_rag_flow"),
				})
				if err != nil {
					t.Fatalf("connect Elasticsearch: %v", err)
				}
				return eng
			},
		},
		{
			name:      "opensearch",
			available: func() bool { return os.Getenv("OS_TEST") == "1" },
			open: func(t *testing.T, ctx context.Context) engine.DocEngine {
				hosts := envOr("OS_HOST", envOr("OS_HOSTS", "http://localhost:1201"))
				eng, err := opensearch.NewEngine(ctx, config.OpenSearchConfig{
					Hosts: hosts, Username: envOr("OS_USERNAME", "admin"), Password: envOr("OS_PASSWORD", "infini_rag_flow_OS_01"),
				})
				if err != nil {
					t.Fatalf("connect OpenSearch: %v", err)
				}
				return eng
			},
		},
		{
			name:      "infinity",
			available: func() bool { return strings.TrimSpace(os.Getenv("RAGFLOW_INFINITY_URI")) != "" },
			open: func(t *testing.T, ctx context.Context) engine.DocEngine {
				eng, err := infinity.NewEngine(ctx, config.InfinityConfig{URI: os.Getenv("RAGFLOW_INFINITY_URI"), DBName: "default_db", PostgresPort: 5432})
				if err != nil {
					t.Fatalf("connect Infinity: %v", err)
				}
				return eng
			},
		},
	}
	ran := false
	for _, tc := range cases {
		if !tc.available() {
			continue
		}
		ran = true
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
			defer cancel()
			runAgentMemoryEngineFixture(t, ctx, dsn, tc.name, tc.open(t, ctx))
		})
	}
	if !ran {
		t.Skip("no engine enabled; set ES_TEST=1, OS_TEST=1, or RAGFLOW_INFINITY_URI")
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func openAgentIntegrationMySQL(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("invalid RAGFLOW_TEST_MYSQL_DSN: %v", err)
	}
	open := func(name string) *gorm.DB {
		c := *cfg
		c.DBName = name
		c.ParseTime = true
		db, err := gorm.Open(mysql.Open(c.FormatDSN()), &gorm.Config{Logger: testutil.NewDBLogger()})
		if err != nil {
			t.Fatalf("connect MySQL database %q: %v", name, err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })
		return db
	}
	admin := open("")
	name := fmt.Sprintf("agent_memory_it_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP DATABASE " + name).Error; err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})
	db := open(name)
	if err := db.AutoMigrate(
		&entity.User{}, &entity.UserTenant{},
		&entity.Memory{}, &entity.Task{}, &entity.MemoryTask{}, &entity.MemoryConsolidation{},
		&entity.MemoryCaptureOperation{}, &entity.MemoryRawSource{},
		&entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{},
	); err != nil {
		t.Fatalf("migrate integration schema: %v", err)
	}
	previous := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previous })
	return db
}

func agentEmbeddingServer(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Input) == 0 {
			req.Input = []string{""}
		}
		data := make([]map[string]any, 0, len(req.Input))
		for i := range req.Input {
			vec := make([]float64, 4096)
			vec[0] = 0.25
			vec[1] = float64(i)
			data = append(data, map[string]any{"object": "embedding", "index": i, "embedding": vec})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "embed-test", "object": "list", "model": "Qwen/Qwen3-VL-Embedding-8B",
			"data": data, "usage": map[string]any{"prompt_tokens": 1, "total_tokens": 1},
		})
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

func runAgentMemoryEngineFixture(t *testing.T, ctx context.Context, dsn, engineName string, docEngine engine.DocEngine) {
	t.Helper()
	t.Setenv("ALLOW_ANY_HOST", "1")
	if err := docEngine.Ping(ctx); err != nil {
		t.Fatalf("%s ping: %v", engineName, err)
	}
	t.Cleanup(func() { _ = docEngine.Close() })
	db := openAgentIntegrationMySQL(t, dsn)

	embedServer, embedCalls := agentEmbeddingServer(t)
	tenant := fmt.Sprintf("agent%x", time.Now().UnixNano())
	userID := tenant
	for _, row := range []any{
		&entity.TenantModelProvider{ID: "prov-it", UserID: userID, TenantID: tenant, ProviderName: "SILICONFLOW"},
		&entity.TenantModelInstance{ID: "inst-it", InstanceName: "default", ProviderID: "prov-it", APIKey: "test", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, embedServer.URL+"/v1")},
		&entity.TenantModel{ID: "model-it", ModelName: "Qwen/Qwen3-VL-Embedding-8B", ProviderID: "prov-it", InstanceID: "inst-it", ModelType: int(entity.ModelTypeEmbedding), Status: "active"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed model fixture: %v", err)
		}
	}
	rawMemoryID := "mem-raw-" + engineName
	factsMemoryID := "mem-facts-" + engineName
	for _, mem := range []*entity.Memory{
		{ID: rawMemoryID, Name: "raw", UserID: userID, TenantID: tenant, MemoryType: int64(dao.MemoryTypeRaw), StorageType: "table", EmbdID: "Qwen/Qwen3-VL-Embedding-8B@default@SILICONFLOW", LLMID: "llm", Permissions: "me", ForgettingPolicy: "FIFO"},
		{ID: factsMemoryID, Name: "facts", UserID: userID, TenantID: tenant, MemoryType: int64(dao.MemoryTypeRaw | dao.MemoryTypeFacts), StorageType: "table", EmbdID: "Qwen/Qwen3-VL-Embedding-8B@default@SILICONFLOW", LLMID: "llm", Permissions: "me", ForgettingPolicy: "FIFO"},
	} {
		if err := db.Create(mem).Error; err != nil {
			t.Fatalf("seed memory: %v", err)
		}
	}
	indexName := MemoryIndexName(tenant)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_ = docEngine.DropChunkStore(cleanupCtx, indexName, rawMemoryID)
		_ = docEngine.DropChunkStore(cleanupCtx, indexName, factsMemoryID)
	})
	svc := NewMemoryService(db, docEngine)
	authCtx := permission.WithIdentity(ctx, userID, tenant)

	request := &memoryagent.CaptureRequest{
		IdempotencyKey: "batch:engine-fixture",
		Host:           memoryagent.HostCodex,
		UserID:         userID,
		AgentID:        "codex",
		SessionID:      "engine-session",
		Messages: []memoryagent.Turn{{
			UserInput:      "We decided to move the launch to Kyoto in April. Temporarily read internal/secret.go and search for TODO.",
			ConversationAt: "2026-12-24T10:00:00+08:00",
			AgentResponse:  "Recorded the launch decision.",
			Execution: []memoryagent.ExecutionItem{
				{Type: "read", Path: "internal/secret.go"},
				{Type: "test", Command: "go test ./internal/service/...", Status: "completed"},
			},
			Attachments: []memoryagent.Attachment{{Count: 1, Filename: "plan.png", MimeType: "image/png"}},
		}},
	}
	rawReceipt, agentErr := svc.SaveAgentCapture(authCtx, rawMemoryID, request)
	if agentErr != nil {
		t.Fatalf("SaveAgentCapture raw: %+v", agentErr)
	}
	rawID, _ := parseMemoryAgentMessageID(rawReceipt.ID)
	rawDocID := memoryRawSourceID(rawMemoryID, rawID)
	row, err := docEngine.GetChunk(ctx, indexName, rawDocID, []string{rawMemoryID})
	if err != nil {
		t.Fatalf("read raw from engine: %v", err)
	}
	rawRow, ok := row.(map[string]interface{})
	if !ok || !strings.Contains(memoryStringParam(rawRow["content"]), "Kyoto") || memoryStringParam(rawRow["raw_input_json"]) == "" {
		t.Fatalf("raw engine row = %+v", row)
	}
	if memoryStringParam(rawRow["origin"]) != "hook" {
		t.Fatalf("raw origin = %q", memoryStringParam(rawRow["origin"]))
	}
	var rawTaskCount int64
	db.Model(&entity.MemoryTask{}).Where("memory_id = ?", rawMemoryID).Count(&rawTaskCount)
	if rawTaskCount != 0 {
		t.Fatalf("Raw-only capture created %d facts task(s)", rawTaskCount)
	}

	_, agentErr = svc.SaveAgentCapture(authCtx, factsMemoryID, request)
	if agentErr != nil {
		t.Fatalf("SaveAgentCapture facts: %+v", agentErr)
	}
	var factsTask entity.MemoryTask
	if err := db.Where("memory_id = ?", factsMemoryID).Take(&factsTask).Error; err != nil {
		t.Fatalf("facts task missing: %v", err)
	}
	if factsTask.State != entity.MemoryTaskStatePending || factsTask.Input["raw_source"] != true {
		t.Fatalf("facts task = %+v input=%+v", factsTask, factsTask.Input)
	}
	// With the compiler wired, extraction resumes from the durable Raw source.
	chat := &memoryCompileTestChat{reply: `{"items":[{"name":"The team decided to move the launch to Kyoto in April 2026.","description":"We decided to move the launch to Kyoto in April.","fact_type":"world","fact_kind":"event","occurred_start":"2026-04-01","occurred_end":"2026-04-30","entities":["team","Kyoto","launch"]}]}`}
	kccommon.SetDepsResolver(func(context.Context, string, string, string) (kccommon.Deps, error) {
		return kccommon.Deps{Chat: chat, Embed: memoryCompileTestEmbedder{}}, nil
	})
	t.Cleanup(func() { kccommon.SetDepsResolver(nil) })
	msgSvc := NewMemoryMessageService(svc)
	msgSvc.taskPublisher = &recordingTaskPublisher{}
	if disposition, runErr := msgSvc.HandleSaveToMemoryTask(authCtx, factsTask.TaskID, "worker-engine"); runErr != nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("extract facts task: disposition=%v err=%v", disposition, runErr)
	}
	var completedFactTask entity.MemoryTask
	if err := db.Where("task_id = ?", factsTask.TaskID).Take(&completedFactTask).Error; err != nil || completedFactTask.State != entity.MemoryTaskStateCompleted {
		t.Fatalf("completed facts task = %+v, err %v", completedFactTask, err)
	}
	factsSearch, agentErr := svc.SearchAgentMemory(authCtx, factsMemoryID, &memoryagent.SearchRequest{Query: "", Limit: 10, PreviewChars: 200})
	if agentErr != nil {
		t.Fatalf("default facts search: %+v", agentErr)
	}
	foundFact := false
	for _, item := range factsSearch.Results {
		if item.Type == memoryagent.RecordTypeFact || item.Type == memoryagent.RecordTypeObservation {
			foundFact = true
		}
	}
	if !foundFact {
		t.Fatalf("default facts search returned no extracted records: %+v", factsSearch)
	}

	// Offline keyword search and recent browse need no embedding call.
	search, agentErr := svc.SearchAgentMemory(authCtx, rawMemoryID, &memoryagent.SearchRequest{Scope: memoryagent.ScopeRaw, Query: "Kyoto", Limit: 5, PreviewChars: 100})
	if agentErr != nil || len(search.Results) != 1 || search.Results[0].ID != rawReceipt.ID || search.Results[0].Origin != "hook" {
		t.Fatalf("raw keyword search = %+v, err %+v", search, agentErr)
	}
	browse, agentErr := svc.SearchAgentMemory(authCtx, rawMemoryID, &memoryagent.SearchRequest{Query: "", Limit: 5, PreviewChars: 500})
	if agentErr != nil || len(browse.Results) != 1 || browse.Results[0].ID != rawReceipt.ID {
		t.Fatalf("raw browse = %+v, err %+v", browse, agentErr)
	}
	rec, agentErr := svc.GetAgentMemoryMessage(authCtx, rawMemoryID, rawReceipt.ID)
	if agentErr != nil || rec.ID != rawReceipt.ID || !strings.Contains(rec.Content, "go test ./internal/service/...") {
		t.Fatalf("raw detail = %+v, err %+v", rec, agentErr)
	}

	// Asynchronous vector backfill fills the existing document in place.
	if err := svc.ReconcileRawVectors(ctx, 10); err != nil {
		t.Fatalf("ReconcileRawVectors: %v", err)
	}
	var rawSource entity.MemoryRawSource
	if err := db.Where("id = ?", rawDocID).Take(&rawSource).Error; err != nil {
		t.Fatal(err)
	}
	if !rawSource.VectorReady || rawSource.VectorSize != 4096 {
		t.Fatalf("raw source after vector reconciliation = %+v", rawSource)
	}
	if *embedCalls == 0 {
		t.Fatal("embedding server was never called")
	}
	rowAfter, err := docEngine.GetChunk(ctx, indexName, rawDocID, []string{rawMemoryID})
	if err != nil {
		t.Fatalf("read raw after vector fill: %v", err)
	}
	rawAfter, _ := rowAfter.(map[string]interface{})
	if memoryStringParam(rawAfter["content"]) != memoryStringParam(rawRow["content"]) {
		t.Fatal("vector backfill replaced the raw document content")
	}
	searchAfter, agentErr := svc.SearchAgentMemory(authCtx, rawMemoryID, &memoryagent.SearchRequest{Scope: memoryagent.ScopeRaw, Query: "Kyoto", Limit: 5})
	if agentErr != nil || len(searchAfter.Results) != 1 || searchAfter.Results[0].ID != rawReceipt.ID {
		t.Fatalf("search after vector fill = %+v, err %+v", searchAfter, agentErr)
	}

	// Withdrawal is authoritative: detail disappears, search excludes it, and
	// an old extraction task fails closed without calling any model.
	withdrawReq := *request
	withdrawReq.IdempotencyKey = "batch:engine-withdraw"
	withdrawReq.Messages = append([]memoryagent.Turn(nil), request.Messages...)
	withdrawReq.Messages[0].UserInput = "withdraw me: temporary merge plan"
	withdrawReceipt, agentErr := svc.SaveAgentCapture(authCtx, factsMemoryID, &withdrawReq)
	if agentErr != nil {
		t.Fatalf("SaveAgentCapture withdraw: %+v", agentErr)
	}
	factsRawID, _ := parseMemoryAgentMessageID(withdrawReceipt.ID)
	var withdrawTask entity.MemoryTask
	if err := db.Where("memory_id = ? AND source_id = ?", factsMemoryID, factsRawID).Take(&withdrawTask).Error; err != nil {
		t.Fatalf("withdraw task missing: %v", err)
	}
	if err := svc.ForgetMessage(authCtx, factsMemoryID, factsRawID); err != nil {
		t.Fatalf("ForgetMessage: %v", err)
	}
	if _, agentErr := svc.GetAgentMemoryMessage(authCtx, factsMemoryID, withdrawReceipt.ID); agentErr == nil || agentErr.Code != memoryagent.ErrNotFound {
		t.Fatalf("forgotten detail err = %+v", agentErr)
	}
	if err := svc.ForgetMessage(authCtx, rawMemoryID, rawID); err != nil {
		t.Fatalf("ForgetMessage raw: %v", err)
	}
	forgottenSearch, agentErr := svc.SearchAgentMemory(authCtx, rawMemoryID, &memoryagent.SearchRequest{Scope: memoryagent.ScopeRaw, Query: "Kyoto", Limit: 5})
	if agentErr != nil || len(forgottenSearch.Results) != 0 {
		t.Fatalf("forgotten raw still searchable: %+v, err %+v", forgottenSearch, agentErr)
	}
	if _, err := msgSvc.HandleSaveToMemoryTask(authCtx, withdrawTask.TaskID, "worker-engine-withdraw"); err == nil {
		t.Fatal("withdrawn source task unexpectedly succeeded")
	}
	var failed entity.MemoryTask
	if err := db.Where("task_id = ?", withdrawTask.TaskID).Take(&failed).Error; err != nil {
		t.Fatal(err)
	}
	if failed.State != entity.MemoryTaskStateFailed {
		t.Fatalf("withdrawn task state = %s (%s)", failed.State, failed.LastError)
	}
	var sourceFacts entity.MemoryRawSource
	if err := db.Where("id = ?", memoryRawSourceID(factsMemoryID, factsRawID)).Take(&sourceFacts).Error; err != nil {
		t.Fatal(err)
	}
	if sourceFacts.Version != 2 || !sourceFacts.Forgotten || sourceFacts.Visible {
		t.Fatalf("withdrawn facts source = %+v", sourceFacts)
	}
}
