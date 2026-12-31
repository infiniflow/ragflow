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
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	"ragflow/internal/syncer/connector"
	connectormock "ragflow/internal/syncer/connector/mock"
	"ragflow/internal/transaction"
)

func TestQueuedPruneUsesCurrentConnectorSettings(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		config entity.ConnectorConfig
		want   int64
	}{
		{"disabled", "webdav", entity.ConnectorConfig{"sync_deleted_files": false}, 0},
		{"omitted", "webdav", entity.ConnectorConfig{}, 0},
		{"enabled", "webdav", entity.ConnectorConfig{"sync_deleted_files": true}, 1},
		{"legacy enabled", "webdav", entity.ConnectorConfig{"sync_deleted_files": "1"}, 1},
		{"filesystem omitted", "filesystem", entity.ConnectorConfig{}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupSyncerDB(t)
			insertTaskContext(t, db, "conn", "kb", "sync", dao.TaskTypeSync)
			if err := db.Model(&entity.Connector{}).Where("id = ?", "conn").Update("source", tc.source).Error; err != nil {
				t.Fatal(err)
			}
			// Schedule with deletion enabled, then change just the connector settings.
			if _, err := transaction.ScheduleConnectorTasks(t.Context(), db, "conn"); err != nil {
				t.Fatal(err)
			}
			pendingPrune := entity.SyncLogs{ConnectorID: "conn", KbID: "kb", TaskType: dao.TaskTypePrune, Status: dao.SyncStatusSchedule}
			var queued entity.SyncLogs
			if err := db.Where(&pendingPrune).First(&queued).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&entity.Connector{}).Where("id = ?", "conn").Update("config", tc.config).Error; err != nil {
				t.Fatal(err)
			}

			var opened int64
			registry := connector.NewRegistry()
			registry.Register(tc.source, func(context.Context, dao.SyncTaskContext) (connector.Connector, error) {
				opened++
				return &connectormock.Connector{}, nil // Empty inventory: the indexed file is stale.
			})
			store := fakeStore{ids: map[string]struct{}{"stale": {}}}
			deleter := &fakeDeleter{}
			taskDAO := dao.NewSyncTaskDAO(db)
			tasks := service.NewSyncTaskService(taskDAO)
			coordinator := newCoordinator(taskDAO, tasks, registry, &fakeSink{}, service.NewSyncPruneService(deleter, store), store)
			t.Cleanup(coordinator.executor.Close)
			worker := NewTaskWorker(make(chan TaskEnvelope, 1), taskDAO, tasks, coordinator, NewConnectorLock())
			worker.handle(t.Context(), TaskEnvelope{TaskID: queued.ID, Handle: &fakeTaskHandle{}})

			var done entity.SyncLogs
			if err := db.First(&done, "id = ?", queued.ID).Error; err != nil {
				t.Fatal(err)
			}
			if done.Status != dao.SyncStatusDone || done.ErrorCount != 0 {
				t.Fatalf("prune status = %s, errors = %d: %s", done.Status, done.ErrorCount, done.ErrorMsg)
			}
			if opened != tc.want {
				t.Errorf("provider opened %d times, want %d", opened, tc.want)
			}
			if int64(len(deleter.deleted)) != tc.want || done.DocsRemovedFromIndex != tc.want {
				t.Errorf("deleted %v, logged %d removals, want %d", deleter.deleted, done.DocsRemovedFromIndex, tc.want)
			}
			var scheduled int64
			if err := db.Model(&entity.SyncLogs{}).Where(&pendingPrune).Count(&scheduled).Error; err != nil {
				t.Fatal(err)
			}
			if scheduled != tc.want {
				t.Errorf("scheduled %d successor prune tasks, want %d", scheduled, tc.want)
			}
		})
	}
}
