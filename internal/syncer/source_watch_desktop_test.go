//go:build desktop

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
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

// A local source whose last scan failed must stay in the watch list. The watcher
// is the only thing that re-arms its file notifications and retries the scan, so
// a parked row means later changes to that folder are never seen again.
func TestLocalSourceConnectorsIncludesFailedSources(t *testing.T) {
	db := setupSyncerDB(t)
	insertTaskContext(t, db, "conn-healthy", "kb-1", "task-1", dao.TaskTypeSync)
	insertTaskContext(t, db, "conn-failed", "kb-2", "task-2", dao.TaskTypeSync)
	insertTaskContext(t, db, "conn-canceled", "kb-3", "task-3", dao.TaskTypeSync)

	for id, row := range map[string]struct {
		status string
		source string
		root   string
	}{
		// The scheduled status is the numeric one the task machinery writes
		// after the first scan; the legacy word still exists on older rows.
		"conn-healthy":  {status: dao.SyncStatusSchedule, source: "filesystem", root: "/data/healthy"},
		"conn-legacy":   {status: "SCHEDULE", source: "filesystem", root: "/data/legacy"},
		"conn-failed":   {status: dao.SyncStatusFail, source: "filesystem", root: "/data/failed"},
		"conn-canceled": {status: dao.SyncStatusCancel, source: "filesystem", root: "/data/canceled"},
	} {
		if err := db.Model(&entity.Connector{}).Where("id = ?", id).Updates(map[string]any{
			"source": row.source,
			"status": row.status,
			"config": entity.ConnectorConfig{"root": row.root},
		}).Error; err != nil {
			t.Fatalf("prepare %s: %v", id, err)
		}
	}

	records, err := localSourceConnectors(t.Context())
	if err != nil {
		t.Fatalf("list local sources: %v", err)
	}
	roots := map[string]string{}
	for _, record := range records {
		roots[record.id] = record.root
	}
	if roots["conn-healthy"] != "/data/healthy" {
		t.Fatalf("healthy source missing from the watch list: %v", roots)
	}
	if roots["conn-failed"] != "/data/failed" {
		t.Fatalf("failed source dropped from the watch list: %v", roots)
	}
	if _, ok := roots["conn-canceled"]; ok {
		t.Fatalf("a canceled source must not be retried: %v", roots)
	}
}
