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
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/nats-io/nats-server/v2/server"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"ragflow/internal/common"
	"ragflow/internal/dao"

	"ragflow/internal/engine"
	"ragflow/internal/engine/elasticsearch"
	"ragflow/internal/engine/infinity"
	"ragflow/internal/engine/nats"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
	"ragflow/internal/testutil"
)

// Use independent connections and the real row lock. The DSN provides
// credentials only. All tables belong to a unique disposable database.
func TestMemoryRecoveryMySQL(t *testing.T) {
	dsn := os.Getenv("RAGFLOW_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("requires RAGFLOW_TEST_MYSQL_DSN")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	open := func(name string) *gorm.DB {
		cfg.DBName = name
		cfg.ParseTime = true
		db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: testutil.NewDBLogger()})
		if err != nil {
			t.Fatal("cannot connect to test MySQL")
		}
		conn, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return db
	}
	admin := open("")
	name := fmt.Sprintf("memory_recovery_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP DATABASE " + name).Error; err != nil {
			t.Error(err)
		}
	})
	db := open(name)
	if err := db.AutoMigrate(&entity.Memory{}, &entity.Task{}, &entity.MemoryTask{}, &entity.MemoryConsolidation{}); err != nil {
		t.Fatal(err)
	}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1", Name: "recovery", TenantID: "tenant-1", StorageType: "table", Permissions: "me", ForgettingPolicy: "FIFO"}}
	if err := db.Create(&mem.Memory).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewMemoryMessageService(NewMemoryService(db, &recoveryStore{counts: map[string]int64{}}))
	svc.taskPublisher = &recordingTaskPublisher{}
	svc.tierResolver = (&fakeTierResolver{tier: common.TierDefault}).resolve
	ctx := t.Context()
	seedStoredRecovery(t, db, "a", true)
	seedStoredRecovery(t, db, "b", true)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, id := range []string{"a", "b"} {
		wg.Go(func() {
			<-start
			if d, err := svc.HandleSaveToMemoryTask(ctx, id, id); err != nil || d != MemoryTaskAcknowledge {
				t.Errorf("concurrent extraction %s: %v %v", id, d, err)
			}
		})
	}
	close(start)
	wg.Wait()
	checkOne := func() entity.MemoryTask {
		t.Helper()
		var tasks []entity.MemoryTask
		if err := db.Where("kind = ? AND state = ?", entity.MemoryTaskKindConsolidate, entity.MemoryTaskStatePending).Find(&tasks).Error; err != nil || len(tasks) != 1 {
			t.Fatalf("active passes %+v, err %v", tasks, err)
		}
		return tasks[0]
	}
	task := checkOne()
	now := memoryNow()
	claim, ok, err := svc.memoryTaskDAO.Claim(ctx, db, task.TaskID, "dead", now.Add(-2*memoryTaskLeaseTTL), memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil || !ok {
		t.Fatalf("claim %v %v", ok, err)
	}
	if ok, err := dao.NewMemoryConsolidationDAO().MarkRunning(ctx, db, mem.ID, task.TaskID, 1, now); err != nil || !ok {
		t.Fatalf("mark running %v %v", ok, err)
	}
	newClaim, ok, err := svc.memoryTaskDAO.Claim(ctx, db, task.TaskID, "replacement", now, memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil || !ok {
		t.Fatalf("takeover %v %v", ok, err)
	}
	if err := svc.finishConsolidation(ctx, claim.MemoryTask, "dead", "late", true, ""); err == nil {
		t.Fatal("expired worker committed")
	}
	checkLeaseAgainstMySQLLockWait(t, db, svc, newClaim.MemoryTask, false)
	checkLeaseAgainstMySQLLockWait(t, db, svc, newClaim.MemoryTask, true)
	if err := svc.finishConsolidation(ctx, newClaim.MemoryTask, "replacement", "finished", false, ""); err != nil {
		t.Fatal(err)
	}

	if err := dao.NewMemoryConsolidationDAO().Request(ctx, db, mem.ID, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	seedStoredRecovery(t, db, "c", true)
	start = make(chan struct{})
	for i := range 12 {
		wg.Go(func() {
			<-start
			var err error
			switch {
			case i == 0:
				_, err = svc.HandleSaveToMemoryTask(ctx, "c", "writer")
			case i%2 == 0:
				err = svc.ReconcileMemoryConsolidations(ctx, 100)
			default:
				err = svc.requestMemoryConsolidation(ctx, mem)
			}
			if err != nil {
				t.Errorf("trigger %d: %v", i, err)
			}
		})
	}
	close(start)
	wg.Wait()
	checkOne()
}

func checkLeaseAgainstMySQLLockWait(t *testing.T, db *gorm.DB, svc *MemoryMessageService, task *entity.MemoryTask, renew bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	now := memoryNow()
	var clock atomic.Int64
	clock.Store(now.UnixNano())
	previous := memoryNow
	memoryNow = func() time.Time { return time.Unix(0, clock.Load()).In(now.Location()) }
	defer func() { memoryNow = previous }()

	type leaseProbeKey struct{}
	waiting := make(chan struct{})
	var once sync.Once
	callbackName := "memory:find_waiting_lease"
	if err := db.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Table == "memory_task" && tx.Statement.Context.Value(leaseProbeKey{}) != nil {
			once.Do(func() { close(waiting) })
		}
	}); err != nil {
		t.Fatal(err)
	}
	defer db.Callback().Query().Remove(callbackName)
	foundLease := make(chan error, 1)
	var launched bool
	defer func() {
		if launched {
			<-foundLease
		}
	}()
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked entity.MemoryTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&locked, "task_id = ?", task.TaskID).Error; err != nil {
			return err
		}
		launched = true
		go func() {
			probeCtx := context.WithValue(ctx, leaseProbeKey{}, true)
			if renew {
				_, err := svc.memoryTaskDAO.RenewLease(probeCtx, db, task.TaskID, "replacement", memoryNow, memoryTaskLeaseTTL)
				foundLease <- err
			} else {
				foundLease <- svc.finishConsolidation(probeCtx, task, "replacement", "late", true, "")
			}
		}()
		select {
		case <-waiting:
			clock.Store(task.LeaseExpiresAt.Add(time.Millisecond).UnixNano())
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}); err != nil {
		t.Fatal(err)
	}
	err := <-foundLease
	launched = false
	if !errors.Is(err, dao.ErrMemoryTaskLeaseLost) {
		t.Fatalf("write ignored expiry across row lock (renew %v): %v", renew, err)
	}
	got, err := svc.memoryTaskDAO.GetByID(ctx, db, task.TaskID)
	if err != nil || got.LeaseExpiresAt == nil || !got.LeaseExpiresAt.Equal(*task.LeaseExpiresAt) {
		t.Fatalf("expired owner changed lease: %+v %v", got, err)
	}
	if state := consolidationState(t, db, task.MemoryID); state.Status != entity.MemoryConsolidationRunning || state.OwnerTaskID != task.TaskID {
		t.Fatalf("overwritten state %+v", state)
	}
}

func TestMemoryRecoveryJetStreamRedelivery(t *testing.T) {
	ns, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	ns.Start()
	t.Cleanup(func() { ns.Shutdown(); ns.WaitForShutdown() })
	if !ns.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	queue := nats.NewNatsEngine("127.0.0.1", ns.Addr().(*net.TCPAddr).Port)
	if err := queue.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { queue.Close() })
	if err := queue.InitConsumer(common.DefaultTierSubject()); err != nil {
		t.Fatal(err)
	}
	db := setupConsolidationTestDB(t)
	svc := NewMemoryMessageService(NewMemoryService(db, &consolidationDocEngine{}, WithMemoryMQEngine(queue)))
	svc.tierResolver = (&fakeTierResolver{tier: common.TierDefault}).resolve
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := svc.requestMemoryConsolidation(ctx, &CreateMemoryResponse{Memory: entity.Memory{ID: "mem-1"}}); err != nil {
		t.Fatal(err)
	}
	var id string
	for i := range 2 {
		handle, err := queue.PullMessage(ctx)
		if err != nil || handle == nil {
			t.Fatalf("delivery %d: %v", i, err)
		}
		msg := handle.GetMessage()
		if msg.TaskType != common.TaskTypeMemory || msg.TaskID == "" || (i == 1 && msg.TaskID != id) {
			t.Fatalf("delivery %d %+v", i, msg)
		}
		id = msg.TaskID
		if d, err := svc.HandleSaveToMemoryTask(ctx, id, fmt.Sprintf("worker-%d", i)); err != nil || d != MemoryTaskAcknowledge {
			t.Fatalf("worker %v %v", d, err)
		}
		if i == 0 {
			err = handle.Nack()
		} else {
			err = handle.Ack()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := svc.memoryTaskDAO.GetByID(ctx, db, id)
	if err != nil || got.AttemptCount != 1 || got.State != entity.MemoryTaskStateCompleted {
		t.Fatalf("duplicate work %+v %v", got, err)
	}
}

func TestMemoryRecoveryElasticsearch(t *testing.T) {
	if os.Getenv("ES_TEST") != "1" {
		t.Skip("requires ES_TEST=1")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	store, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{Hosts: os.Getenv("ES_HOST"), Username: os.Getenv("ES_USERNAME"), Password: os.Getenv("ES_PASSWORD")})
	if err != nil {
		t.Fatal(err)
	}
	tenant := fmt.Sprintf("recovery%d", time.Now().UnixNano())
	index := MemoryIndexName(tenant)
	const id = "mem-1"
	if err := store.CreateChunkStore(ctx, index, id, 8, "", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		if err := store.DropChunkStore(cleanup, index, id); err != nil {
			t.Error(err)
		}
		store.Close()
	})
	db := setupConsolidationTestDB(t)
	if err := db.Model(&entity.Memory{}).Where("id = ?", id).Updates(map[string]any{"tenant_id": tenant, "memory_type": dao.MemoryTypeRaw}).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewMemoryMessageService(NewMemoryService(db, store))
	pub := &recordingTaskPublisher{}
	svc.taskPublisher = pub
	const sourceID int64 = 9007199254740993
	msg := MemoryMessage{AgentID: "a", UserInput: "My project is named Spring.", AgentResponse: "Saved."}
	task, record := newMemoryTaskPair("raw", id, sourceID, memoryNow())
	record.Kind, record.State = entity.MemoryTaskKindRaw, entity.MemoryTaskStatePreparing
	record.Input, _, err = svc.buildMemoryRawTaskInput(ctx, id, sourceID, msg, "hash", false, 3000, false)
	if err != nil {
		t.Fatal(err)
	}
	write, err := decodeMemoryRawWrite(record)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := svc.plannedRawDocuments(id, write)
	if err != nil {
		t.Fatal(err)
	}
	raw := docs[0].Row
	raw["doc_id"] = id
	raw["id"] = fmt.Sprintf("%s_%d", id, sourceID)
	fact := buildExtractedMessage(sourceID, id, msg, extractedMemory{MessageID: 23, MessageType: "memory_facts", Content: "My project is named Spring.", ValidAt: "2026-11-01 08:00:00", Meta: memoryRowMeta{FactType: "world"}})
	fact["doc_id"] = id
	if _, err := store.InsertChunks(ctx, []map[string]any{raw, fact}, index, id, ""); err != nil {
		t.Fatal(err)
	}

	expired := memoryNow().Add(-time.Minute)
	record.LeaseExpiresAt = &expired
	if err := svc.insertMemoryTask(ctx, task, record); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReconcileMemoryTasks(ctx, 100); err != nil || len(pub.messages) != 1 {
		t.Fatalf("raw recovery %v %v", pub.messages, err)
	}
	if _, err := svc.HandleSaveToMemoryTask(ctx, task.ID, "raw"); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID: "stored", MemoryID: id, SourceID: sourceID, Kind: entity.MemoryTaskKindExtract, State: entity.MemoryTaskStateStored,
		Input: entity.JSONMap{}, Extraction: entity.JSONSlice{map[string]any{"message_id": "23"}},
	}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.HandleSaveToMemoryTask(ctx, "stored", "facts"); err != nil || len(pub.messages) != 2 {
		t.Fatalf("stored recovery %v %v", pub.messages, err)
	}
	mem := &CreateMemoryResponse{Memory: entity.Memory{ID: id, TenantID: tenant}}
	deadline := time.Now().Add(10 * time.Second)
	for {
		rows, err := svc.memories.loadUnconsolidatedRows(ctx, mem)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fact rows %d", len(rows))
		}
		time.Sleep(100 * time.Millisecond)
	}
	calls := 0
	svc.consolidationChat = func(context.Context, *CreateMemoryResponse, string, string) (string, error) {
		calls++
		return "{\"actions\":[{\"action\":\"skip\",\"source_message_ids\":[23]}]}", nil
	}
	if _, err := svc.HandleSaveToMemoryTask(ctx, pub.messages[1].TaskID, "merge"); err != nil {
		t.Fatal(err)
	}
	result, err := store.GetChunk(ctx, index, "mem-1_23", []string{id})
	if err != nil || result == nil || memoryStringParam(result.(map[string]any)["consolidated_at"]) == "" || calls != 1 {
		t.Fatalf("stored fact %+v, calls %d, err %v", result, calls, err)
	}
}

func TestMemoryRecoveryElasticsearchWriteEntryPoints(t *testing.T) {
	if os.Getenv("ES_TEST") != "1" {
		t.Skip("requires ES_TEST=1")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	store, err := elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{Hosts: os.Getenv("ES_HOST"), Username: os.Getenv("ES_USERNAME"), Password: os.Getenv("ES_PASSWORD")})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tenant := fmt.Sprintf("recoverentry%d", time.Now().UnixNano())
	index := MemoryIndexName(tenant)
	if err := store.CreateChunkStore(ctx, index, "http", 8, "", ""); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := store.DropChunkStore(cleanup, index, "http"); err != nil {
			t.Error(err)
		}
	}()
	db := rawEngineTestDB(t, tenant)
	auth := serviceTestContext(t, tenant, tenant)
	for _, entry := range []string{"http", "agent"} {
		t.Run(entry, func(t *testing.T) {
			memory := entity.Memory{ID: entry, Name: entry, UserID: tenant, TenantID: tenant, MemoryType: dao.MemoryTypeRaw,
				EmbdID: "recovery-embedding", StorageType: "table", Permissions: "me", ForgettingPolicy: "FIFO"}
			if err := db.Create(&memory).Error; err != nil {
				t.Fatal(err)
			}
			svc := NewMemoryService(db, store)
			worker := NewMemoryMessageService(svc)
			pub := &recordingTaskPublisher{}
			worker.taskPublisher = pub
			msg := MemoryMessage{AgentID: "agent", UserInput: "One raw source."}
			if entry == "agent" {
				ok, detail, err := svc.saveAgentMessage(auth, []string{entry}, msg)
				if !ok || err != nil {
					t.Fatalf("%s %v", detail, err)
				}
			} else {
				res, detail, err := svc.AddMessage(auth, []string{entry}, msg, "retry")
				if err != nil || res == nil || len(res.Tasks) != 1 {
					t.Fatalf("%s %v", detail, err)
				}
			}
			var task entity.MemoryTask
			if err := db.Where("memory_id = ?", entry).Take(&task).Error; err != nil || task.State != entity.MemoryTaskStatePreparing {
				t.Fatalf("%+v %v", task, err)
			}
			if err := worker.ReconcileMemoryTasks(ctx, 100); err != nil || len(pub.messages) != 1 {
				t.Fatalf("source recovery %+v %v", pub.messages, err)
			}
			for _, owner := range []string{"writer", "duplicate"} {
				if d, err := worker.HandleSaveToMemoryTask(ctx, task.TaskID, owner); d != MemoryTaskAcknowledge || err != nil {
					t.Fatalf("worker %v %v", d, err)
				}
			}
			final, err := worker.memoryTaskDAO.GetByID(ctx, db, task.TaskID)
			if err != nil || final.State != entity.MemoryTaskStateCompleted || final.AttemptCount != 1 {
				t.Fatalf("source task %+v %v", final, err)
			}
			state, err := svc.GetMemoryStatus(auth, entry)
			if err != nil || state["settled"] != true {
				t.Fatalf("readiness %+v %v", state, err)
			}
		})
	}
}

func rawEngineTestDB(t *testing.T, tenant string) *gorm.DB {
	setupMemoryMessageTestDB(t)
	db := dao.DB
	t.Setenv("ALLOW_ANY_HOST", "1")
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2,0.3,0.4,0.5,0.6,0.7,0.8]}],"model":"recovery-embedding","usage":{"prompt_tokens":1,"total_tokens":1}}`)
	}))
	t.Cleanup(provider.Close)
	extra, err := json.Marshal(map[string]string{"base_url": provider.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []any{
		&entity.TenantModelProvider{ID: "recovery-provider", UserID: tenant, TenantID: tenant, ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "recovery-instance", ProviderID: "recovery-provider", InstanceName: "recovery", APIKey: "fixture-key", Status: "active", Extra: string(extra)},
		&entity.TenantModel{ID: "recovery-embedding", ModelName: "recovery-embedding", ProviderID: "recovery-provider", InstanceID: "recovery-instance", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: "{}"},
	} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestMemoryRawEngine(t *testing.T) {
	for _, name := range []string{"es", "infinity"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			var store engine.DocEngine
			var err error
			if name == "es" {
				if os.Getenv("ES_TEST") != "1" {
					t.Skip("ES_TEST required")
				}
				store, err = elasticsearch.NewEngine(ctx, config.ElasticsearchConfig{Hosts: os.Getenv("ES_HOST"), Username: os.Getenv("ES_USERNAME"), Password: os.Getenv("ES_PASSWORD")})
			} else {
				uri := os.Getenv("RAGFLOW_INFINITY_URI")
				if uri == "" {
					t.Skip("RAGFLOW_INFINITY_URI required")
				}
				store, err = infinity.NewEngine(ctx, config.InfinityConfig{URI: uri, DBName: "default_db"})
			}
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			tenant := fmt.Sprintf("rawtest%d", time.Now().UnixNano())
			index := MemoryIndexName(tenant)
			const id = "rawtest"
			db := rawEngineTestDB(t, tenant)
			mem := entity.Memory{ID: id, Name: id, TenantID: tenant, UserID: tenant, MemoryType: dao.MemoryTypeRaw | dao.MemoryTypeFacts, EmbdID: "recovery-embedding", StorageType: "table", Permissions: "me", ForgettingPolicy: "FIFO"}
			if err := db.Create(&mem).Error; err != nil {
				t.Fatal(err)
			}
			if err := store.CreateChunkStore(ctx, index, id, 8, "", ""); err != nil {
				t.Fatal(err)
			}
			defer func() {
				cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
				defer stop()
				if err := store.DropChunkStore(cleanup, index, id); err != nil {
					t.Error(err)
				}
			}()
			svc := NewMemoryMessageService(NewMemoryService(db, store))
			svc.taskPublisher = &recordingTaskPublisher{}
			msg := MemoryMessage{AgentID: "agent", UserID: "user", SessionID: "s"}
			for i := 0; i < 200; i++ {
				msg.Turns = append(msg.Turns, MemoryTurn{UserInput: "中文🙂", AgentResponse: fmt.Sprintf("reply %d", i)})
			}
			projection, r := newMemoryTaskPair("raw", id, 1001, memoryNow())
			r.Kind, r.State = entity.MemoryTaskKindRaw, entity.MemoryTaskStatePreparing
			input, plan, err := svc.buildMemoryRawTaskInput(ctx, id, r.SourceID, msg, "hash", true, 5000, false)
			if err != nil || len(plan.Chunks) < 2 {
				t.Fatal(err)
			}
			// Match the small integer IDs allocated by the shared counter.
			for i := range plan.Chunks {
				plan.Chunks[i].MessageID = int64(1002 + i)
				plan.Chunks[i].DocumentID = fmt.Sprintf("%s_%d", id, 1002+i)
			}
			input[memoryRawInputSourcePlan] = plan
			r.Input = input
			if err := svc.insertMemoryTask(ctx, projection, r); err != nil {
				t.Fatal(err)
			}
			write, err := decodeMemoryRawWrite(r)
			if err != nil {
				t.Fatal(err)
			}
			docs, err := svc.plannedRawDocuments(id, write)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("meta bytes %d, planned documents %d", len(docs[0].Row["meta"].(string)), len(docs))
			// Simulate a lost response after all but the final chunk reached the store.
			for _, doc := range append(docs[:len(docs)-1:len(docs)-1], docs[0]) {
				row := mapStringAny(doc.Row)
				row["doc_id"] = id
				row[common.VectorColumnName(8)] = []float64{1, 2, 3, 4, 5, 6, 7, 8}
				if _, err := store.InsertChunks(ctx, []map[string]any{row}, index, id, ""); err != nil {
					t.Fatal(err)
				}
			}
			for _, owner := range []string{"replacement", "duplicate"} {
				if _, err := svc.HandleSaveToMemoryTask(ctx, r.TaskID, owner); err != nil {
					t.Fatal(err)
				}
			}
			restored, err := svc.memories.readRawMemoryMessage(ctx, tenant, id, 1001)
			if err != nil || len(restored.Turns) != 200 || restored.Turns[199] != msg.Turns[199] {
				t.Fatal(len(restored.Turns), err)
			}
			deadline := time.Now().Add(12 * time.Second)
			for {
				raw, err := svc.memories.countMemoryRowsByType(ctx, &mem, "raw")
				if err != nil {
					t.Fatal(err)
				}
				chunks, err := svc.memories.countMemoryRowsByType(ctx, &mem, memoryTranscriptMessageType)
				if err != nil {
					t.Fatal(err)
				}
				if raw == 1 && chunks == int64(len(plan.Chunks)) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("raw=%d chunks=%d", raw, chunks)
				}
				time.Sleep(200 * time.Millisecond)
			}
			auth := serviceTestContext(t, tenant, tenant)
			// Explicit and automatic raw-only recall should find the same source under a fixed scope.
			for _, session := range []string{"s", "different"} {
				explicit := MemorySearchRequest{MemoryIDs: []string{id}, Types: []string{"raw"}, SessionID: session, AgentID: "agent", UserID: "user", Limit: 5}
				defaults := explicit
				defaults.Types = nil
				search, code, err := svc.memories.SearchMessages(auth, explicit)
				if err != nil || code != common.CodeSuccess {
					t.Fatal(code, err)
				}
				retrieve, code, err := svc.memories.SearchMessages(auth, defaults)
				if err != nil || code != common.CodeSuccess {
					t.Fatal(code, err)
				}
				want := 0
				if session == "s" {
					want = 1
				}
				if len(search) != want || len(retrieve) != want {
					t.Fatalf("session %s: search %d retrieve %d", session, len(search), len(retrieve))
				}
				if want == 1 && (memoryInt64Param(search[0]["message_id"]) != 1001 || memoryInt64Param(retrieve[0]["message_id"]) != 1001) {
					t.Fatal("wrong source")
				}
			}
			detail, err := svc.memories.GetMessageContent(auth, id, 1001)
			if err != nil || detail["meta"] != nil || detail["content"] != docs[0].Content {
				t.Fatal("public source detail", err)
			}
			f, err := svc.memoryTaskDAO.GetByID(ctx, db, memoryExtractionTaskID(r.TaskID))
			if err != nil || f.State != entity.MemoryTaskStatePending || f.SourceID != 1001 {
				t.Fatal("missing extraction", err)
			}
			if ok, err := svc.memories.UpdateMessageStatus(auth, id, 1001, false); ok || !errors.Is(err, ErrMemorySourceTaskConflict) {
				t.Fatalf("disable during extraction = (%v, %v)", ok, err)
			}
			if err := db.Model(f).Update("state", entity.MemoryTaskStateCompleted).Error; err != nil {
				t.Fatal(err)
			}
			if ok, err := svc.memories.UpdateMessageStatus(auth, id, 1001, false); err != nil || !ok {
				t.Fatal("disable", err)
			}
			if _, err := svc.memories.readRawMemoryMessage(ctx, tenant, id, 1001); !errors.Is(err, errPermanentMemoryTask) {
				t.Fatal("disabled raw read", err)
			}
			if err := svc.resumeRawMemoryTask(ctx, r, "stale"); !errors.Is(err, errPermanentMemoryTask) {
				t.Fatal("disabled raw replay", err)
			}

		})
	}
}
