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
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"golang.org/x/net/webdav"

	"ragflow/internal/dao"
	natsengine "ragflow/internal/engine/nats"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
)

// newProductionCheckpointStore starts an embedded NATS server and returns the
// checkpoint store the syncer uses in production, so the recovery test exercises
// the same key rules the deployed store enforces.
func newProductionCheckpointStore(t *testing.T) *natsengine.NatsEngine {
	t.Helper()
	opts := &server.Options{Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true}
	embedded, err := server.NewServer(opts)
	if err != nil {
		t.Fatalf("create embedded NATS server: %v", err)
	}
	embedded.Start()
	if !embedded.ReadyForConnections(10 * time.Second) {
		embedded.Shutdown()
		t.Fatal("embedded NATS server did not become ready")
	}
	t.Cleanup(func() {
		embedded.Shutdown()
		embedded.WaitForShutdown()
	})
	engine := natsengine.NewNatsEngine("127.0.0.1", embedded.Addr().(*net.TCPAddr).Port)
	if err := engine.Init(); err != nil {
		t.Fatalf("checkpoint store init: %v", err)
	}
	return engine
}

// TestScheduledWebDAVRecoveryEndToEnd drives three scheduled WebDAV polls
// through the production checkpoint store: the first poll exhausts its retries
// on one file, the second ingests that file at its original Last-Modified next
// to a newly added one, and the third poll skips both.
func TestScheduledWebDAVRecoveryEndToEnd(t *testing.T) {
	restoreLoopback := syncerconnector.EnableLoopbackForTest()
	t.Cleanup(restoreLoopback)

	store := newProductionCheckpointStore(t)

	dir := t.TempDir()
	recoveredModified := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	if err := os.WriteFile(filepath.Join(dir, "recovered.txt"), []byte("recovered body"), 0o644); err != nil {
		t.Fatalf("write recovered file: %v", err)
	}
	if err := os.Chtimes(filepath.Join(dir, "recovered.txt"), recoveredModified, recoveredModified); err != nil {
		t.Fatalf("set recovered mtime: %v", err)
	}

	var failuresLeft atomic.Int64
	failuresLeft.Store(1 << 20)
	fileServer := &webdav.Handler{FileSystem: webdav.Dir(dir), LockSystem: webdav.NewMemLS()}
	webdavServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/recovered.txt") && failuresLeft.Add(-1) >= 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fileServer.ServeHTTP(w, r)
	}))
	t.Cleanup(webdavServer.Close)

	connector, err := syncerconnector.NewWebDAVConnector(map[string]any{
		"base_url":     webdavServer.URL,
		"remote_path":  "/",
		"batch_size":   2,
		"allow_images": false,
		"credentials":  map[string]any{"username": "user", "password": "pass"},
	})
	if err != nil {
		t.Fatalf("NewWebDAVConnector: %v", err)
	}

	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-1", "kb-1", "task-1", dao.TaskTypeSync)
	taskDAO := dao.NewSyncTaskDAO(db)
	taskService := service.NewSyncTaskService(taskDAO)
	registry := syncerconnector.NewRegistry()
	registry.Register("mock", func(ctx context.Context, taskContext dao.SyncTaskContext) (syncerconnector.Connector, error) {
		return connector, nil
	})
	sink := &fakeSink{}
	coordinator := newCoordinatorWithConfigAndCheckpoints(taskDAO, taskService, registry, sink, nil, fakeStore{}, store,
		SyncRunnerConfig{ItemRetryCount: 2, ItemRetryBaseDelay: time.Millisecond})
	worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, taskService, coordinator, NewConnectorLock())

	runPoll := func(taskID string) {
		t.Helper()
		if err := db.Model(&entity.SyncLogs{}).Where("id = ?", taskID).Update("status", dao.SyncStatusRunning).Error; err != nil {
			t.Fatalf("set %s running: %v", taskID, err)
		}
		worker.handle(t.Context(), TaskEnvelope{TaskID: taskID})
	}
	// nextPoll returns the task the completed poll scheduled for the next run.
	// It carries the poll window the previous run committed, which is what makes
	// a later poll skip the files it already ingested.
	nextPoll := func() string {
		t.Helper()
		var scheduled entity.SyncLogs
		if err := db.Where("connector_id = ? AND kb_id = ? AND task_type = ? AND status = ?",
			"conn-1", "kb-1", dao.TaskTypeSync, dao.SyncStatusSchedule).
			Order("update_time DESC").First(&scheduled).Error; err != nil {
			t.Fatalf("find scheduled poll: %v", err)
		}
		if scheduled.PollRangeStart == nil || scheduled.PollRangeStart.Time().IsZero() {
			t.Fatalf("scheduled poll %s has no window start", scheduled.ID)
		}
		return scheduled.ID
	}

	// Poll 1: the only file cannot be fetched, so it is deferred and the task
	// still completes.
	runPoll("task-1")
	if len(sink.calls) != 0 {
		t.Fatalf("poll 1 synced %d documents, want none", len(sink.calls))
	}
	taskContext, err := taskDAO.GetTaskContext(t.Context(), "task-1")
	if err != nil {
		t.Fatalf("task context: %v", err)
	}
	runner := NewSyncRunner(SyncRunnerConfig{}, taskDAO, taskService, sink, service.NewDocumentIDResolver(fakeStore{}), nil, store)
	deferred, err := runner.loadDeferredSources(t.Context(), taskContext)
	if err != nil {
		t.Fatalf("load deferred sources: %v", err)
	}
	if len(deferred) != 1 {
		t.Fatalf("deferred sources = %v, want the one failed file", deferred)
	}

	// Poll 2: the failing file recovers and a new healthy file appears inside
	// the window.
	failuresLeft.Store(0)
	// The next poll's window starts at the instant the previous poll ended, and
	// a source must be strictly newer than that to be selected, so let the clock
	// move past the second the first poll closed on.
	time.Sleep(1100 * time.Millisecond)
	newModified := time.Now().UTC().Truncate(time.Second)
	if err := os.WriteFile(filepath.Join(dir, "healthy.txt"), []byte("healthy body"), 0o644); err != nil {
		t.Fatalf("write healthy file: %v", err)
	}
	if err := os.Chtimes(filepath.Join(dir, "healthy.txt"), newModified, newModified); err != nil {
		t.Fatalf("set healthy mtime: %v", err)
	}
	runPoll(nextPoll())

	syncedAt := map[string]time.Time{}
	for _, call := range sink.calls {
		syncedAt[call.SourceDocument.SourceID] = call.SourceDocument.UpdatedAt
	}
	if len(syncedAt) != 2 {
		t.Fatalf("poll 2 synced %d documents, want the recovered and the new file", len(syncedAt))
	}
	recoveredSeen := false
	for sourceID, updatedAt := range syncedAt {
		if strings.HasSuffix(sourceID, "/recovered.txt") {
			recoveredSeen = true
			if !updatedAt.Equal(recoveredModified) {
				t.Fatalf("recovered file updated_at = %s, want its original %s", updatedAt, recoveredModified)
			}
		}
	}
	if !recoveredSeen {
		t.Fatalf("poll 2 did not ingest the recovered file: %v", syncedAt)
	}

	lastCompleted, err := taskDAO.GetTaskContext(t.Context(), nextPoll())
	if err != nil {
		t.Fatalf("task context: %v", err)
	}
	deferred, err = runner.loadDeferredSources(t.Context(), lastCompleted)
	if err != nil {
		t.Fatalf("load deferred sources: %v", err)
	}
	if len(deferred) != 0 {
		t.Fatalf("deferred sources after recovery = %v, want none", deferred)
	}

	// Poll 3: both files are outside the window and neither is deferred, so
	// nothing is synced again.
	before := len(sink.calls)
	runPoll(nextPoll())
	if len(sink.calls) != before {
		t.Fatalf("poll 3 synced %d documents, want none", len(sink.calls)-before)
	}
}
