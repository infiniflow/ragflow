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

package syncer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
	connectormock "ragflow/internal/syncer/connector/mock"
	"ragflow/internal/testutil"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// fakeSink records document writes for coordinator tests.
type fakeSink struct {
	mu             sync.Mutex
	delay          time.Duration
	onUpsert       func(input service.DocumentUpsertInput)
	current        int
	maxConcurrent  int
	calls          []service.DocumentUpsertInput
	errBySourceID  map[string]error
	autoParseByDoc map[string]bool
}

// Upsert records one document write.
func (s *fakeSink) Upsert(ctx context.Context, input service.DocumentUpsertInput) (service.DocumentUpsertResult, error) {
	s.mu.Lock()
	s.current++
	if s.current > s.maxConcurrent {
		s.maxConcurrent = s.current
	}
	s.calls = append(s.calls, input)
	if s.autoParseByDoc == nil {
		s.autoParseByDoc = map[string]bool{}
	}
	s.autoParseByDoc[input.SourceDocument.SourceID] = input.AutoParse
	s.mu.Unlock()
	if s.onUpsert != nil {
		s.onUpsert(input)
	}
	if s.delay > 0 {
		select {
		case <-ctx.Done():
			return service.DocumentUpsertResult{}, ctx.Err()
		case <-time.After(s.delay):
		}
	}
	s.mu.Lock()
	s.current--
	s.mu.Unlock()
	if err := s.errBySourceID[input.SourceDocument.SourceID]; err != nil {
		return service.DocumentUpsertResult{}, err
	}
	return service.DocumentUpsertResult{DocID: input.DocumentID, Action: service.DocumentActionAdded}, nil
}

// callCount returns the number of sink calls.
func (s *fakeSink) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

// fakeStore provides document IDs and fingerprints.
type fakeStore struct {
	ids          map[string]struct{}
	fingerprints map[string]string
}

// ListIDs returns configured IDs.
func (s fakeStore) ListIDs(ctx context.Context, kbID, sourceType string) (map[string]struct{}, error) {
	if s.ids == nil {
		return map[string]struct{}{}, nil
	}
	return s.ids, nil
}

// ListFingerprintsBySourceType returns configured fingerprints.
func (s fakeStore) ListFingerprintsBySourceType(ctx context.Context, kbID, sourceType string) (map[string]string, error) {
	if s.fingerprints == nil {
		return map[string]string{}, nil
	}
	return s.fingerprints, nil
}

// GetSyncStatesByIDs returns configured fingerprints for requested IDs.
func (s fakeStore) GetSyncStatesByIDs(ctx context.Context, kbID, sourceType string, ids []string) (map[string]service.SyncState, error) {
	result := make(map[string]service.SyncState, len(ids))
	if s.fingerprints == nil {
		return result, nil
	}
	for _, id := range ids {
		if fingerprint, ok := s.fingerprints[id]; ok {
			result[id] = service.SyncState{Fingerprint: fingerprint}
		}
	}
	return result, nil
}

// fakeDeleter records document deletes.
type fakeDeleter struct {
	mu      sync.Mutex
	deleted []string
}

type fakeTaskHandle struct {
	mu         sync.Mutex
	msg        common.TaskMessage
	acks       int
	nacks      int
	inProgress int
	onAck      func()
}

func (h *fakeTaskHandle) GetMessage() common.TaskMessage { return h.msg }
func (h *fakeTaskHandle) Subject() string                { return "" }
func (h *fakeTaskHandle) Ack() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.acks++
	if h.onAck != nil {
		h.onAck()
	}
	return nil
}
func (h *fakeTaskHandle) Nack() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nacks++
	return nil
}
func (h *fakeTaskHandle) InProgress() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.inProgress++
	return nil
}

func (h *fakeTaskHandle) counts() (int, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.acks, h.nacks
}

type fakeSyncTaskBroker struct {
	mu        sync.Mutex
	published []string
	handler   func(common.TaskHandle)
	onPublish func(taskID string)
}

func (b *fakeSyncTaskBroker) InitSyncerStream() error   { return nil }
func (b *fakeSyncTaskBroker) InitSyncerConsumer() error { return nil }
func (b *fakeSyncTaskBroker) PublishSyncerTask(taskID string) error {
	b.mu.Lock()
	b.published = append(b.published, taskID)
	b.mu.Unlock()
	if b.onPublish != nil {
		b.onPublish(taskID)
	}
	return nil
}
func (b *fakeSyncTaskBroker) PublishSyncerTaskWakeup(taskID string) error {
	return b.PublishSyncerTask(taskID)
}
func (b *fakeSyncTaskBroker) SubscribeSyncerTasks(ctx context.Context, handler func(common.TaskHandle)) error {
	b.handler = handler
	return nil
}
func (b *fakeSyncTaskBroker) publishedIDs() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.published...)
}

type closingLocker struct {
	db *gorm.DB
}

func (l closingLocker) TryLock(connectorID, kbID string) (ConnectorLockLease, bool, error) {
	sqlDB, _ := l.db.DB()
	_ = sqlDB.Close()
	return ConnectorLockLease{}, false, nil
}

func (l closingLocker) Unlock(connectorID, kbID string) {}

type cancelingErrorLocker struct {
	cancel      context.CancelFunc
	beforeError func()
}

func (l cancelingErrorLocker) TryLock(connectorID, kbID string) (ConnectorLockLease, bool, error) {
	if l.cancel != nil {
		l.cancel()
	}
	if l.beforeError != nil {
		l.beforeError()
	}
	return ConnectorLockLease{}, false, errors.New("lock backend unavailable")
}

func (l cancelingErrorLocker) Unlock(connectorID, kbID string) {}

// DeleteDocument records one delete.
func (d *fakeDeleter) DeleteDocument(ctx context.Context, docID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.deleted = append(d.deleted, docID)
	return nil
}

// setupSyncerDB creates a SQLite test database.
func setupSyncerDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sqlite connection: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err = db.AutoMigrate(&entity.Connector{}, &entity.Connector2Kb{}, &entity.Knowledgebase{}, &entity.SyncLogs{}, &entity.User{}, &entity.Document{}); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })
	return db
}

// insertTaskContext inserts one connector, mapping, KB, and sync task.
func insertTaskContext(t *testing.T, db *gorm.DB, connectorID, kbID, taskID, taskType string) {
	t.Helper()
	now := time.Now().Add(-time.Hour).Truncate(time.Second)
	ts := now.UnixMilli()
	fromBeginning := "0"
	var existingConnector int64
	if err := db.Model(&entity.Connector{}).Where("id = ?", connectorID).Count(&existingConnector).Error; err != nil {
		t.Fatalf("count connector: %v", err)
	}
	if existingConnector == 0 {
		if err := db.Create(&entity.Connector{
			ID:        connectorID,
			TenantID:  "tenant-1",
			Name:      connectorID,
			Source:    "mock",
			InputType: "poll",
			Config:    entity.ConnectorConfig{"sync_deleted_files": true},
			// Keep frequencies positive: taskDelay treats freq <= 0 as
			// "no periodic reschedule" (fail-closed against hot-loop
			// republishing), so a zero fixture would silently suppress
			// every startup-publish expectation below.
			RefreshFreq: 5,
			PruneFreq:   5,
			TimeoutSecs: 60,
			Status:      dao.SyncStatusSchedule,
			BaseModel:   entity.BaseModel{UpdateDate: &now, UpdateTime: &ts},
		}).Error; err != nil {
			t.Fatalf("insert connector: %v", err)
		}
	}
	if err := db.Create(&entity.Knowledgebase{
		ID:           kbID,
		TenantID:     "tenant-1",
		Name:         kbID,
		EmbdID:       "embd",
		CreatedBy:    "tenant-1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	if err := db.Create(&entity.Connector2Kb{ID: connectorID + kbID, ConnectorID: connectorID, KbID: kbID, AutoParse: "1"}).Error; err != nil {
		t.Fatalf("insert mapping: %v", err)
	}
	if err := db.Create(&entity.SyncLogs{
		ID:            taskID,
		ConnectorID:   connectorID,
		KbID:          kbID,
		TaskType:      taskType,
		Status:        dao.SyncStatusSchedule,
		FromBeginning: &fromBeginning,
		TimeStarted:   &now,
		ErrorMsg:      "",
		BaseModel:     entity.BaseModel{UpdateDate: &now, UpdateTime: &ts},
	}).Error; err != nil {
		t.Fatalf("insert task: %v", err)
	}
}

// markTaskRunningForTest transitions a task to RUNNING with a live claim
// token. Settlement writes require claim ownership, so a test that drives the
// worker without an envelope handle must stamp a token on the row; the worker
// adopts it from the reloaded task context.
func markTaskRunningForTest(t *testing.T, db *gorm.DB, taskID string, extra map[string]any) {
	t.Helper()
	updates := map[string]any{
		"status":           dao.SyncStatusRunning,
		"claim_token":      "test-claim-" + taskID,
		"claim_expires_at": time.Now().Add(time.Hour),
	}
	for key, value := range extra {
		updates[key] = value
	}
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", taskID).Updates(updates).Error; err != nil {
		t.Fatalf("mark task running: %v", err)
	}
}

func insertKnowledgebaseMapping(t *testing.T, db *gorm.DB, connectorID, kbID string) {
	t.Helper()
	if err := db.Create(&entity.Knowledgebase{
		ID:           kbID,
		TenantID:     "tenant-1",
		Name:         kbID,
		EmbdID:       "embd",
		CreatedBy:    "tenant-1",
		ParserID:     "naive",
		ParserConfig: entity.JSONMap{},
	}).Error; err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	if err := db.Create(&entity.Connector2Kb{ID: connectorID + kbID, ConnectorID: connectorID, KbID: kbID, AutoParse: "1"}).Error; err != nil {
		t.Fatalf("insert mapping: %v", err)
	}
}

func insertSyncLog(t *testing.T, db *gorm.DB, connectorID, kbID, taskID, taskType string) {
	t.Helper()
	now := time.Now().Add(-time.Hour).Truncate(time.Second)
	ts := now.UnixMilli()
	fromBeginning := "0"
	if err := db.Create(&entity.SyncLogs{
		ID:            taskID,
		ConnectorID:   connectorID,
		KbID:          kbID,
		TaskType:      taskType,
		Status:        dao.SyncStatusSchedule,
		FromBeginning: &fromBeginning,
		TimeStarted:   &now,
		ErrorMsg:      "",
		BaseModel:     entity.BaseModel{UpdateDate: &now, UpdateTime: &ts},
	}).Error; err != nil {
		t.Fatalf("insert task: %v", err)
	}
}

// newTestRegistry creates a mock connector registry.
func newTestRegistry(connectors map[string]*connectormock.Connector) *syncerconnector.Registry {
	registry := syncerconnector.NewRegistry()
	registry.Register("mock", func(ctx context.Context, taskContext dao.SyncTaskContext) (syncerconnector.Connector, error) {
		return connectors[taskContext.Connector.ID], nil
	})
	return registry
}

// newCoordinator creates a test coordinator.
func newCoordinator(taskDAO *dao.SyncTaskDAO, taskService *service.SyncTaskService, registry *syncerconnector.Registry, sink service.DocumentSink, pruneService *service.SyncPruneService, store service.DocumentStore) *TaskCoordinator {
	return newCoordinatorWithCheckpoints(taskDAO, taskService, registry, sink, pruneService, store, newMemorySyncCheckpointStore())
}

func newCoordinatorWithCheckpoints(taskDAO *dao.SyncTaskDAO, taskService *service.SyncTaskService, registry *syncerconnector.Registry, sink service.DocumentSink, pruneService *service.SyncPruneService, store service.DocumentStore, checkpoints SyncCheckpointStore) *TaskCoordinator {
	return newCoordinatorWithConfigAndCheckpoints(taskDAO, taskService, registry, sink, pruneService, store, checkpoints, SyncRunnerConfig{ItemRetryCount: 1, ItemRetryBaseDelay: time.Millisecond})
}

func newCoordinatorWithConfigAndCheckpoints(taskDAO *dao.SyncTaskDAO, taskService *service.SyncTaskService, registry *syncerconnector.Registry, sink service.DocumentSink, pruneService *service.SyncPruneService, store service.DocumentStore, checkpoints SyncCheckpointStore, syncRunnerConfig SyncRunnerConfig) *TaskCoordinator {
	executor := NewSyncJobExecutor(SyncJobExecutorConfig{WorkerCount: 16})
	return NewTaskCoordinator(syncRunnerConfig, taskDAO, taskService, registry, sink, pruneService, service.NewDocumentIDResolver(store), executor, checkpoints)
}

// TestClaimBlocksSameConnectorKBRunningTasks verifies DB-backed task mutual exclusion.
func TestClaimBlocksSameConnectorKBRunningTasks(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	insertSyncLog(t, db, "conn-1", "kb-1", "task-2", dao.TaskTypePrune)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	_, claimed, err := taskService.Claim(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("claim task-1: %v", err)
	}
	if !claimed {
		t.Fatalf("task-1 not claimed")
	}
	_, claimed, err = taskService.Claim(t.Context(), "task-2")
	if err != nil {
		t.Fatalf("claim task-2: %v", err)
	}
	if claimed {
		t.Fatalf("task-2 claimed while task-1 is running")
	}
}

// TestClaimAllowsSameConnectorDifferentKB verifies connector work can run for different KBs.
func TestClaimAllowsSameConnectorDifferentKB(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	insertKnowledgebaseMapping(t, db, "conn-1", "kb-2")
	insertSyncLog(t, db, "conn-1", "kb-2", "task-2", dao.TaskTypeSync)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-2").Updates(map[string]any{"update_time": nil, "update_date": nil}).Error; err != nil {
		t.Fatalf("clear sibling timestamp: %v", err)
	}
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Updates(map[string]any{"refresh_freq": 5, "status": dao.SyncStatusRunning}).Error; err != nil {
		t.Fatalf("set connector running: %v", err)
	}
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	for _, taskID := range []string{"task-1", "task-2"} {
		_, claimed, err := taskService.Claim(t.Context(), taskID)
		if err != nil {
			t.Fatalf("claim %s: %v", taskID, err)
		}
		if !claimed {
			t.Fatalf("%s not claimed", taskID)
		}
	}
}

// TestSchedulerRequiresBroker verifies JetStream is mandatory for the scheduler.
func TestSchedulerRequiresBroker(t *testing.T) {
	scheduler := NewScheduler(make(chan TaskEnvelope, 1), dao.NewSyncTaskDAO(nil))
	err := scheduler.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "NATS broker") {
		t.Fatalf("Run error = %v, want missing broker", err)
	}
}

// TestNATSSchedulerPublishesDueTasksWithoutClaiming verifies NATS mode leaves MySQL claim to workers.
func TestNATSSchedulerPublishesDueTasksWithoutClaiming(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	broker := &fakeSyncTaskBroker{}
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, broker)
	if err := scheduler.publishStartupTasks(t.Context()); err != nil {
		t.Fatalf("publish startup tasks: %v", err)
	}
	if len(broker.published) != 1 || broker.published[0] != "task-1" {
		t.Fatalf("published = %v", broker.published)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusSchedule {
		t.Fatalf("status = %s, want schedule", task.Status)
	}
}

// TestNATSSchedulerStartupPaginatesScheduledTasks verifies startup reconciliation publishes every scheduled task.
func TestNATSSchedulerStartupPaginatesScheduledTasks(t *testing.T) {
	db := setupSyncerDB(t)
	total := scheduledTaskStartupPageSize + 1
	for i := 0; i < total; i++ {
		taskID := fmt.Sprintf("task-%04d", i)
		insertTaskContext(t, db, fmt.Sprintf("conn-%04d", i), fmt.Sprintf("kb-%04d", i), taskID, dao.TaskTypeSync)
	}

	taskDAO := dao.NewSyncTaskDAO(db)
	broker := &fakeSyncTaskBroker{onPublish: func(taskID string) {
		_, claimed, err := taskDAO.ClaimTask(t.Context(), taskID, time.Now())
		if err != nil {
			t.Errorf("claim published task %s: %v", taskID, err)
			return
		}
		if !claimed {
			t.Errorf("published task %s was not claimable", taskID)
		}
	}}
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, broker)

	if err := scheduler.publishStartupTasks(t.Context()); err != nil {
		t.Fatalf("publish startup tasks: %v", err)
	}
	got := broker.publishedIDs()
	if len(got) != total {
		t.Fatalf("published tasks = %d, want %d", len(got), total)
	}
	seen := make(map[string]struct{}, len(got))
	for _, taskID := range got {
		seen[taskID] = struct{}{}
	}
	if len(seen) != total {
		t.Fatalf("published unique tasks = %d, want %d", len(seen), total)
	}
}

func TestListScheduledTasksPaginatesNullUpdateTime(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-0", dao.TaskTypeSync)
	insertSyncLog(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	insertSyncLog(t, db, "conn-1", "kb-1", "task-2", dao.TaskTypeSync)
	if err := db.Model(&entity.SyncLogs{}).
		Where("id IN ?", []string{"task-0", "task-1", "task-2"}).
		UpdateColumns(map[string]any{"update_time": gorm.Expr("NULL"), "update_date": gorm.Expr("NULL")}).Error; err != nil {
		t.Fatalf("clear update timestamps: %v", err)
	}

	taskDAO := dao.NewSyncTaskDAO(db)
	firstPage, err := taskDAO.ListScheduledTasks(t.Context(), 2, nil)
	if err != nil {
		t.Fatalf("list first page: %v", err)
	}
	if len(firstPage) != 2 {
		t.Fatalf("first page length = %d, want 2", len(firstPage))
	}
	cursor := firstPage[len(firstPage)-1].Cursor()
	secondPage, err := taskDAO.ListScheduledTasks(t.Context(), 2, &cursor)
	if err != nil {
		t.Fatalf("list second page: %v", err)
	}

	seen := map[string]struct{}{}
	for _, task := range append(firstPage, secondPage...) {
		seen[task.ID] = struct{}{}
	}
	if len(seen) != 3 {
		t.Fatalf("listed unique tasks = %d, want 3", len(seen))
	}
	for _, taskID := range []string{"task-0", "task-1", "task-2"} {
		if _, ok := seen[taskID]; !ok {
			t.Fatalf("task %s was not listed", taskID)
		}
	}
}

// TestNATSSchedulerStartupDelaysFreshScheduledTask verifies startup keeps refresh windows without periodic DB scans.
func TestNATSSchedulerStartupDelaysFreshScheduledTask(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	now := time.Now()
	updateTime := now.UnixMilli()
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("refresh_freq", 5).Error; err != nil {
		t.Fatalf("set refresh freq: %v", err)
	}
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Updates(map[string]any{
		"update_date": now,
		"update_time": updateTime,
	}).Error; err != nil {
		t.Fatalf("set task update time: %v", err)
	}

	taskDAO := dao.NewSyncTaskDAO(db)
	broker := &fakeSyncTaskBroker{}
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, broker)
	if err := scheduler.publishStartupTasks(t.Context()); err != nil {
		t.Fatalf("publish startup tasks: %v", err)
	}
	if got := broker.publishedIDs(); len(got) != 0 {
		t.Fatalf("published = %v, want delayed task", got)
	}
	scheduler.timerMu.Lock()
	_, scheduled := scheduler.timers["task-1"]
	scheduler.timerMu.Unlock()
	if !scheduled {
		t.Fatalf("task timer was not scheduled")
	}
}

// TestNATSSchedulerRecoversRunningTasksOnStartup verifies startup reconciliation publishes interrupted tasks.
func TestNATSSchedulerRecoversRunningTasksOnStartup(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Update("status", dao.SyncStatusRunning).Error; err != nil {
		t.Fatalf("mark task running: %v", err)
	}
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("status", dao.SyncStatusRunning).Error; err != nil {
		t.Fatalf("mark connector running: %v", err)
	}
	taskDAO := dao.NewSyncTaskDAO(db)
	broker := &fakeSyncTaskBroker{}
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, broker)

	if err := scheduler.publishStartupTasks(t.Context()); err != nil {
		t.Fatalf("publish startup tasks: %v", err)
	}
	if got := broker.publishedIDs(); len(got) != 1 || got[0] != "task-1" {
		t.Fatalf("published = %v", got)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusSchedule {
		t.Fatalf("task status = %s, want schedule", task.Status)
	}
	var connector entity.Connector
	if err := db.First(&connector, "id = ?", "conn-1").Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if connector.Status != dao.SyncStatusSchedule {
		t.Fatalf("connector status = %s, want schedule", connector.Status)
	}
}

// TestNATSSchedulerStartupPublishesDueTasks verifies startup scan immediately publishes due work.
func TestNATSSchedulerStartupPublishesDueTasks(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	now := time.Now()
	updateTime := now.UnixMilli()
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("refresh_freq", 5).Error; err != nil {
		t.Fatalf("set refresh freq: %v", err)
	}
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Updates(map[string]any{
		"update_date": now,
		"update_time": updateTime,
	}).Error; err != nil {
		t.Fatalf("set fresh task update time: %v", err)
	}
	taskDAO := dao.NewSyncTaskDAO(db)
	broker := &fakeSyncTaskBroker{}
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, broker)

	if err := scheduler.publishStartupTasks(t.Context()); err != nil {
		t.Fatalf("publish fresh startup tasks: %v", err)
	}
	if got := broker.publishedIDs(); len(got) != 0 {
		t.Fatalf("fresh task published = %v, want none", got)
	}

	dueAt := now.Add(-10 * time.Minute)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Updates(map[string]any{
		"update_date": dueAt,
		"update_time": dueAt.UnixMilli(),
	}).Error; err != nil {
		t.Fatalf("set due task update time: %v", err)
	}

	if err := scheduler.publishStartupTasks(t.Context()); err != nil {
		t.Fatalf("publish due startup tasks: %v", err)
	}
	if got := broker.publishedIDs(); len(got) != 1 || got[0] != "task-1" {
		t.Fatalf("published = %v, want due task", got)
	}
}

// TestNATSSchedulerBuffersPushedTasks verifies enqueueHandle buffers pushed NATS handles in the local queue.
func TestNATSSchedulerBuffersPushedTasks(t *testing.T) {
	taskDAO := dao.NewSyncTaskDAO(nil)
	queue := make(chan TaskEnvelope, 2)
	scheduler := NewNATSScheduler(queue, taskDAO, &fakeSyncTaskBroker{})
	handles := []common.TaskHandle{
		&fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}},
		&fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-2", TaskType: common.TaskTypeSyncer}},
	}

	for _, handle := range handles {
		if err := scheduler.enqueueHandle(t.Context(), handle); err != nil {
			t.Fatalf("enqueue handle: %v", err)
		}
	}
	if got := scheduler.queueAvailable(); got != 0 {
		t.Fatalf("queue capacity while buffered = %d, want 0", got)
	}

	first := <-queue
	stopEnvelopeHeartbeat(first)
	if got := scheduler.queueAvailable(); got != 1 {
		t.Fatalf("queue capacity after dequeue = %d, want 1", got)
	}
	second := <-queue
	stopEnvelopeHeartbeat(second)
}

// TestWorkersRunDifferentConnectorsInParallel verifies task-level parallelism.
func TestWorkersRunDifferentConnectorsInParallel(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	insertTaskContext(t, db, "conn-2", "kb-2", "task-2", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	now := time.Now()
	for _, id := range []string{"task-1", "task-2"} {
		_, claimed, err := taskDAO.ClaimTask(t.Context(), id, now)
		if err != nil || !claimed {
			t.Fatalf("claim %s: %v %v", id, claimed, err)
		}
	}
	sink := &fakeSink{delay: 120 * time.Millisecond}
	connectors := map[string]*connectormock.Connector{
		"conn-1": {SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "a", UpdatedAt: now}}}}},
		"conn-2": {SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "b", UpdatedAt: now}}}}},
	}
	queue := make(chan TaskEnvelope, 2)
	worker := NewTaskWorker(queue, taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(connectors), sink, nil, fakeStore{}), NewConnectorLock())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go worker.Run(ctx, 2)
	queue <- TaskEnvelope{TaskID: "task-1"}
	queue <- TaskEnvelope{TaskID: "task-2"}
	time.Sleep(40 * time.Millisecond)
	sink.mu.Lock()
	maxConcurrent := sink.maxConcurrent
	sink.mu.Unlock()
	if maxConcurrent < 2 {
		t.Fatalf("max concurrent sink calls = %d, want >= 2", maxConcurrent)
	}
}

// TestNATSTaskWorkerClaimsAndAcksOnSuccess verifies NATS messages are ACKed after durable completion.
func TestNATSTaskWorkerClaimsAndAcksOnSuccess(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	now := time.Now()
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "a", UpdatedAt: now}}}}}
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}}
	worker := NewTaskWorker(
		make(chan TaskEnvelope, 1),
		taskDAO,
		taskService,
		newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{}),
		NewConnectorLock(),
	)
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1", Handle: handle})

	if handle.acks != 1 || handle.nacks != 0 {
		t.Fatalf("settlement acks=%d nacks=%d", handle.acks, handle.nacks)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusDone {
		t.Fatalf("status = %s, want done", task.Status)
	}
}

// TestNATSTaskWorkerRepublishesLiveLeaseMessage verifies that a redelivery for
// a RUNNING row whose lease is still live does not burn the delivery: the
// worker acks and republishes the task once the lease can expire.
func TestNATSTaskWorkerRepublishesLiveLeaseMessage(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Updates(map[string]any{
		"status":           dao.SyncStatusRunning,
		"claim_token":      "live-owner",
		"claim_expires_at": time.Now().Add(time.Hour),
	}).Error; err != nil {
		t.Fatalf("mark running: %v", err)
	}
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, &fakeSyncTaskBroker{})
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(nil), &fakeSink{}, nil, fakeStore{}), NewConnectorLock()).WithScheduler(scheduler)
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}}

	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1", Handle: handle})

	if handle.acks != 1 || handle.nacks != 0 {
		t.Fatalf("settlement acks=%d nacks=%d", handle.acks, handle.nacks)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusRunning || task.ClaimToken != "live-owner" {
		t.Fatalf("live claim disturbed: status=%s token=%q", task.Status, task.ClaimToken)
	}
	scheduler.timerMu.Lock()
	timer := scheduler.timers["task-1"]
	if timer != nil {
		timer.Stop()
		delete(scheduler.timers, "task-1")
	}
	scheduler.timerMu.Unlock()
	if timer == nil {
		t.Fatalf("live lease retry timer was not registered")
	}
}

// TestNATSTaskWorkerNacksRunningUnclaimableMessage keeps a delivery pending
// when the RUNNING row carries a live claim lease and no scheduler exists to
// republish it later.
func TestNATSTaskWorkerNacksRunningUnclaimableMessage(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Updates(map[string]any{
		"status":           dao.SyncStatusRunning,
		"claim_token":      "live-owner",
		"claim_expires_at": time.Now().Add(time.Hour),
	}).Error; err != nil {
		t.Fatalf("mark running: %v", err)
	}
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(nil), &fakeSink{}, nil, fakeStore{}), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1", Handle: handle})
	if handle.acks != 0 || handle.nacks != 1 {
		t.Fatalf("settlement acks=%d nacks=%d", handle.acks, handle.nacks)
	}
}

// TestNATSTaskWorkerReclaimsExpiredRunningMessage verifies that a redelivered
// message for a RUNNING row whose claim lease expired reschedules the orphan
// instead of nacking until delivery budget exhaustion.
func TestNATSTaskWorkerReclaimsExpiredRunningMessage(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Updates(map[string]any{
		"status":           dao.SyncStatusRunning,
		"claim_token":      "dead-owner",
		"claim_expires_at": time.Now().Add(-time.Hour),
	}).Error; err != nil {
		t.Fatalf("mark running: %v", err)
	}
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("status", dao.SyncStatusRunning).Error; err != nil {
		t.Fatalf("mark connector running: %v", err)
	}
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, &fakeSyncTaskBroker{})
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(nil), &fakeSink{}, nil, fakeStore{}), NewConnectorLock()).WithScheduler(scheduler)
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}}

	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1", Handle: handle})

	if handle.acks != 1 || handle.nacks != 0 {
		t.Fatalf("settlement acks=%d nacks=%d", handle.acks, handle.nacks)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusSchedule || task.ClaimToken != "" || task.ClaimExpiresAt != nil {
		t.Fatalf("orphan not rescheduled: status=%s token=%q expires=%v", task.Status, task.ClaimToken, task.ClaimExpiresAt)
	}
	scheduler.timerMu.Lock()
	timer := scheduler.timers["task-1"]
	if timer != nil {
		timer.Stop()
		delete(scheduler.timers, "task-1")
	}
	scheduler.timerMu.Unlock()
	if timer == nil {
		t.Fatalf("reclaimed task retry timer was not registered")
	}
}

// TestNATSTaskWorkerAbortsWhenClaimLeaseLost verifies that a worker whose
// claim lease was taken over aborts without settling the row the new owner
// now holds.
func TestNATSTaskWorkerAbortsWhenClaimLeaseLost(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	started := make(chan struct{})
	release := make(chan struct{})
	connector := &connectormock.Connector{
		SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "a", UpdatedAt: time.Now()}}}},
		OnSyncBatch: func(int) {
			close(started)
			<-release
		},
	}
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService,
		newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{}),
		NewConnectorLock())
	worker.leaseHeartbeat = 5 * time.Millisecond
	leaseLost := make(chan struct{})
	worker.leaseLostHook = func() { close(leaseLost) }

	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1", Handle: handle})
	}()
	<-started
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Updates(map[string]any{
		"claim_token":      "new-owner",
		"claim_expires_at": time.Now().Add(time.Hour),
	}).Error; err != nil {
		t.Fatalf("simulate takeover: %v", err)
	}
	select {
	case <-leaseLost:
	case <-time.After(5 * time.Second):
		t.Fatal("lease loss was not detected before the connector was released")
	}
	close(release)
	<-done

	if handle.acks != 0 || handle.nacks != 1 {
		t.Fatalf("settlement acks=%d nacks=%d", handle.acks, handle.nacks)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusRunning || task.ClaimToken != "new-owner" {
		t.Fatalf("stale worker settled the new owner's row: status=%s token=%q", task.Status, task.ClaimToken)
	}
}

func TestNATSTaskWorkerAcksMissingTaskMessage(t *testing.T) {
	db := setupSyncerDB(t)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "missing-task", TaskType: common.TaskTypeSyncer}}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, nil, nil)

	worker.handle(t.Context(), TaskEnvelope{TaskID: "missing-task", Handle: handle})

	if handle.acks != 1 || handle.nacks != 0 {
		t.Fatalf("settlement acks=%d nacks=%d", handle.acks, handle.nacks)
	}
}

func TestNATSTaskWorkerRetriesStillScheduledUnclaimedTask(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	insertSyncLog(t, db, "conn-1", "kb-1", "task-2", dao.TaskTypePrune)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Update("status", dao.SyncStatusRunning).Error; err != nil {
		t.Fatalf("mark sync running: %v", err)
	}
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("status", dao.SyncStatusRunning).Error; err != nil {
		t.Fatalf("mark connector running: %v", err)
	}

	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, &fakeSyncTaskBroker{})
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(nil), &fakeSink{}, nil, fakeStore{}), NewConnectorLock()).WithScheduler(scheduler)
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-2", TaskType: common.TaskTypeSyncer}}

	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-2", Handle: handle})

	if handle.acks != 1 || handle.nacks != 0 {
		t.Fatalf("settlement acks=%d nacks=%d", handle.acks, handle.nacks)
	}
	scheduler.timerMu.Lock()
	timer := scheduler.timers["task-2"]
	if timer != nil {
		timer.Stop()
		delete(scheduler.timers, "task-2")
	}
	scheduler.timerMu.Unlock()
	if timer == nil {
		t.Fatalf("scheduled prune retry timer was not registered")
	}
}

// TestNATSTaskWorkerPublishesLockErrorRetryAfterCancellation verifies that a
// restored task is still published when worker cancellation races with a lock error.
func TestNATSTaskWorkerPublishesConnectorsAfterSetupFailure(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	insertKnowledgebaseMapping(t, db, "conn-1", "kb-2")
	insertSyncLog(t, db, "conn-1", "kb-2", "task-2", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	published := make(chan string, 2)
	var eventMu sync.Mutex
	var events []string
	record := func(event string) {
		eventMu.Lock()
		defer eventMu.Unlock()
		events = append(events, event)
	}
	broker := &fakeSyncTaskBroker{onPublish: func(taskID string) {
		record("publish:" + taskID)
		published <- taskID
	}}
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, broker)
	t.Cleanup(scheduler.stopTimers)
	// Fail only the worker's own GetTaskContext (the third connector2kb
	// lookup: claim lock, claim reload, worker reload), leaving the claim
	// committed. task-2 has its own mapping and stays discoverable.
	const cbName = "test:fail_worker_context_load"
	mappingQueries := 0
	if err := db.Callback().Query().Before("gorm:query").Register(cbName, func(tx *gorm.DB) {
		if tx.Statement.Table != "connector2kb" {
			return
		}
		mappingQueries++
		if mappingQueries == 3 {
			tx.AddError(errors.New("simulated connector2kb load failure"))
		}
	}); err != nil {
		t.Fatalf("register query callback: %v", err)
	}
	t.Cleanup(func() { _ = db.Callback().Query().Remove(cbName) })
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, nil, nil).WithScheduler(scheduler)
	handle := &fakeTaskHandle{
		msg:   common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer},
		onAck: func() { record("ack") },
	}

	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1", Handle: handle})

	if handle.acks != 1 || handle.nacks != 0 {
		t.Fatalf("settlement acks=%d nacks=%d", handle.acks, handle.nacks)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load failed task: %v", err)
	}
	if task.Status != dao.SyncStatusFail {
		t.Fatalf("task status = %s, want fail", task.Status)
	}
	select {
	case taskID := <-published:
		if taskID != "task-2" {
			t.Fatalf("published task ID = %q, want task-2", taskID)
		}
	case <-time.After(time.Second):
		t.Fatal("sibling was not published before the ack")
	}
	eventMu.Lock()
	got := append([]string(nil), events...)
	eventMu.Unlock()
	if len(got) != 2 || got[0] != "publish:task-2" || got[1] != "ack" {
		t.Fatalf("event order = %v, want [publish:task-2 ack]", got)
	}
}

type contendedLocker struct{}

func (contendedLocker) TryLock(connectorID, kbID string) (ConnectorLockLease, bool, error) {
	return ConnectorLockLease{}, false, nil
}

func (contendedLocker) Unlock(connectorID, kbID string) {}

func TestNATSTaskWorkerKeepsRestoredRetryTimer(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, &fakeSyncTaskBroker{})
	t.Cleanup(scheduler.stopTimers)
	// Leave the task SCHEDULE so the worker claims it itself, then report
	// lock contention to reach the restore path.
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, nil, contendedLocker{}).WithScheduler(scheduler)
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}}

	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1", Handle: handle})

	if handle.acks != 1 || handle.nacks != 0 {
		t.Fatalf("settlement acks=%d nacks=%d", handle.acks, handle.nacks)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load restored task: %v", err)
	}
	if task.Status != dao.SyncStatusSchedule {
		t.Fatalf("task status = %s, want schedule after restoration", task.Status)
	}
	scheduler.timerMu.Lock()
	timer := scheduler.timers["task-1"]
	scheduler.timerMu.Unlock()
	if timer == nil {
		t.Fatal("restored task timer was not registered")
	}
	if !timer.Stop() {
		t.Fatal("restored task timer was not active")
	}
}

type failingPublishBroker struct{ *fakeSyncTaskBroker }

func (b *failingPublishBroker) PublishSyncerTask(taskID string) error {
	return errors.New("temporary publish failure")
}

func TestScheduleConnectorPendingArmsRetryAfterPublishFailure(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, &failingPublishBroker{&fakeSyncTaskBroker{}})
	t.Cleanup(scheduler.stopTimers)
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, nil, nil, nil).WithScheduler(scheduler)

	worker.scheduleConnectorPendingExcept(t.Context(), "conn-1", "")

	scheduler.timerMu.Lock()
	timer := scheduler.timers["task-1"]
	scheduler.timerMu.Unlock()
	if timer == nil {
		t.Fatal("failed immediate publish did not arm a retry timer")
	}
}

func TestNATSTaskWorkerPublishesLockErrorRetryAfterCancellation(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	published := make(chan string, 1)
	broker := &fakeSyncTaskBroker{onPublish: func(taskID string) { published <- taskID }}
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, broker)
	t.Cleanup(scheduler.stopTimers)
	ctx, cancel := context.WithCancel(t.Context())
	failedReschedule := false
	worker := NewTaskWorker(
		make(chan TaskEnvelope, 1),
		taskDAO,
		taskService,
		nil,
		cancelingErrorLocker{
			cancel: cancel,
			beforeError: func() {
				if err := db.Callback().Update().Before("gorm:update").Register("test:fail_first_reschedule", func(tx *gorm.DB) {
					if failedReschedule || tx.Statement.Table != "sync_logs" {
						return
					}
					// The claim heartbeat also updates sync_logs; fail only the
					// reschedule write, which changes status.
					updates, ok := tx.Statement.Dest.(map[string]any)
					if !ok {
						return
					}
					if _, changesStatus := updates["status"]; !changesStatus {
						return
					}
					failedReschedule = true
					tx.AddError(errors.New("temporary reschedule failure"))
				}); err != nil {
					t.Fatalf("register reschedule failure callback: %v", err)
				}
			},
		},
	).WithScheduler(scheduler)
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}}

	worker.handle(ctx, TaskEnvelope{TaskID: "task-1", Handle: handle})

	if handle.acks != 1 || handle.nacks != 0 {
		t.Fatalf("settlement acks=%d nacks=%d, want ack without nack", handle.acks, handle.nacks)
	}
	if !failedReschedule {
		t.Fatal("reschedule failure callback was not exercised")
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load restored task: %v", err)
	}
	if task.Status != dao.SyncStatusSchedule {
		t.Fatalf("task status = %s, want schedule", task.Status)
	}
	scheduler.timerMu.Lock()
	timer := scheduler.timers["task-1"]
	if timer != nil {
		timer.Reset(time.Millisecond)
	}
	scheduler.timerMu.Unlock()
	if timer == nil {
		t.Fatal("lock-error retry timer was not registered")
	}

	select {
	case taskID := <-published:
		if taskID != "task-1" {
			t.Fatalf("published task ID = %q, want task-1", taskID)
		}
	case <-time.After(time.Second):
		t.Fatal("lock-error retry was not published after worker cancellation")
	}
}

func TestNATSTaskWorkerNacksWhenLockContentionRescheduleFails(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, nil, closingLocker{db: db})

	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1", Handle: handle})

	if handle.acks != 0 || handle.nacks != 1 {
		t.Fatalf("settlement acks=%d nacks=%d, want nack without ack", handle.acks, handle.nacks)
	}
}

func TestNATSTaskWorkerDoesNotRetryCompletedUnclaimedTask(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Update("status", dao.SyncStatusDone).Error; err != nil {
		t.Fatalf("mark done: %v", err)
	}

	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	scheduler := NewNATSScheduler(make(chan TaskEnvelope, 1), taskDAO, &fakeSyncTaskBroker{})
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(nil), &fakeSink{}, nil, fakeStore{}), NewConnectorLock()).WithScheduler(scheduler)
	handle := &fakeTaskHandle{msg: common.TaskMessage{TaskID: "task-1", TaskType: common.TaskTypeSyncer}}

	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1", Handle: handle})

	if handle.acks != 1 || handle.nacks != 0 {
		t.Fatalf("settlement acks=%d nacks=%d", handle.acks, handle.nacks)
	}
	scheduler.timerMu.Lock()
	_, scheduled := scheduler.timers["task-1"]
	scheduler.timerMu.Unlock()
	if scheduled {
		t.Fatalf("completed task should not be scheduled for retry")
	}
}

// TestSameConnectorDifferentKBsRunInParallel verifies one datasource can sync into different KBs concurrently.
func TestSameConnectorDifferentKBsRunInParallel(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	insertTaskContext(t, db, "conn-1", "kb-2", "task-2", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	for _, id := range []string{"task-1", "task-2"} {
		if _, _, err := taskDAO.ClaimTask(t.Context(), id, time.Now()); err != nil {
			t.Fatalf("claim %s: %v", id, err)
		}
	}
	sink := &fakeSink{delay: 100 * time.Millisecond}
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "a", UpdatedAt: time.Now()}}}}}
	queue := make(chan TaskEnvelope, 2)
	worker := NewTaskWorker(queue, taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{}), NewConnectorLock())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go worker.Run(ctx, 2)
	queue <- TaskEnvelope{TaskID: "task-1"}
	queue <- TaskEnvelope{TaskID: "task-2"}
	time.Sleep(40 * time.Millisecond)
	sink.mu.Lock()
	maxConcurrent := sink.maxConcurrent
	sink.mu.Unlock()
	if maxConcurrent < 2 {
		t.Fatalf("max concurrent same-connector different-kb sink calls = %d, want >= 2", maxConcurrent)
	}
}

// TestConnectorKBLockSerializesSyncAndPrune verifies sync and prune for the same connector/KB do not overlap.
func TestConnectorKBLockSerializesSyncAndPrune(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	now := time.Now().Add(-time.Hour).Truncate(time.Second)
	ts := now.UnixMilli()
	fromBeginning := "0"
	if err := db.Create(&entity.SyncLogs{
		ID:            "task-2",
		ConnectorID:   "conn-1",
		KbID:          "kb-1",
		TaskType:      dao.TaskTypePrune,
		Status:        dao.SyncStatusSchedule,
		FromBeginning: &fromBeginning,
		TimeStarted:   &now,
		ErrorMsg:      "",
		BaseModel:     entity.BaseModel{UpdateDate: &now, UpdateTime: &ts},
	}).Error; err != nil {
		t.Fatalf("insert prune task: %v", err)
	}
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	for _, id := range []string{"task-1", "task-2"} {
		if _, _, err := taskDAO.ClaimTask(t.Context(), id, time.Now()); err != nil {
			t.Fatalf("claim %s: %v", id, err)
		}
	}
	sink := &fakeSink{delay: 120 * time.Millisecond}
	connector := &connectormock.Connector{
		SyncBatches:  []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "a", UpdatedAt: time.Now()}}}},
		PruneBatches: []syncerconnector.PruneBatch{{Documents: []syncerconnector.SlimDocument{{SourceID: "a"}}}},
	}
	pruneService := service.NewSyncPruneService(&fakeDeleter{}, fakeStore{ids: map[string]struct{}{}})
	worker := NewTaskWorker(make(chan TaskEnvelope, 2), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, pruneService, fakeStore{}), NewConnectorLock())
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})
	}()
	waitForSinkConcurrency(t, sink, 1)
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-2"})
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-2").Error; err != nil {
		t.Fatalf("load prune task: %v", err)
	}
	if task.Status != dao.SyncStatusSchedule {
		t.Fatalf("same connector/kb prune status = %s, want schedule", task.Status)
	}
	<-done
}

func waitForSinkConcurrency(t *testing.T, sink *fakeSink, want int) {
	t.Helper()
	deadline := time.After(time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for sink concurrency >= %d", want)
		case <-ticker.C:
			sink.mu.Lock()
			current := sink.current
			sink.mu.Unlock()
			if current >= want {
				return
			}
		}
	}
}

// TestSyncRunnerSubmitsBatchesBeforeWaiting verifies source reads are not blocked by prior batch jobs.
func TestSyncRunnerSubmitsBatchesBeforeWaiting(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	markTaskRunningForTest(t, db, "task-1", nil)
	start := time.Now()
	var secondBatchAt time.Time
	connector := &connectormock.Connector{
		SyncBatches: []syncerconnector.SyncBatch{
			{Documents: []syncerconnector.SourceDocument{{SourceID: "a", UpdatedAt: start}, {SourceID: "b", UpdatedAt: start}}},
			{Documents: []syncerconnector.SourceDocument{{SourceID: "c", UpdatedAt: start}}},
		},
		OnSyncBatch: func(index int) {
			if index == 1 {
				secondBatchAt = time.Now()
			}
		},
	}
	sink := &fakeSink{delay: 80 * time.Millisecond}
	coordinator := newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{})
	taskContext, _ := taskDAO.GetTaskContext(t.Context(), "task-1")
	if _, err := coordinator.Execute(t.Context(), taskContext, testLockLease()); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if secondBatchAt.Sub(start) >= 70*time.Millisecond {
		t.Fatalf("second batch was blocked by first batch for %s", secondBatchAt.Sub(start))
	}
}

// TestSyncRunnerProcessesBatchJobsInParallel verifies source batches run as parallel BatchJobs.
func TestSyncRunnerProcessesBatchJobsInParallel(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	now := time.Now()
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{
		{Documents: []syncerconnector.SourceDocument{{SourceID: "a", UpdatedAt: now}}},
		{Documents: []syncerconnector.SourceDocument{{SourceID: "b", UpdatedAt: now}}},
		{Documents: []syncerconnector.SourceDocument{{SourceID: "c", UpdatedAt: now}}},
	}}
	sink := &fakeSink{delay: 80 * time.Millisecond}
	coordinator := newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{})
	taskContext, _ := taskDAO.GetTaskContext(t.Context(), "task-1")
	if _, err := coordinator.Execute(t.Context(), taskContext, testLockLease()); err != nil {
		t.Fatalf("execute: %v", err)
	}
	sink.mu.Lock()
	maxConcurrent := sink.maxConcurrent
	sink.mu.Unlock()
	if maxConcurrent < 2 {
		t.Fatalf("max concurrent batches = %d, want >= 2", maxConcurrent)
	}
}

// TestHash128MatchesPythonGolden verifies Python-compatible xxhash128.
func TestHash128MatchesPythonGolden(t *testing.T) {
	cases := map[string]string{
		"connector-1:source-1":      "0b66c92e6cefff918067e3c42606cda8",
		"kb-1:connector-1:source-1": "ef785a8871b90d910f42cf31a8155476",
		"":                          "99aa06d3014798d86001c324468d497f",
		"hello":                     "b5e9c1ad071b3e7fc779cfaa5e523818",
	}
	for input, want := range cases {
		if got := service.Hash128(input); got != want {
			t.Fatalf("Hash128(%q) = %s, want %s", input, got, want)
		}
	}
}

// TestFingerprintSkipsUnchangedDocument verifies unchanged docs are not fetched or upserted.
func TestFingerprintSkipsUnchangedDocument(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", map[string]any{"total_docs_indexed": int64(1)})
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	legacyID := service.Hash128("conn-1:source-1")
	store := fakeStore{ids: map[string]struct{}{legacyID: {}}, fingerprints: map[string]string{legacyID: "fp-1"}}
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "source-1", Fingerprint: "fp-1", FetchRef: &syncerconnector.FetchReference{Key: "lazy"}, UpdatedAt: time.Now()}}}}}
	sink := &fakeSink{}
	coordinator := newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, store)
	taskContext, _ := taskDAO.GetTaskContext(t.Context(), "task-1")
	if _, err := coordinator.Execute(t.Context(), taskContext, testLockLease()); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if sink.callCount() != 0 {
		t.Fatalf("sink calls = %d, want 0", sink.callCount())
	}
	var completed entity.SyncLogs
	if err := db.First(&completed, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load completed task: %v", err)
	}
	if completed.NewDocsIndexed != 0 || completed.TotalDocsIndexed != 0 {
		t.Fatalf("completed stats new/total = %d/%d, want 0/0", completed.NewDocsIndexed, completed.TotalDocsIndexed)
	}
	var next entity.SyncLogs
	if err := db.Where("id <> ? AND connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", "task-1", "conn-1", "kb-1", dao.TaskTypeSync, dao.SyncStatusSchedule).First(&next).Error; err != nil {
		t.Fatalf("load next scheduled task: %v", err)
	}
	if next.TotalDocsIndexed != 1 {
		t.Fatalf("next scheduled total docs indexed = %d, want 1", next.TotalDocsIndexed)
	}
}

// TestAutoParseFlagFlowsToSink verifies connector2kb.auto_parse is preserved.
func TestAutoParseFlagFlowsToSink(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	if err := db.Model(&entity.Connector2Kb{}).Where("connector_id = ? AND kb_id = ?", "conn-1", "kb-1").Update("auto_parse", "0").Error; err != nil {
		t.Fatalf("disable auto_parse: %v", err)
	}
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "source-1", Blob: []byte("x"), UpdatedAt: time.Now()}}}}}
	sink := &fakeSink{}
	coordinator := newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{})
	taskContext, _ := taskDAO.GetTaskContext(t.Context(), "task-1")
	if _, err := coordinator.Execute(t.Context(), taskContext, testLockLease()); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if sink.autoParseByDoc["source-1"] {
		t.Fatalf("auto_parse flowed as true, want false")
	}
}

// TestCompleteSyncSchedulesNextRun verifies completing one sync keeps the connector schedulable.
func TestCompleteSyncSchedulesNextRun(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	_ = db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("status", dao.SyncStatusRunning).Error
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	now := time.Now()
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "source-1", Blob: []byte("x"), UpdatedAt: now}}}}}
	coordinator := newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{})
	taskContext, _ := taskDAO.GetTaskContext(t.Context(), "task-1")
	if _, err := coordinator.Execute(t.Context(), taskContext, testLockLease()); err != nil {
		t.Fatalf("execute: %v", err)
	}

	var connectorRow entity.Connector
	if err := db.First(&connectorRow, "id = ?", "conn-1").Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if connectorRow.Status != dao.SyncStatusSchedule {
		t.Fatalf("connector status = %s, want schedule", connectorRow.Status)
	}
	var scheduled int64
	if err := db.Model(&entity.SyncLogs{}).
		Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", "conn-1", "kb-1", dao.TaskTypeSync, dao.SyncStatusSchedule).
		Count(&scheduled).Error; err != nil {
		t.Fatalf("count scheduled sync logs: %v", err)
	}
	if scheduled != 1 {
		t.Fatalf("scheduled sync logs = %d, want 1", scheduled)
	}
}

// TestCancelStopsRunningSync verifies a stop request prevents further work and completion.
func TestCancelStopsRunningSync(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	_ = db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("status", dao.SyncStatusRunning).Error
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	now := time.Now()
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{
		{SourceID: "source-1", Blob: []byte("one"), UpdatedAt: now},
		{SourceID: "source-2", Blob: []byte("two"), UpdatedAt: now},
	}}}}
	var cancelOnce sync.Once
	sink := &fakeSink{
		onUpsert: func(input service.DocumentUpsertInput) {
			cancelOnce.Do(func() {
				if err := db.Model(&entity.SyncLogs{}).Where("id = ?", input.TaskContext.Task.ID).Update("status", dao.SyncStatusCancel).Error; err != nil {
					t.Errorf("cancel sync log: %v", err)
				}
				if err := db.Model(&entity.Connector{}).Where("id = ?", input.TaskContext.Connector.ID).Update("status", dao.SyncStatusCancel).Error; err != nil {
					t.Errorf("cancel connector: %v", err)
				}
				time.Sleep(syncCancelCheckInterval)
			})
		},
	}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{}), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	if calls := sink.callCount(); calls != 1 {
		t.Fatalf("sink calls = %d, want 1", calls)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusCancel {
		t.Fatalf("task status = %s, want cancel", task.Status)
	}
	var scheduled int64
	if err := db.Model(&entity.SyncLogs{}).
		Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?", "conn-1", "kb-1", dao.TaskTypeSync, dao.SyncStatusSchedule).
		Count(&scheduled).Error; err != nil {
		t.Fatalf("count scheduled sync logs: %v", err)
	}
	if scheduled != 0 {
		t.Fatalf("scheduled sync logs = %d, want 0", scheduled)
	}
	var connectorRow entity.Connector
	if err := db.First(&connectorRow, "id = ?", "conn-1").Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	if connectorRow.Status != dao.SyncStatusCancel {
		t.Fatalf("connector status = %s, want cancel", connectorRow.Status)
	}
}

func TestCheckTaskCanceledDuringQuery(t *testing.T) {
	queryErr := errors.New("interrupted (9)")
	for _, tt := range []struct {
		name     string
		cancel   bool
		queryErr error
		wantErr  error
	}{
		{"canceled_query_error", true, queryErr, context.Canceled},
		{"canceled_successful_query", true, nil, context.Canceled},
		{"query_error", false, queryErr, queryErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := setupSyncerDB(t)
			insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			// Cancel as the status query returns, independent of goroutine timing.
			if err := db.Callback().Query().After("gorm:query").Register("test:cancel_status_query", func(tx *gorm.DB) {
				if tt.cancel {
					cancel()
				}
				if tt.queryErr != nil {
					tx.AddError(tt.queryErr)
				}
			}); err != nil {
				t.Fatalf("register query callback: %v", err)
			}

			if err := checkTaskCanceled(dao.NewSyncTaskDAO(db), ctx, "task-1"); !errors.Is(err, tt.wantErr) {
				t.Fatalf("checkTaskCanceled error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

// TestSyncRunnerResultWaitHonorsCancel verifies Run does not block forever waiting for job results after cancellation.
func TestSyncRunnerResultWaitHonorsCancel(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	taskContext, err := taskDAO.GetTaskContext(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("get context: %v", err)
	}
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "source-1", Blob: []byte("x"), UpdatedAt: time.Now()}}}}}
	queue := &SyncJobQueue{taskID: "task-1", jobs: make(chan *syncJob, 1)}
	runner := NewSyncRunner(SyncRunnerConfig{ItemRetryCount: 1, ItemRetryBaseDelay: time.Millisecond}, taskDAO, taskService, &fakeSink{}, service.NewDocumentIDResolver(fakeStore{}), queue, newMemorySyncCheckpointStore())

	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := runner.Run(ctx, taskContext, connector)
		result <- err
	}()

	select {
	case <-queue.jobs:
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for submitted job")
	}
	cancel()

	select {
	case err = <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run error = %v, want context canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatalf("Run did not return after cancellation")
	}
}

// TestBatchFailureDoesNotAdvanceWaterline verifies failed tasks keep poll_range_end.
func TestBatchFailureDoesNotAdvanceWaterline(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", map[string]any{"error_count": int64(2), "retry_count": int64(2), "error_class": "non_transient"})
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "bad", Blob: []byte("x"), UpdatedAt: time.Now()}}}}}
	sink := &fakeSink{errBySourceID: map[string]error{"bad": errors.New("boom")}}
	queue := make(chan TaskEnvelope, 1)
	worker := NewTaskWorker(queue, taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{}), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusFail {
		t.Fatalf("status = %s, want fail", task.Status)
	}
	if task.ErrorCount != 3 {
		t.Fatalf("error_count = %d, want 3", task.ErrorCount)
	}
	if !strings.Contains(task.ErrorMsg, "failed after 2 retries") || !strings.Contains(task.ErrorMsg, "boom") {
		t.Fatalf("error_msg = %q", task.ErrorMsg)
	}
	if task.PollRangeEnd != nil {
		t.Fatalf("poll_range_end advanced on failure")
	}
}

// TestTransientFailureReschedulesTask verifies retryable source failures keep the same task scheduled.
func TestTransientFailureReschedulesTask(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	connector := &connectormock.Connector{SyncErrAt: 1}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{}), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusSchedule {
		t.Fatalf("status = %s, want schedule", task.Status)
	}
	if task.ErrorCount != 1 {
		t.Fatalf("error_count = %d, want 1", task.ErrorCount)
	}
	if !strings.Contains(task.ErrorMsg, "unexpected EOF") {
		t.Fatalf("error_msg = %q, want unexpected EOF", task.ErrorMsg)
	}
}

// TestNonTransientFailureReschedulesTask verifies every task execution error
// (not only "transient" ones) keeps the same task scheduled for retry.
func TestNonTransientFailureReschedulesTask(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{{SourceID: "bad", Blob: []byte("x"), UpdatedAt: time.Now()}}}}}
	sink := &fakeSink{errBySourceID: map[string]error{"bad": errors.New("boom")}}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{}), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusSchedule {
		t.Fatalf("status = %s, want schedule", task.Status)
	}
	if task.ErrorCount != 1 {
		t.Fatalf("error_count = %d, want 1", task.ErrorCount)
	}
	if !strings.Contains(task.ErrorMsg, "boom") {
		t.Fatalf("error_msg = %q, want boom", task.ErrorMsg)
	}
}

// TestTransientFailureFailsAfterThreeRetries verifies whitelisted (transient)
// errors become terminal after their retry budget: 3 retries plus the final attempt.
func TestTransientFailureFailsAfterThreeRetries(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", map[string]any{"error_count": int64(3), "retry_count": int64(3), "error_class": "transient"})
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	connector := &connectormock.Connector{SyncErrAt: 1}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{}), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusFail {
		t.Fatalf("status = %s, want fail", task.Status)
	}
	if task.ErrorCount != 4 {
		t.Fatalf("error_count = %d, want 4", task.ErrorCount)
	}
	if !strings.Contains(task.ErrorMsg, "failed after 3 retries") || !strings.Contains(task.ErrorMsg, "unexpected EOF") {
		t.Fatalf("error_msg = %q", task.ErrorMsg)
	}
}

// TestEncryptedCredentialsWithoutKeyFailAfterRetries verifies a lost
// RAGFLOW_CONNECTOR_KEY ends a built-in connector task as FAIL through the
// normal retry budget, and the stored error leaks no secret.
func TestEncryptedCredentialsWithoutKeyFailAfterRetries(t *testing.T) {
	const key = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	t.Setenv(common.EnvRAGFlowConnectorKey, key)
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Updates(map[string]any{
		"source": "github",
		"config": entity.ConnectorConfig{"repository_owner": "octo", "credentials": map[string]any{"github_access_token": "tok-123"}},
	}).Error; err != nil {
		t.Fatalf("set github connector: %v", err)
	}
	var connector entity.Connector
	if err := db.First(&connector, "id = ?", "conn-1").Error; err != nil {
		t.Fatalf("load connector: %v", err)
	}
	ciphertext, _ := connector.Config["credentials"].(string)
	if !strings.HasPrefix(ciphertext, "enc:v1:") {
		t.Fatalf("stored credentials = %#v, want an enc:v1: string", connector.Config["credentials"])
	}
	t.Setenv(common.EnvRAGFlowConnectorKey, "")

	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	registry := syncerconnector.NewRegistry()
	syncerconnector.RegisterBuiltIns(registry)
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, registry, &fakeSink{}, nil, fakeStore{}), NewConnectorLock())

	var task entity.SyncLogs
	for attempt := 1; attempt <= 3; attempt++ {
		_, claimed, err := taskService.Claim(t.Context(), "task-1")
		if err != nil || !claimed {
			t.Fatalf("attempt %d: claim = (%v, %v), want (true, nil)", attempt, claimed, err)
		}
		worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})
		if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
			t.Fatalf("load task: %v", err)
		}
		if attempt < 3 && task.Status != dao.SyncStatusSchedule {
			t.Fatalf("attempt %d: status = %s, want schedule for a retry", attempt, task.Status)
		}
	}
	if task.Status != dao.SyncStatusFail {
		t.Fatalf("status = %s, want fail", task.Status)
	}
	if !strings.Contains(task.ErrorMsg, "RAGFLOW_CONNECTOR_KEY is not set") {
		t.Fatalf("error_msg = %q, want the missing key error", task.ErrorMsg)
	}
	for _, secret := range []string{strings.TrimPrefix(ciphertext, "enc:v1:"), key, "tok-123"} {
		if strings.Contains(task.ErrorMsg, secret) {
			t.Fatalf("error_msg = %q leaks %q", task.ErrorMsg, secret)
		}
	}
}

// TestErrorClassSwitchResetsRetryBudget verifies a task that switches failure
// classes starts a fresh retry budget: failures accumulated under one class
// must not consume the retries of a different class.
func TestErrorClassSwitchResetsRetryBudget(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	// The task already exhausted the non-transient budget (3 failures), then
	// hits a transient error with its own larger budget.
	markTaskRunningForTest(t, db, "task-1", map[string]any{
		"error_count": int64(3),
		"retry_count": int64(3),
		"error_class": "non_transient",
	})
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	connector := &connectormock.Connector{SyncErrAt: 1} // unexpected EOF (transient)
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{}), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusSchedule {
		t.Fatalf("status = %s, want schedule (fresh transient budget)", task.Status)
	}
	if task.ErrorCount != 4 {
		t.Fatalf("error_count = %d, want 4 (total across classes)", task.ErrorCount)
	}
	if task.RetryCount != 1 {
		t.Fatalf("retry_count = %d, want 1 (reset on class change)", task.RetryCount)
	}
	if task.ErrorClass != "transient" {
		t.Fatalf("error_class = %q, want transient", task.ErrorClass)
	}
}

// TestTransientFetchFailureSavesCompletedBatchCheckpoint verifies source failures do not discard completed batch progress.
func TestTransientFetchFailureSavesCompletedBatchCheckpoint(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	checkpoints := newMemorySyncCheckpointStore()
	firstTime := time.Date(2026, 8, 12, 1, 0, 0, 0, time.UTC)
	connector := &connectormock.Connector{
		SyncErrAt: 2,
		SyncBatches: []syncerconnector.SyncBatch{{
			Documents:  []syncerconnector.SourceDocument{{SourceID: "source-1", Blob: []byte("a"), UpdatedAt: firstTime}},
			Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-1", UpdatedAt: &firstTime, SourceID: "source-1"},
		}},
	}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinatorWithCheckpoints(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{}, checkpoints), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	state, err := checkpoints.LoadSyncCheckpoint(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if state == nil || state.Checkpoint == nil {
		t.Fatalf("checkpoint was not saved")
	}
	if state.Checkpoint.Cursor != "cursor-1" || state.Checkpoint.SourceID != "source-1" {
		t.Fatalf("checkpoint = %+v, want cursor-1/source-1", state.Checkpoint)
	}
	if state.Added != 1 {
		t.Fatalf("checkpoint added = %d, want 1", state.Added)
	}

	var task entity.SyncLogs
	if err = db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusSchedule {
		t.Fatalf("status = %s, want schedule", task.Status)
	}
}

// TestSyncCheckpointDeletedAfterSuccess verifies completed tasks remove their checkpoint.
func TestSyncCheckpointDeletedAfterSuccess(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	checkpoints := newMemorySyncCheckpointStore()

	firstTime := time.Date(2026, 8, 11, 1, 0, 0, 0, time.UTC)
	secondTime := time.Date(2026, 8, 11, 1, 1, 0, 0, time.UTC)
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{
		{
			Documents:  []syncerconnector.SourceDocument{{SourceID: "source-1", Blob: []byte("a"), UpdatedAt: firstTime}},
			Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-1", UpdatedAt: &firstTime, SourceID: "source-1"},
		},
		{
			Documents:  []syncerconnector.SourceDocument{{SourceID: "source-2", Blob: []byte("b"), UpdatedAt: secondTime}},
			Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-2", UpdatedAt: &secondTime, SourceID: "source-2"},
		},
	}}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinatorWithCheckpoints(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{}, checkpoints), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	state, err := checkpoints.LoadSyncCheckpoint(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if state != nil {
		t.Fatalf("checkpoint = %+v, want deleted", state)
	}
}

// TestSyncCheckpointStopsBeforeFailedBatch verifies failed batches do not advance the resume point.
func TestSyncCheckpointStopsBeforeFailedBatch(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	checkpoints := newMemorySyncCheckpointStore()

	firstTime := time.Date(2026, 8, 11, 1, 0, 0, 0, time.UTC)
	secondTime := time.Date(2026, 8, 11, 1, 1, 0, 0, time.UTC)
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{
		{
			Documents:  []syncerconnector.SourceDocument{{SourceID: "good", Blob: []byte("a"), UpdatedAt: firstTime}},
			Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-1", UpdatedAt: &firstTime, SourceID: "good"},
		},
		{
			Documents:  []syncerconnector.SourceDocument{{SourceID: "bad", Blob: []byte("b"), UpdatedAt: secondTime}},
			Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-2", UpdatedAt: &secondTime, SourceID: "bad"},
		},
	}}
	sink := &fakeSink{errBySourceID: map[string]error{"bad": errors.New("boom")}}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinatorWithCheckpoints(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{}, checkpoints), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	state, err := checkpoints.LoadSyncCheckpoint(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if state == nil || state.Checkpoint == nil {
		t.Fatalf("checkpoint was not saved")
	}
	if state.Checkpoint.Cursor != "cursor-1" {
		t.Fatalf("checkpoint cursor = %q, want cursor-1", state.Checkpoint.Cursor)
	}
	if state.NextCommitSeq != 2 {
		t.Fatalf("next commit seq = %d, want 2", state.NextCommitSeq)
	}
	if state.Added != 1 || state.Updated != 0 {
		t.Fatalf("checkpoint stats added/updated = %d/%d, want 1/0", state.Added, state.Updated)
	}

	markTaskRunningForTest(t, db, "task-1", nil)
	thirdTime := secondTime.Add(time.Minute)
	resumeConnector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{
		Documents:  []syncerconnector.SourceDocument{{SourceID: "second-good", Blob: []byte("c"), UpdatedAt: thirdTime}},
		Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-3", UpdatedAt: &thirdTime, SourceID: "second-good"},
	}}}
	resumeWorker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinatorWithCheckpoints(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": resumeConnector}), &fakeSink{}, nil, fakeStore{}, checkpoints), NewConnectorLock())
	resumeWorker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})
	if len(resumeConnector.SyncRequests) != 1 {
		t.Fatalf("sync requests = %d, want 1", len(resumeConnector.SyncRequests))
	}
	request := resumeConnector.SyncRequests[0]
	if request.Resume == nil || request.Resume.Cursor != "cursor-1" || request.Resume.SourceID != "good" {
		t.Fatalf("resume = %+v, want cursor-1/good", request.Resume)
	}
	if !request.WindowEnd.Equal(state.WindowEnd) {
		t.Fatalf("window end = %s, want %s", request.WindowEnd, state.WindowEnd)
	}
	var task entity.SyncLogs
	if err = db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load completed task: %v", err)
	}
	if task.Status != dao.SyncStatusDone {
		t.Fatalf("status = %s, want done", task.Status)
	}
	if task.TotalDocsIndexed != 2 {
		t.Fatalf("total docs indexed = %d, want 2", task.TotalDocsIndexed)
	}
}

// TestSyncRunnerRestartsAfterInvalidOpenSyncResume verifies a stale resume anchor restarts
// the same task window with a cleared checkpoint.
func TestSyncRunnerRestartsAfterInvalidOpenSyncResume(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	checkpoints := newMemorySyncCheckpointStore()
	windowStart := time.Date(2026, 8, 12, 1, 0, 0, 0, time.UTC)
	windowEnd := windowStart.Add(time.Hour)
	updatedAt := windowStart.Add(30 * time.Minute)
	initialCheckpoint := &syncerconnector.SyncCheckpoint{Cursor: "cursor-1", SourceID: "source-1", UpdatedAt: &updatedAt}
	if err := checkpoints.SaveSyncCheckpoint(t.Context(), "task-1", syncerconnector.SyncCheckpointState{
		Version:       1,
		TaskID:        "task-1",
		ConnectorID:   "conn-1",
		KBID:          "kb-1",
		WindowStart:   &windowStart,
		WindowEnd:     windowEnd,
		NextCommitSeq: 2,
		Checkpoint:    initialCheckpoint,
		Added:         1,
	}); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}

	source := syncerconnector.SourceDocument{SourceID: "source-2", Blob: []byte("b"), UpdatedAt: windowEnd}
	connector := &connectormock.Connector{
		OpenSyncResumeInvalidAt: 1,
		SyncBatches: []syncerconnector.SyncBatch{{
			Documents:  []syncerconnector.SourceDocument{source},
			Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-2", SourceID: "source-2", UpdatedAt: &windowEnd},
		}},
	}
	sink := &fakeSink{}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinatorWithConfigAndCheckpoints(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{}, checkpoints, SyncRunnerConfig{
		ItemRetryCount:        1,
		ItemRetryBaseDelay:    time.Millisecond,
		MaxAnchorRestartCount: 2,
	}), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	if len(connector.SyncRequests) != 2 {
		t.Fatalf("sync requests = %d, want 2", len(connector.SyncRequests))
	}
	initialRequest := connector.SyncRequests[0]
	if initialRequest.Resume == nil || initialRequest.Resume.Cursor != "cursor-1" || initialRequest.Resume.SourceID != "source-1" {
		t.Fatalf("initial resume = %+v, want cursor-1/source-1", initialRequest.Resume)
	}
	restartRequest := connector.SyncRequests[1]
	if restartRequest.Resume != nil {
		t.Fatalf("restart resume = %+v, want nil", restartRequest.Resume)
	}
	if initialRequest.TaskID != "task-1" || initialRequest.ConnectorID != "conn-1" || initialRequest.KBID != "kb-1" {
		t.Fatalf("initial request identity = %+v", initialRequest)
	}
	if restartRequest.TaskID != initialRequest.TaskID || restartRequest.ConnectorID != initialRequest.ConnectorID || restartRequest.KBID != initialRequest.KBID {
		t.Fatalf("restart request identity = %+v, want %+v", restartRequest, initialRequest)
	}
	if restartRequest.WindowStart == nil || !restartRequest.WindowStart.Equal(*initialRequest.WindowStart) || !restartRequest.WindowEnd.Equal(initialRequest.WindowEnd) {
		t.Fatalf("restart window = %+v, want same as %+v", restartRequest.WindowStart, initialRequest.WindowStart)
	}
	if sink.callCount() != 1 {
		t.Fatalf("sink calls = %d, want 1", sink.callCount())
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusDone {
		t.Fatalf("status = %s, want done", task.Status)
	}
	if task.TotalDocsIndexed != 1 {
		t.Fatalf("total docs indexed = %d, want 1", task.TotalDocsIndexed)
	}
}

// TestSyncRunnerRestartsAfterInvalidNextBatchResume verifies pending work is collected
// before the same source window is reprocessed from the beginning.
func TestSyncRunnerRestartsAfterInvalidNextBatchResume(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	checkpoints := newMemorySyncCheckpointStore()
	windowStart := time.Date(2026, 8, 12, 1, 0, 0, 0, time.UTC)
	windowEnd := windowStart.Add(time.Hour)
	if err := checkpoints.SaveSyncCheckpoint(t.Context(), "task-1", syncerconnector.SyncCheckpointState{
		Version:       1,
		TaskID:        "task-1",
		ConnectorID:   "conn-1",
		KBID:          "kb-1",
		WindowStart:   &windowStart,
		WindowEnd:     windowEnd,
		NextCommitSeq: 1,
	}); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}

	firstTime := windowStart.Add(10 * time.Minute)
	secondTime := windowStart.Add(20 * time.Minute)
	connector := &connectormock.Connector{
		NextBatchResumeInvalidAt:    2,
		NextBatchResumeFirstSession: true,
		SyncBatches: []syncerconnector.SyncBatch{
			{
				Documents:  []syncerconnector.SourceDocument{{SourceID: "source-1", Blob: []byte("a"), UpdatedAt: firstTime}},
				Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-1", SourceID: "source-1", UpdatedAt: &firstTime},
			},
			{
				Documents:  []syncerconnector.SourceDocument{{SourceID: "source-2", Blob: []byte("b"), UpdatedAt: secondTime}},
				Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-2", SourceID: "source-2", UpdatedAt: &secondTime},
			},
		},
	}
	sink := &fakeSink{}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinatorWithConfigAndCheckpoints(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{}, checkpoints, SyncRunnerConfig{
		ItemRetryCount:        1,
		ItemRetryBaseDelay:    time.Millisecond,
		MaxAnchorRestartCount: 2,
	}), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	if len(connector.SyncRequests) != 2 {
		t.Fatalf("sync requests = %d, want 2", len(connector.SyncRequests))
	}
	for _, request := range connector.SyncRequests {
		if request.Resume != nil {
			t.Fatalf("resume = %+v, want nil for full-window restart", request.Resume)
		}
		if request.WindowStart == nil || !request.WindowStart.Equal(windowStart) || !request.WindowEnd.Equal(windowEnd) {
			t.Fatalf("window = %+v/%s, want %s/%s", request.WindowStart, request.WindowEnd, windowStart, windowEnd)
		}
	}
	if sink.callCount() != 3 {
		t.Fatalf("sink calls = %d, want first-pass document plus 2 reprocessed documents", sink.callCount())
	}
	state, err := checkpoints.LoadSyncCheckpoint(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if state != nil {
		t.Fatalf("checkpoint = %+v, want deleted after success", state)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.Status != dao.SyncStatusDone {
		t.Fatalf("status = %s, want done", task.Status)
	}
	if task.TotalDocsIndexed != 2 {
		t.Fatalf("total docs indexed = %d, want 2", task.TotalDocsIndexed)
	}
}

// TestSyncRunnerStopsAfterRepeatedInvalidResumeAnchors verifies the restart budget is bounded.
func TestSyncRunnerStopsAfterRepeatedInvalidResumeAnchors(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	checkpoints := newMemorySyncCheckpointStore()
	windowStart := time.Date(2026, 8, 12, 1, 0, 0, 0, time.UTC)
	windowEnd := windowStart.Add(time.Hour)
	updatedAt := windowStart.Add(30 * time.Minute)
	if err := checkpoints.SaveSyncCheckpoint(t.Context(), "task-1", syncerconnector.SyncCheckpointState{
		Version:       1,
		TaskID:        "task-1",
		ConnectorID:   "conn-1",
		KBID:          "kb-1",
		WindowStart:   &windowStart,
		WindowEnd:     windowEnd,
		NextCommitSeq: 2,
		Checkpoint:    &syncerconnector.SyncCheckpoint{Cursor: "cursor-1", SourceID: "source-1", UpdatedAt: &updatedAt},
	}); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}

	taskContext, err := taskDAO.GetTaskContext(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("get context: %v", err)
	}
	executor := NewSyncJobExecutor(SyncJobExecutorConfig{WorkerCount: 1})
	queue, err := executor.RegisterTask(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("register task: %v", err)
	}
	defer executor.Close()
	defer queue.Close()

	connector := &connectormock.Connector{OpenSyncResumeInvalidAlways: true}
	runner := NewSyncRunner(SyncRunnerConfig{
		ItemRetryCount:        1,
		ItemRetryBaseDelay:    time.Millisecond,
		MaxAnchorRestartCount: 1,
	}, taskDAO, taskService, &fakeSink{}, service.NewDocumentIDResolver(fakeStore{}), queue, checkpoints)
	if _, err := runner.Run(t.Context(), taskContext, connector); !errors.Is(err, syncerconnector.ErrSyncResumeInvalid) {
		t.Fatalf("Run error = %v, want ErrSyncResumeInvalid", err)
	}
	if len(connector.SyncRequests) != 2 {
		t.Fatalf("sync requests = %d, want 2", len(connector.SyncRequests))
	}
	if connector.SyncRequests[0].Resume == nil || connector.SyncRequests[1].Resume != nil {
		t.Fatalf("sync request resumes = %+v / %+v, want checkpoint then nil", connector.SyncRequests[0].Resume, connector.SyncRequests[1].Resume)
	}
	state, err := checkpoints.LoadSyncCheckpoint(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if state == nil || state.RestartCount != 1 || state.Checkpoint != nil {
		t.Fatalf("checkpoint = %+v, want restart_count 1 and cleared resume", state)
	}
}

// TestSyncRunnerClampsWaterlineToWindowEnd verifies future source timestamps do not poison the next window.
func TestSyncRunnerClampsWaterlineToWindowEnd(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	start := time.Date(2026, 8, 12, 1, 0, 0, 0, time.UTC)
	markTaskRunningForTest(t, db, "task-1", map[string]any{"poll_range_start": &start})

	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	future := time.Date(2036, 6, 28, 9, 44, 0, 0, time.UTC)
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{
		Documents:  []syncerconnector.SourceDocument{{SourceID: "future", Blob: []byte("future"), UpdatedAt: future}},
		Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-future", UpdatedAt: &future, SourceID: "future"},
	}}}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{}), NewConnectorLock())
	before := time.Now().UTC()
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})
	after := time.Now().UTC().Add(time.Second)

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.PollRangeEnd == nil {
		t.Fatalf("poll_range_end is nil")
	}
	if task.PollRangeEnd.Time().Equal(future) || task.PollRangeEnd.Time().After(after) || task.PollRangeEnd.Time().Before(before.Add(-time.Second)) {
		t.Fatalf("poll_range_end = %s, want clamped to run window around %s - %s", task.PollRangeEnd.Time(), before, after)
	}
}

// TestFullSyncWaterlineUsesWindowEnd verifies successful full sync does not keep the waterline at the latest source timestamp.
func TestFullSyncWaterlineUsesWindowEnd(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	fromBeginning := "1"
	markTaskRunningForTest(t, db, "task-1", map[string]any{"from_beginning": &fromBeginning})

	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	oldSourceTime := time.Date(2025, 5, 17, 12, 39, 23, 0, time.UTC)
	connector := &connectormock.Connector{SyncBatches: []syncerconnector.SyncBatch{{
		Documents:  []syncerconnector.SourceDocument{{SourceID: "old", Blob: []byte("old"), UpdatedAt: oldSourceTime}},
		Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-old", UpdatedAt: &oldSourceTime, SourceID: "old"},
	}}}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{}), NewConnectorLock())
	before := time.Now().UTC()
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})
	after := time.Now().UTC().Add(time.Second)

	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.PollRangeEnd == nil {
		t.Fatalf("poll_range_end is nil")
	}
	if task.PollRangeEnd.Time().Equal(oldSourceTime) || task.PollRangeEnd.Time().Before(before.Add(-time.Second)) || task.PollRangeEnd.Time().After(after) {
		t.Fatalf("poll_range_end = %s, want run window around %s - %s", task.PollRangeEnd.Time(), before, after)
	}
}

// TestPruneSourceFailureDoesNotDelete verifies incomplete source listings never delete.
func TestPruneSourceFailureDoesNotDelete(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypePrune)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	deleter := &fakeDeleter{}
	pruneService := service.NewSyncPruneService(deleter, fakeStore{ids: map[string]struct{}{"stale": {}}})
	connector := &connectormock.Connector{PruneErrAt: 1, PruneBatches: []syncerconnector.PruneBatch{{Documents: []syncerconnector.SlimDocument{{SourceID: "keep"}}}}}
	queue := make(chan TaskEnvelope, 1)
	worker := NewTaskWorker(queue, taskDAO, taskService, newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, pruneService, fakeStore{}), NewConnectorLock())
	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})
	if len(deleter.deleted) != 0 {
		t.Fatalf("deleted %v despite incomplete snapshot", deleter.deleted)
	}
}

// TestPruneRetainIDsIncludeLegacyAndNew verifies PRUNE retains both ID schemes.
func TestPruneRetainIDsIncludeLegacyAndNew(t *testing.T) {
	retain := service.RetainDocumentIDs("kb-1", "conn-1", []string{"source-1"})
	legacy := service.Hash128("conn-1:source-1")
	next := service.Hash128("kb-1:conn-1:source-1")
	if _, ok := retain[legacy]; !ok {
		t.Fatalf("legacy ID missing from retain set")
	}
	if _, ok := retain[next]; !ok {
		t.Fatalf("new ID missing from retain set")
	}
}

// TestMockSessionEOF documents the mock session EOF contract.
func TestMockSessionEOF(t *testing.T) {
	session, _ := (&connectormock.Connector{}).OpenSync(t.Context(), syncerconnector.SyncRequest{})
	_, err := session.NextBatch(t.Context())
	if !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want io.EOF", err)
	}
}

// TestTaskExecutionDeadlineCapsConnectorTimeout verifies tasks cannot outlive the connector lock lease.
func TestTaskExecutionDeadlineCapsConnectorTimeout(t *testing.T) {
	now := time.Date(2026, 8, 10, 10, 0, 0, 0, time.UTC)
	taskContext := dao.SyncTaskContext{}
	taskContext.Connector.TimeoutSecs = int64(connectorLockTTL.Seconds()) + 60
	lease := ConnectorLockLease{ExpiresAt: now.Add(10 * time.Minute)}
	if got, want := taskExecutionDeadline(now, taskContext, lease), lease.ExpiresAt.Add(-connectorLockSafetyMargin); !got.Equal(want) {
		t.Fatalf("deadline = %s, want %s", got, want)
	}
	taskContext.Connector.TimeoutSecs = 30
	if got, want := taskExecutionDeadline(now, taskContext, lease), now.Add(30*time.Second); !got.Equal(want) {
		t.Fatalf("deadline = %s, want %s", got, want)
	}
	lease.ExpiresAt = now.Add(time.Second)
	if got := taskExecutionDeadline(now, taskContext, lease); !got.Equal(now) {
		t.Fatalf("deadline = %s, want %s", got, now)
	}
}

func testLockLease() ConnectorLockLease {
	return ConnectorLockLease{ExpiresAt: time.Now().Add(connectorLockTTL)}
}

// TestFetchSkippedDocumentDoesNotFailSync verifies a connector that marks one
// document as fetch-skipped still completes the task and processes the rest.
func TestFetchSkippedDocumentDoesNotFailSync(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	connector := &connectormock.Connector{
		SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{
			{SourceID: "source-bad", FetchRef: &syncerconnector.FetchReference{Key: "bad"}, UpdatedAt: time.Now()},
			{SourceID: "source-good", Blob: []byte("x"), UpdatedAt: time.Now()},
		}}},
		FetchErrs: map[string]error{"bad": fmt.Errorf("%w: 404 not found", syncerconnector.ErrDocumentSkipped)},
	}
	sink := &fakeSink{}
	coordinator := newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{})
	taskContext, _ := taskDAO.GetTaskContext(t.Context(), "task-1")
	if _, err := coordinator.Execute(t.Context(), taskContext, testLockLease()); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if sink.callCount() != 1 {
		t.Fatalf("sink calls = %d, want 1 (only the readable document)", sink.callCount())
	}
	var completed entity.SyncLogs
	if err := db.First(&completed, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load completed task: %v", err)
	}
	if completed.Status != dao.SyncStatusDone {
		t.Fatalf("task status = %q, want %q", completed.Status, dao.SyncStatusDone)
	}
}

// TestFetchSkippedDocumentRidesOnTheNextTask verifies a connector that can
// re-select failed documents lets the completion watermark advance to
// WindowEnd while the failure rides on the next task row: the retry count
// increments per run, the seed reaches OpenSync, and after
// maxFetchRetryAttempts the entry is dropped so a permanently denied path
// stops costing a fetch per task.
func TestFetchSkippedDocumentRidesOnTheNextTask(t *testing.T) {
	failedAt := time.Date(2026, 8, 10, 10, 0, 0, 0, time.UTC)
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	connector := &connectormock.Connector{
		SeedRetries: true,
		SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{
			{SourceID: "source-bad", FetchRef: &syncerconnector.FetchReference{Key: "bad"}, UpdatedAt: failedAt},
			{SourceID: "source-good", Blob: []byte("x"), UpdatedAt: failedAt},
		}}},
		FetchErrs: map[string]error{"bad": fmt.Errorf("%w: 403 forbidden", syncerconnector.ErrDocumentSkipped)},
	}
	sink := &fakeSink{}
	coordinator := newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{})

	taskID := "task-1"
	for run := 1; run <= maxFetchRetryAttempts+1; run++ {
		markTaskRunningForTest(t, db, taskID, nil)
		taskContext, err := taskDAO.GetTaskContext(t.Context(), taskID)
		if err != nil {
			t.Fatalf("load task context %s: %v", taskID, err)
		}
		requestsBefore := len(connector.SyncRequests)
		outcome, err := coordinator.Execute(t.Context(), taskContext, testLockLease())
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		taskID = outcome.NextTaskID
		if taskID == "" {
			t.Fatalf("run %d scheduled no next task", run)
		}
		var next entity.SyncLogs
		if err := db.First(&next, "id = ?", taskID).Error; err != nil {
			t.Fatalf("load next task after run %d: %v", run, err)
		}
		// The watermark advances with the clock instead of being pinned to the
		// failed document's modified time.
		if next.PollRangeStart == nil || !next.PollRangeStart.Time().After(failedAt) {
			t.Fatalf("run %d: next window start = %v, want after the failed mtime %v", run, next.PollRangeStart, failedAt)
		}
		retrySet, err := parseFetchRetrySet(next.FetchRetrySet)
		if err != nil {
			t.Fatalf("run %d: decode retry set: %v", run, err)
		}
		if run > maxFetchRetryAttempts {
			if len(retrySet) != 0 {
				t.Fatalf("run %d: retry set = %+v, want it dropped after %d failures", run, retrySet, maxFetchRetryAttempts)
			}
			continue
		}
		if len(retrySet) != 1 || retrySet[0].SourceID != "source-bad" {
			t.Fatalf("run %d: retry set = %+v, want exactly source-bad", run, retrySet)
		}
		if retrySet[0].Failures != run {
			t.Fatalf("run %d: failures = %d, want %d", run, retrySet[0].Failures, run)
		}
		// The seed must reach the connector, otherwise the advanced watermark
		// leaves the document unselected. The request for this run carries the
		// previous run's count.
		request := connector.SyncRequests[requestsBefore]
		if run == 1 {
			if len(request.RetrySources) != 0 {
				t.Fatalf("first run: OpenSync retry sources = %+v, want none", request.RetrySources)
			}
			continue
		}
		if len(request.RetrySources) != 1 || request.RetrySources[0].SourceID != "source-bad" {
			t.Fatalf("run %d: OpenSync retry sources = %+v, want source-bad", run, request.RetrySources)
		}
		if request.RetrySources[0].Failures != run-1 {
			t.Fatalf("run %d: seeded failures = %d, want %d", run, request.RetrySources[0].Failures, run-1)
		}
	}
}

// TestFetchRetrySetClearsAfterARecoveredFetch verifies the retry obligation
// ends with the failure: a document that comes back readable leaves no entry
// behind for the following task.
func TestFetchRetrySetClearsAfterARecoveredFetch(t *testing.T) {
	failedAt := time.Date(2026, 8, 10, 10, 0, 0, 0, time.UTC)
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	connector := &connectormock.Connector{
		SeedRetries: true,
		SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{
			{SourceID: "source-bad", FetchRef: &syncerconnector.FetchReference{Key: "bad"}, UpdatedAt: failedAt},
		}}},
		FetchErrs: map[string]error{"bad": fmt.Errorf("%w: 403 forbidden", syncerconnector.ErrDocumentSkipped)},
	}
	coordinator := newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), &fakeSink{}, nil, fakeStore{})

	taskContext, _ := taskDAO.GetTaskContext(t.Context(), "task-1")
	outcome, err := coordinator.Execute(t.Context(), taskContext, testLockLease())
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	var retryTask entity.SyncLogs
	if err := db.First(&retryTask, "id = ?", outcome.NextTaskID).Error; err != nil {
		t.Fatalf("load retry task: %v", err)
	}
	if retryTask.FetchRetrySet == "" {
		t.Fatalf("first run left no retry set")
	}

	delete(connector.FetchErrs, "bad")
	connector.SyncBatches = []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{
		{SourceID: "source-bad", Blob: []byte("recovered"), UpdatedAt: failedAt},
	}}}
	markTaskRunningForTest(t, db, outcome.NextTaskID, nil)
	retryContext, err := taskDAO.GetTaskContext(t.Context(), outcome.NextTaskID)
	if err != nil {
		t.Fatalf("load retry task context: %v", err)
	}
	finalOutcome, err := coordinator.Execute(t.Context(), retryContext, testLockLease())
	if err != nil {
		t.Fatalf("execute retry: %v", err)
	}
	var finalTask entity.SyncLogs
	if err := db.First(&finalTask, "id = ?", finalOutcome.NextTaskID).Error; err != nil {
		t.Fatalf("load final task: %v", err)
	}
	if finalTask.FetchRetrySet != "" {
		t.Fatalf("retry set survived a successful fetch: %s", finalTask.FetchRetrySet)
	}
}

// TestIneligibleDocumentDoesNotHoldTheWatermark verifies a document the source
// can never deliver, such as a zero-byte file, is counted as skipped without
// holding the completion watermark behind it. Holding it would start every
// later poll a day before that file's modified time and re-check the whole
// later history for as long as the file stays empty.
func TestIneligibleDocumentDoesNotHoldTheWatermark(t *testing.T) {
	staleAt := time.Date(2026, 8, 10, 10, 0, 0, 0, time.UTC)
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	connector := &connectormock.Connector{
		SyncBatches: []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{
			{SourceID: "source-empty", FetchRef: &syncerconnector.FetchReference{Key: "empty"}, UpdatedAt: staleAt},
			{SourceID: "source-good", Blob: []byte("x"), UpdatedAt: time.Now()},
		}}},
		FetchErrs: map[string]error{"empty": fmt.Errorf("%w: empty returned an empty body", syncerconnector.ErrDocumentIneligible)},
	}
	sink := &fakeSink{}
	coordinator := newCoordinator(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{})
	taskContext, _ := taskDAO.GetTaskContext(t.Context(), "task-1")
	outcome, err := coordinator.Execute(t.Context(), taskContext, testLockLease())
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if sink.callCount() != 1 {
		t.Fatalf("sink calls = %d, want 1 (only the readable document)", sink.callCount())
	}

	var nextTask entity.SyncLogs
	if err := db.First(&nextTask, "id = ?", outcome.NextTaskID).Error; err != nil {
		t.Fatalf("load next task: %v", err)
	}
	if nextTask.PollRangeStart == nil {
		t.Fatalf("next task has no window start")
	}
	if !nextTask.PollRangeStart.Time().After(staleAt) {
		t.Fatalf("watermark held behind an ineligible document: start = %v, want > %v", nextTask.PollRangeStart, staleAt)
	}
}

// TestFetchSkipHoldsCheckpointBeforeSkippedBatch verifies the persisted
// checkpoint anchor stops at the last batch before a fetch skip. The run-wide
// skip ledger lives only in memory, so an anchor saved past a skipped document
// would let a rescheduled run resume beyond it and age that document out of
// the window without ever retrying its fetch; resuming from the earlier anchor
// relists it instead.
func TestFetchSkipHoldsCheckpointBeforeSkippedBatch(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	markTaskRunningForTest(t, db, "task-1", nil)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	taskContext, err := taskDAO.GetTaskContext(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("get context: %v", err)
	}
	connector := &connectormock.Connector{
		// The third NextBatch call fails so the run aborts after the skipped
		// batch, mirroring a reschedule after a mid-run cancellation.
		SyncErrAt: 3,
		SyncBatches: []syncerconnector.SyncBatch{
			{Documents: []syncerconnector.SourceDocument{{SourceID: "source-ok", Blob: []byte("x"), UpdatedAt: time.Now()}}, Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "before-skip"}},
			{Documents: []syncerconnector.SourceDocument{{SourceID: "source-bad", FetchRef: &syncerconnector.FetchReference{Key: "bad"}, UpdatedAt: time.Now()}}, Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "past-skip"}},
			{Documents: []syncerconnector.SourceDocument{{SourceID: "source-late", Blob: []byte("y"), UpdatedAt: time.Now()}}, Checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "after"}},
		},
		FetchErrs: map[string]error{"bad": fmt.Errorf("%w: 404 not found", syncerconnector.ErrDocumentSkipped)},
	}
	sink := &fakeSink{}
	checkpoints := newMemorySyncCheckpointStore()
	coordinator := newCoordinatorWithCheckpoints(taskDAO, taskService, newTestRegistry(map[string]*connectormock.Connector{"conn-1": connector}), sink, nil, fakeStore{}, checkpoints)

	if _, err := coordinator.Execute(t.Context(), taskContext, testLockLease()); err == nil {
		t.Fatal("execute = nil error, want the aborted batch error")
	}
	persisted, err := checkpoints.LoadSyncCheckpoint(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if persisted == nil {
		t.Fatal("checkpoint missing after aborted run")
	}
	if persisted.Checkpoint == nil || persisted.Checkpoint.Cursor != "before-skip" {
		cursor := "<nil>"
		if persisted.Checkpoint != nil {
			cursor = persisted.Checkpoint.Cursor
		}
		t.Fatalf("persisted anchor = %s, want before-skip (the anchor must not advance past a fetch skip)", cursor)
	}

	// A rescheduled run reloads that anchor, so the skipped document is
	// relisted and retried once its fetch recovers.
	delete(connector.FetchErrs, "bad")
	connector.SyncErrAt = 0
	if _, err := coordinator.Execute(t.Context(), taskContext, testLockLease()); err != nil {
		t.Fatalf("retry execute: %v", err)
	}
	sawBad := false
	for _, call := range sink.calls {
		if call.SourceDocument.SourceID == "source-bad" {
			sawBad = true
		}
	}
	if !sawBad {
		t.Fatalf("retry run never upserted source-bad; sink calls = %d", len(sink.calls))
	}
}

// syncerWebDAVFile is one file served by syncerWebDAVServer.
type syncerWebDAVFile struct {
	content  string
	modified time.Time
	failGET  bool
}

// syncerWebDAVServer serves a flat WebDAV tree for SyncRunner integration tests.
type syncerWebDAVServer struct {
	server   *httptest.Server
	mu       sync.Mutex
	files    map[string]syncerWebDAVFile
	getPaths []string
}

func newSyncerWebDAVServer(t *testing.T, files map[string]syncerWebDAVFile) *syncerWebDAVServer {
	t.Helper()
	t.Setenv("ALLOW_ANY_HOST", "1")
	s := &syncerWebDAVServer{files: files}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "user" || pass != "pass" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		switch r.Method {
		case "PROPFIND":
			var body strings.Builder
			body.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)
			body.WriteString(`<D:response><D:href>/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`)
			for path, file := range s.files {
				fmt.Fprintf(&body, `<D:response><D:href>%s</D:href><D:propstat><D:prop><D:getcontentlength>%d</D:getcontentlength><D:getlastmodified>%s</D:getlastmodified></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`,
					path, len(file.content), file.modified.UTC().Format(http.TimeFormat))
			}
			body.WriteString(`</D:multistatus>`)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = io.WriteString(w, body.String())
		case "GET":
			s.getPaths = append(s.getPaths, r.URL.Path)
			file, ok := s.files[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if file.failGET {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = io.WriteString(w, file.content)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	s.server = httptest.NewServer(handler)
	t.Cleanup(s.server.Close)
	return s
}

func (s *syncerWebDAVServer) setFailGET(path string, fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file := s.files[path]
	file.failGET = fail
	s.files[path] = file
}

func (s *syncerWebDAVServer) gets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.getPaths...)
}

func (s *syncerWebDAVServer) resetGETs() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.getPaths = nil
}

func (s *syncerWebDAVServer) sourceID(path string) string {
	return "webdav:" + s.server.URL + ":" + s.server.URL + path
}

func newSyncerWebDAVRegistry(t *testing.T, server *syncerWebDAVServer) *syncerconnector.Registry {
	t.Helper()
	return newSyncerWebDAVRegistryWithBatchSize(t, server, 10)
}

func newSyncerWebDAVRegistryWithBatchSize(t *testing.T, server *syncerWebDAVServer, batchSize int) *syncerconnector.Registry {
	t.Helper()
	connector, err := syncerconnector.NewWebDAVConnector(map[string]any{
		"base_url":     server.server.URL,
		"remote_path":  "/",
		"batch_size":   batchSize,
		"allow_images": false,
		"credentials":  map[string]any{"username": "user", "password": "pass"},
	})
	if err != nil {
		t.Fatalf("new webdav connector: %v", err)
	}
	registry := syncerconnector.NewRegistry()
	registry.Register("webdav", func(ctx context.Context, taskContext dao.SyncTaskContext) (syncerconnector.Connector, error) {
		return connector, nil
	})
	return registry
}

// TestWebDAVResumedTaskVisitsRetryAttachedBeforeCheckpoint verifies the handoff
// the maintainer described: a resumed task carries a saved checkpoint at z.txt
// while another run attached a retry for a.txt, which sorts before z.txt. The
// retry must still be fetched and upserted instead of being dropped past the
// anchor.
func TestWebDAVResumedTaskVisitsRetryAttachedBeforeCheckpoint(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	server := newSyncerWebDAVServer(t, map[string]syncerWebDAVFile{
		"/a.txt": {content: "alpha", modified: now.Add(-96 * time.Hour)},
		"/z.txt": {content: "zeta", modified: now.Add(-3 * time.Hour)},
	})
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("source", "webdav").Error; err != nil {
		t.Fatalf("update connector source: %v", err)
	}
	windowStart := now.Add(-48 * time.Hour)
	windowEnd := now.Add(-2 * time.Hour)
	retrySet, err := encodeFetchRetrySet([]syncerconnector.RetrySource{{
		SourceID:  server.sourceID("/a.txt"),
		Failures:  1,
		UpdatedAt: now.Add(-96 * time.Hour),
	}})
	if err != nil {
		t.Fatalf("encode retry set: %v", err)
	}
	markTaskRunningForTest(t, db, "task-1", map[string]any{
		"poll_range_start": &windowStart,
		"fetch_retry_set":  retrySet,
	})
	anchor := server.sourceID("/z.txt")
	anchorTime := now.Add(-3 * time.Hour)
	checkpoints := newMemorySyncCheckpointStore()
	if err := checkpoints.SaveSyncCheckpoint(t.Context(), "task-1", syncerconnector.SyncCheckpointState{
		Version:       1,
		TaskID:        "task-1",
		ConnectorID:   "conn-1",
		KBID:          "kb-1",
		WindowStart:   &windowStart,
		WindowEnd:     windowEnd,
		NextCommitSeq: 2,
		Checkpoint:    &syncerconnector.SyncCheckpoint{Cursor: anchor, SourceID: anchor, UpdatedAt: &anchorTime},
	}); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	sink := &fakeSink{}
	coordinator := newCoordinatorWithCheckpoints(taskDAO, taskService, newSyncerWebDAVRegistry(t, server), sink, nil, fakeStore{}, checkpoints)
	taskContext, err := taskDAO.GetTaskContext(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load task context: %v", err)
	}
	if _, err := coordinator.Execute(t.Context(), taskContext, testLockLease()); err != nil {
		t.Fatalf("execute resumed task: %v", err)
	}
	sawGET := false
	for _, path := range server.gets() {
		if path == "/a.txt" {
			sawGET = true
		}
	}
	if !sawGET {
		t.Fatalf("GET requests = %v, want /a.txt fetched despite sorting before the checkpoint anchor", server.gets())
	}
	sawUpsert := false
	for _, call := range sink.calls {
		if call.SourceDocument.SourceID == server.sourceID("/a.txt") {
			sawUpsert = true
		}
	}
	if !sawUpsert {
		t.Fatalf("sink never upserted a.txt; calls = %d", len(sink.calls))
	}
}

// TestWebDAVTwoPollRetriesFailedFetchAndSkipsUnchangedFile verifies an ordinary
// two-poll cycle with the real WebDAV connector: the next window starts at the
// preceding WindowEnd, the failed file gets another GET after its mtime left
// the window, and an unchanged later file gets neither a GET nor an upsert.
func TestWebDAVTwoPollRetriesFailedFetchAndSkipsUnchangedFile(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	server := newSyncerWebDAVServer(t, map[string]syncerWebDAVFile{
		"/old.txt":  {content: "old", modified: now.Add(-72 * time.Hour), failGET: true},
		"/late.txt": {content: "late", modified: now.Add(-time.Hour)},
	})
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("source", "webdav").Error; err != nil {
		t.Fatalf("update connector source: %v", err)
	}
	fromBeginning := "1"
	markTaskRunningForTest(t, db, "task-1", map[string]any{
		"from_beginning": &fromBeginning,
	})
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	registry := newSyncerWebDAVRegistry(t, server)
	sink := &fakeSink{}
	coordinator := newCoordinator(taskDAO, taskService, registry, sink, nil, fakeStore{})
	taskContext, err := taskDAO.GetTaskContext(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load task context: %v", err)
	}
	outcome, err := coordinator.Execute(t.Context(), taskContext, testLockLease())
	if err != nil {
		t.Fatalf("first poll: %v", err)
	}
	if outcome.NextTaskID == "" {
		t.Fatalf("first poll scheduled no next task")
	}
	var firstTask entity.SyncLogs
	if err := db.First(&firstTask, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load first task: %v", err)
	}
	if firstTask.PollRangeEnd == nil {
		t.Fatalf("first task poll_range_end is nil")
	}
	lateSourceID := server.sourceID("/late.txt")
	lateFingerprint := ""
	for _, call := range sink.calls {
		if call.SourceDocument.SourceID == lateSourceID {
			lateFingerprint = call.SourceDocument.Fingerprint
		}
	}
	if lateFingerprint == "" {
		t.Fatalf("first poll did not upsert late.txt with a fingerprint; sink calls = %d", len(sink.calls))
	}
	var nextTask entity.SyncLogs
	if err := db.First(&nextTask, "id = ?", outcome.NextTaskID).Error; err != nil {
		t.Fatalf("load next task: %v", err)
	}
	if nextTask.PollRangeStart == nil || !nextTask.PollRangeStart.Time().Equal(firstTask.PollRangeEnd.Time()) {
		t.Fatalf("next window start = %v, want preceding WindowEnd %v", nextTask.PollRangeStart, firstTask.PollRangeEnd)
	}

	// Second poll: the failed file has recovered, and late.txt is unchanged.
	server.setFailGET("/old.txt", false)
	server.resetGETs()
	sink.calls = nil
	storedFingerprintID := service.Hash128("kb-1:conn-1:" + lateSourceID)
	secondCoordinator := newCoordinator(taskDAO, taskService, registry, sink, nil, fakeStore{
		fingerprints: map[string]string{storedFingerprintID: lateFingerprint},
	})
	markTaskRunningForTest(t, db, outcome.NextTaskID, nil)
	secondContext, err := taskDAO.GetTaskContext(t.Context(), outcome.NextTaskID)
	if err != nil {
		t.Fatalf("load second task context: %v", err)
	}
	secondOutcome, err := secondCoordinator.Execute(t.Context(), secondContext, testLockLease())
	if err != nil {
		t.Fatalf("second poll: %v", err)
	}
	secondGets := server.gets()
	oldGET := false
	lateGET := false
	for _, path := range secondGets {
		switch path {
		case "/old.txt":
			oldGET = true
		case "/late.txt":
			lateGET = true
		}
	}
	if !oldGET {
		t.Fatalf("second poll GET requests = %v, want the recovered old.txt fetched again", secondGets)
	}
	if lateGET {
		t.Fatalf("second poll GET requests = %v, want no GET for unchanged late.txt", secondGets)
	}
	oldUpsert := false
	lateUpsert := false
	for _, call := range sink.calls {
		switch call.SourceDocument.SourceID {
		case server.sourceID("/old.txt"):
			oldUpsert = true
		case lateSourceID:
			lateUpsert = true
		}
	}
	if !oldUpsert {
		t.Fatalf("second poll did not upsert recovered old.txt")
	}
	if lateUpsert {
		t.Fatalf("second poll upserted unchanged late.txt")
	}
	var secondTask entity.SyncLogs
	if err := db.First(&secondTask, "id = ?", outcome.NextTaskID).Error; err != nil {
		t.Fatalf("load second task: %v", err)
	}
	if secondOutcome.NextTaskID == "" {
		t.Fatalf("second poll scheduled no next task")
	}
	var thirdTask entity.SyncLogs
	if err := db.First(&thirdTask, "id = ?", secondOutcome.NextTaskID).Error; err != nil {
		t.Fatalf("load third task: %v", err)
	}
	if thirdTask.PollRangeStart == nil || secondTask.PollRangeEnd == nil || !thirdTask.PollRangeStart.Time().Equal(secondTask.PollRangeEnd.Time()) {
		t.Fatalf("third window start = %v, want second WindowEnd %v", thirdTask.PollRangeStart, secondTask.PollRangeEnd)
	}
}

// TestWebDAVResumedOlderTaskKeepsFreshScanRetry reproduces the ordering where
// a resumed older scan completes while a fresher scan's next task already
// carries a pending retry for a document the older scan never visited. The
// older task's completion must keep that retry and its failure count, and the
// scheduled task must still fetch and upsert the recovered document.
func TestWebDAVResumedOlderTaskKeepsFreshScanRetry(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	server := newSyncerWebDAVServer(t, map[string]syncerWebDAVFile{
		"/a.txt": {content: "alpha", modified: now.Add(-72 * time.Hour), failGET: true},
		"/z.txt": {content: "zeta", modified: now.Add(-3 * time.Hour)},
	})
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-a", dao.TaskTypeSync)
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("source", "webdav").Error; err != nil {
		t.Fatalf("update connector source: %v", err)
	}
	windowStart := now.Add(-48 * time.Hour)
	windowEnd := now.Add(-2 * time.Hour)
	anchor := server.sourceID("/z.txt")
	anchorTime := now.Add(-3 * time.Hour)
	checkpoints := newMemorySyncCheckpointStore()
	if err := checkpoints.SaveSyncCheckpoint(t.Context(), "task-a", syncerconnector.SyncCheckpointState{
		Version:       1,
		TaskID:        "task-a",
		ConnectorID:   "conn-1",
		KBID:          "kb-1",
		WindowStart:   &windowStart,
		WindowEnd:     windowEnd,
		NextCommitSeq: 2,
		Checkpoint:    &syncerconnector.SyncCheckpoint{Cursor: anchor, SourceID: anchor, UpdatedAt: &anchorTime},
	}); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-a").Updates(map[string]any{
		"status":           dao.SyncStatusFail,
		"poll_range_start": &windowStart,
	}).Error; err != nil {
		t.Fatalf("mark task-a failed: %v", err)
	}

	// A fresh scan already completed and scheduled task-c with a.txt pending.
	insertSyncLog(t, db, "conn-1", "kb-1", "task-c", dao.TaskTypeSync)
	pendingRetry, err := encodeFetchRetrySet([]syncerconnector.RetrySource{{
		SourceID:  server.sourceID("/a.txt"),
		Failures:  1,
		UpdatedAt: now.Add(-72 * time.Hour),
	}})
	if err != nil {
		t.Fatalf("encode pending retry set: %v", err)
	}
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-c").Updates(map[string]any{
		"poll_range_start": &windowEnd,
		"fetch_retry_set":  pendingRetry,
	}).Error; err != nil {
		t.Fatalf("seed task-c retry set: %v", err)
	}

	if err := dao.NewConnectorDAO().ResumeFailedSyncTask(t.Context(), db, "conn-1", "kb-1", "task-a"); err != nil {
		t.Fatalf("resume failed task: %v", err)
	}
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	_, claimed, err := taskService.Claim(t.Context(), "task-a")
	if err != nil || !claimed {
		t.Fatalf("claim resumed task-a = %v, err = %v", claimed, err)
	}
	registry := newSyncerWebDAVRegistry(t, server)
	sink := &fakeSink{}
	coordinator := newCoordinatorWithCheckpoints(taskDAO, taskService, registry, sink, nil, fakeStore{}, checkpoints)
	taskContext, err := taskDAO.GetTaskContext(t.Context(), "task-a")
	if err != nil {
		t.Fatalf("load task-a context: %v", err)
	}
	outcome, err := coordinator.Execute(t.Context(), taskContext, testLockLease())
	if err != nil {
		t.Fatalf("execute resumed task-a: %v", err)
	}
	if outcome.NextTaskID != "task-c" {
		t.Fatalf("next task = %q, want the existing scheduled task-c", outcome.NextTaskID)
	}

	assertPendingRetry := func(label string, raw string) {
		t.Helper()
		retries, err := parseFetchRetrySet(raw)
		if err != nil {
			t.Fatalf("%s: decode retry set: %v", label, err)
		}
		if len(retries) != 1 || retries[0].SourceID != server.sourceID("/a.txt") || retries[0].Failures != 1 {
			t.Fatalf("%s: retry set = %+v, want a.txt with 1 failure", label, retries)
		}
	}
	var scheduled entity.SyncLogs
	if err := db.First(&scheduled, "id = ?", "task-c").Error; err != nil {
		t.Fatalf("load task-c: %v", err)
	}
	assertPendingRetry("scheduled task-c", scheduled.FetchRetrySet)
	var done entity.SyncLogs
	if err := db.First(&done, "id = ?", "task-a").Error; err != nil {
		t.Fatalf("load task-a: %v", err)
	}
	assertPendingRetry("completed task-a", done.FetchRetrySet)

	// The recovered GET must happen when task-c runs its pending retry.
	server.setFailGET("/a.txt", false)
	server.resetGETs()
	sink.calls = nil
	_, claimed, err = taskService.Claim(t.Context(), "task-c")
	if err != nil || !claimed {
		t.Fatalf("claim task-c = %v, err = %v", claimed, err)
	}
	cContext, err := taskDAO.GetTaskContext(t.Context(), "task-c")
	if err != nil {
		t.Fatalf("load task-c context: %v", err)
	}
	if _, err := coordinator.Execute(t.Context(), cContext, testLockLease()); err != nil {
		t.Fatalf("execute task-c: %v", err)
	}
	sawGET := false
	for _, path := range server.gets() {
		if path == "/a.txt" {
			sawGET = true
		}
	}
	if !sawGET {
		t.Fatalf("GET requests = %v, want /a.txt fetched from the preserved retry", server.gets())
	}
	sawUpsert := false
	for _, call := range sink.calls {
		if call.SourceDocument.SourceID == server.sourceID("/a.txt") {
			sawUpsert = true
		}
	}
	if !sawUpsert {
		t.Fatalf("task-c never upserted a.txt; calls = %d", len(sink.calls))
	}
}

// TestWebDAVBatchErrorContinuesLaterBatches covers the five-batch regression:
// the first batch of a bounded WebDAV scan fails processing, yet the runner
// still drains and submits every later batch before returning that error. The
// last batch must upsert its file while the checkpoint and watermark stay
// unadvanced at the failure.
func TestWebDAVBatchErrorContinuesLaterBatches(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	files := map[string]syncerWebDAVFile{
		"/a.log": {content: "log", modified: now.Add(-time.Hour)},
	}
	for i := 1; i <= 8; i++ {
		files[fmt.Sprintf("/t%d.txt", i)] = syncerWebDAVFile{content: "x", modified: now.Add(-time.Hour)}
	}
	server := newSyncerWebDAVServer(t, files)
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	if err := db.Model(&entity.Connector{}).Where("id = ?", "conn-1").Update("source", "webdav").Error; err != nil {
		t.Fatalf("update connector source: %v", err)
	}
	fromBeginning := "1"
	markTaskRunningForTest(t, db, "task-1", map[string]any{
		"from_beginning": &fromBeginning,
	})
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	registry := newSyncerWebDAVRegistryWithBatchSize(t, server, 2)
	sink := &fakeSink{errBySourceID: map[string]error{
		server.sourceID("/a.log"): errors.New("unsupported file type"),
	}}
	checkpoints := newMemorySyncCheckpointStore()
	coordinator := newCoordinatorWithCheckpoints(taskDAO, taskService, registry, sink, nil, fakeStore{}, checkpoints)
	taskContext, err := taskDAO.GetTaskContext(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load task context: %v", err)
	}
	if _, err := coordinator.Execute(t.Context(), taskContext, testLockLease()); err == nil {
		t.Fatal("execute returned nil error, want the first batch processing error")
	}

	upserted := make(map[string]bool)
	for _, call := range sink.calls {
		upserted[call.SourceDocument.SourceID] = true
	}
	for i := 1; i <= 8; i++ {
		sourceID := server.sourceID(fmt.Sprintf("/t%d.txt", i))
		if !upserted[sourceID] {
			t.Fatalf("file %d was not upserted after an earlier batch failed", i)
		}
	}
	persisted, err := checkpoints.LoadSyncCheckpoint(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if persisted == nil || persisted.Checkpoint != nil {
		anchor := "<nil>"
		if persisted != nil && persisted.Checkpoint != nil {
			anchor = persisted.Checkpoint.Cursor
		}
		t.Fatalf("persisted anchor = %s, want unadvanced after the failure", anchor)
	}
	var task entity.SyncLogs
	if err := db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if task.PollRangeEnd != nil {
		t.Fatalf("poll_range_end = %v, want unadvanced after a failed batch", task.PollRangeEnd)
	}
	if task.Status != dao.SyncStatusRunning {
		t.Fatalf("task status = %s, want running (completion must not run)", task.Status)
	}
	var count int64
	if err := db.Model(&entity.SyncLogs{}).Where("connector_id = ? AND kb_id = ?", "conn-1", "kb-1").Count(&count).Error; err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if count != 1 {
		t.Fatalf("task count = %d, want no next task scheduled after a failed batch", count)
	}
}

func TestSyncCheckpointConfigRevisionRestartsSameWindow(t *testing.T) {
	for _, exhausted := range []bool{false, true} {
		t.Run(fmt.Sprintf("exhausted=%v", exhausted), func(t *testing.T) {
			store := newMemorySyncCheckpointStore()
			windowStart := time.Now().UTC().Add(-time.Hour)
			windowEnd := windowStart.Add(30 * time.Minute)
			state := syncerconnector.SyncCheckpointState{
				Version: 1, TaskID: "task", ConnectorID: "connector", KBID: "kb", ConfigRevision: 1,
				WindowStart: &windowStart, WindowEnd: windowEnd, NextCommitSeq: 4,
				Checkpoint: &syncerconnector.SyncCheckpoint{SourceID: "old-anchor"}, Added: 3,
			}
			if exhausted {
				state.RestartCount = 2
			}
			if err := store.SaveSyncCheckpoint(t.Context(), "task", state); err != nil {
				t.Fatal(err)
			}
			runner := &SyncRunner{config: SyncRunnerConfig{MaxAnchorRestartCount: 2}, checkpoints: store}
			taskContext := dao.SyncTaskContext{Task: entity.SyncLogs{ID: "task"}, Connector: entity.Connector{ID: "connector", ConfigRevision: 2}, Knowledgebase: entity.Knowledgebase{ID: "kb"}}
			got, err := runner.prepareCheckpoint(t.Context(), taskContext, nil, time.Now().UTC())
			if exhausted {
				if err == nil {
					t.Fatal("exhausted config revision restart was accepted")
				}
				return
			}
			if err != nil || got.Checkpoint != nil || got.Added != 0 || got.NextCommitSeq != 1 || got.ConfigRevision != 2 || got.RestartCount != 1 {
				t.Fatalf("reset checkpoint=%+v, err=%v", got, err)
			}
			if got.WindowStart == nil || !got.WindowStart.Equal(windowStart) || !got.WindowEnd.Equal(windowEnd) {
				t.Fatalf("config revision reset changed fixed window: %+v", got)
			}
			persisted, err := store.LoadSyncCheckpoint(t.Context(), "task")
			if err != nil || persisted.ConfigRevision != 2 || persisted.Checkpoint != nil {
				t.Fatalf("persisted checkpoint=%+v, err=%v", persisted, err)
			}
		})
	}
}
