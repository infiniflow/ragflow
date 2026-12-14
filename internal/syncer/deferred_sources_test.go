//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package syncer

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
	"ragflow/internal/syncer/connector/mock"
)

// assertStoreSafeKey checks the token shape the checkpoint bucket accepts:
// dot-separated tokens of letters, digits, '-' and '_'.
func assertStoreSafeKey(t *testing.T, key string) {
	t.Helper()
	if key == "" {
		t.Fatal("deferred key is empty")
	}
	for _, token := range strings.Split(key, ".") {
		if token == "" {
			t.Fatalf("deferred key %q has an empty token", key)
		}
		for _, r := range token {
			switch {
			case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '-', r == '_':
			default:
				t.Fatalf("deferred key %q contains %q, which the checkpoint store rejects", key, r)
			}
		}
	}
}

func TestDeferredSyncKeyUsesStoreSafeTokens(t *testing.T) {
	taskContext := dao.SyncTaskContext{
		Connector:     entity.Connector{ID: "conn:1"},
		Knowledgebase: entity.Knowledgebase{ID: "kb 2"},
	}

	key := deferredSyncKey(taskContext)

	assertStoreSafeKey(t, key)
	if !strings.HasPrefix(key, deferredKeyPrefix) {
		t.Fatalf("deferred key %q does not carry the %q prefix", key, deferredKeyPrefix)
	}
}

func TestDeferredSyncKeySeparatesIdsThatSanitizeAlike(t *testing.T) {
	first := deferredSyncKey(dao.SyncTaskContext{
		Connector:     entity.Connector{ID: "conn:1"},
		Knowledgebase: entity.Knowledgebase{ID: "kb-1"},
	})
	second := deferredSyncKey(dao.SyncTaskContext{
		Connector:     entity.Connector{ID: "conn-1"},
		Knowledgebase: entity.Knowledgebase{ID: "kb-1"},
	})

	if first == second {
		t.Fatalf("distinct connector ids produced the same deferred key %q", first)
	}
	assertStoreSafeKey(t, first)
	assertStoreSafeKey(t, second)
}

func TestDeferredSyncKeyIsStableForPlainIds(t *testing.T) {
	taskContext := dao.SyncTaskContext{
		Connector:     entity.Connector{ID: "conn-1"},
		Knowledgebase: entity.Knowledgebase{ID: "kb-1"},
	}

	if got, want := deferredSyncKey(taskContext), "deferred.conn-1.kb-1"; got != want {
		t.Fatalf("deferred key = %q, want %q", got, want)
	}
}

func TestMergeDeferredSourcesDeduplicatesInOrder(t *testing.T) {
	merged, tooMany := mergeDeferredSources([]string{"a", "b"}, []string{"b", "c", ""}, nil)

	if tooMany {
		t.Fatal("merge reported the set limit for three ids")
	}
	if got, want := strings.Join(merged, ","), "a,b,c"; got != want {
		t.Fatalf("merged = %q, want %q", got, want)
	}
}

func TestMergeDeferredSourcesReportsLimit(t *testing.T) {
	ids := make([]string, 0, deferredSourceLimit+1)
	for i := 0; i <= deferredSourceLimit; i++ {
		ids = append(ids, fmt.Sprintf("source-%d", i))
	}

	if _, tooMany := mergeDeferredSources(ids); !tooMany {
		t.Fatalf("merge accepted %d ids, want the %d limit reported", len(ids), deferredSourceLimit)
	}
}

func TestSaveDeferredSourcesRetiresRecoveredSources(t *testing.T) {
	store := newMemorySyncCheckpointStore()
	runner := NewSyncRunner(SyncRunnerConfig{}, nil, nil, nil, nil, nil, store)
	taskContext := dao.SyncTaskContext{
		Task:          entity.SyncLogs{ID: "task-1"},
		Connector:     entity.Connector{ID: "conn-1"},
		Knowledgebase: entity.Knowledgebase{ID: "kb-1"},
	}

	if err := runner.saveDeferredSources(t.Context(), taskContext, []string{"a", "b"}); err != nil {
		t.Fatalf("save deferred sources: %v", err)
	}
	// A recovered source is simply absent from the next poll's failures.
	if err := runner.saveDeferredSources(t.Context(), taskContext, []string{"b"}); err != nil {
		t.Fatalf("save deferred sources: %v", err)
	}

	deferred, err := runner.loadDeferredSources(t.Context(), taskContext)
	if err != nil {
		t.Fatalf("load deferred sources: %v", err)
	}
	if got, want := strings.Join(deferred, ","), "b"; got != want {
		t.Fatalf("deferred sources = %q, want %q", got, want)
	}

	if err := runner.saveDeferredSources(t.Context(), taskContext, nil); err != nil {
		t.Fatalf("clear deferred sources: %v", err)
	}
	if deferred, err = runner.loadDeferredSources(t.Context(), taskContext); err != nil {
		t.Fatalf("load deferred sources: %v", err)
	}
	if len(deferred) != 0 {
		t.Fatalf("deferred sources after recovery = %v, want none", deferred)
	}
}

func TestSaveDeferredSourcesRejectsOversizedSet(t *testing.T) {
	store := newMemorySyncCheckpointStore()
	runner := NewSyncRunner(SyncRunnerConfig{}, nil, nil, nil, nil, nil, store)
	taskContext := dao.SyncTaskContext{
		Task:          entity.SyncLogs{ID: "task-1"},
		Connector:     entity.Connector{ID: "conn-1"},
		Knowledgebase: entity.Knowledgebase{ID: "kb-1"},
	}
	ids := make([]string, 0, deferredSourceLimit+1)
	for i := 0; i <= deferredSourceLimit; i++ {
		ids = append(ids, fmt.Sprintf("source-%d", i))
	}

	err := runner.saveDeferredSources(t.Context(), taskContext, ids)

	if err == nil {
		t.Fatal("save deferred sources accepted more ids than the limit allows")
	}
	if !strings.Contains(err.Error(), "limit") {
		t.Fatalf("error = %v, want it to name the limit", err)
	}
	if deferred, loadErr := runner.loadDeferredSources(t.Context(), taskContext); loadErr != nil {
		t.Fatalf("load deferred sources: %v", loadErr)
	} else if len(deferred) != 0 {
		t.Fatalf("oversized set was written: %v", deferred)
	}
}

func TestCollectResultsCommitsDeferredSourcesWithCursor(t *testing.T) {
	store := newMemorySyncCheckpointStore()
	runner := NewSyncRunner(SyncRunnerConfig{}, nil, nil, nil, nil, nil, store)
	checkpointState := syncerconnector.SyncCheckpointState{Version: 1, TaskID: "task-1", NextCommitSeq: 1}
	stats := service.SyncStats{}
	deferred := []string{}

	firstDeferred := []string{"source-a"}
	firstResult := make(chan syncJobResult, 1)
	firstResult <- syncJobResult{checkpoint: &syncerconnector.SyncCheckpoint{Cursor: "cursor-1", SourceID: "source-1"}}
	close(firstResult)
	batches := []batchJob{{results: firstResult, deferred: &firstDeferred}}

	if err := runner.collectResults(t.Context(), "task-1", batches, &checkpointState, &stats, &deferred); err != nil {
		t.Fatalf("collect results: %v", err)
	}

	stored, err := store.LoadSyncCheckpoint(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if stored == nil {
		t.Fatal("checkpoint was not saved")
	}
	if got, want := strings.Join(stored.Deferred, ","), "source-a"; got != want {
		t.Fatalf("committed deferred sources = %q, want %q", got, want)
	}
	if got, want := strings.Join(deferred, ","), "source-a"; got != want {
		t.Fatalf("poll deferred sources = %q, want %q", got, want)
	}

	// A later batch that fails leaves the earlier cursor and its deferred source
	// in the checkpoint, so a resume still selects that source.
	failing := make(chan syncJobResult, 1)
	failing <- syncJobResult{err: errors.New("sink write failed")}
	close(failing)
	emptyDeferred := []string{}
	batches = []batchJob{{results: failing, deferred: &emptyDeferred}}
	if err := runner.collectResults(t.Context(), "task-1", batches, &checkpointState, &stats, &deferred); err == nil {
		t.Fatal("collect results accepted a failing batch")
	}

	resumed, err := store.LoadSyncCheckpoint(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}
	if got, want := strings.Join(resumed.Deferred, ","), "source-a"; got != want {
		t.Fatalf("checkpoint deferred sources after a later failure = %q, want %q", got, want)
	}
	if resumed.Checkpoint == nil || resumed.Checkpoint.Cursor != "cursor-1" {
		t.Fatalf("checkpoint cursor = %+v, want cursor-1", resumed.Checkpoint)
	}
}

func TestNonReselectingSessionFailsTheTask(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	if err := db.Model(&entity.SyncLogs{}).Where("id = ?", "task-1").Update("status", dao.SyncStatusRunning).Error; err != nil {
		t.Fatalf("set running: %v", err)
	}

	modified := time.Now().Add(-30 * time.Minute).UTC().Truncate(time.Second)
	flaky := syncerconnector.SourceDocument{SourceID: "flaky", FetchRef: &syncerconnector.FetchReference{Key: "flaky"}, UpdatedAt: modified}
	connector := &mock.Connector{
		SyncBatches:        []syncerconnector.SyncBatch{{Documents: []syncerconnector.SourceDocument{flaky}}},
		FetchBlobs:         map[string][]byte{"flaky": []byte("flaky body")},
		FetchErr:           map[string]error{"flaky": errors.New("webdav request failed with status 503")},
		NoDeferredReselect: true,
	}
	store := newMemorySyncCheckpointStore()
	sink := &fakeSink{}
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService,
		newCoordinatorWithCheckpoints(taskDAO, taskService, newTestRegistry(map[string]*mock.Connector{"conn-1": connector}), sink, nil, fakeStore{}, store),
		NewConnectorLock())

	worker.handle(t.Context(), TaskEnvelope{TaskID: "task-1"})

	taskContext, err := taskDAO.GetTaskContext(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("task context: %v", err)
	}
	runner := NewSyncRunner(SyncRunnerConfig{}, taskDAO, taskService, sink, service.NewDocumentIDResolver(fakeStore{}), nil, store)
	deferred, err := runner.loadDeferredSources(t.Context(), taskContext)
	if err != nil {
		t.Fatalf("load deferred sources: %v", err)
	}
	if len(deferred) != 0 {
		t.Fatalf("deferred sources = %v, want none for a connector that cannot reselect", deferred)
	}
}
