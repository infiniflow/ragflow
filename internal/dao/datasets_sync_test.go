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

package dao

import (
	"context"
	"sort"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
)

func setupDatasetSyncTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	stmts := []string{
		`CREATE TABLE knowledgebase (id TEXT PRIMARY KEY, tenant_id TEXT, name TEXT, user_id TEXT, created_by TEXT)`,
		`CREATE TABLE file (id TEXT PRIMARY KEY, parent_id TEXT, user_id TEXT, tenant_id TEXT, created_by TEXT, name TEXT, type TEXT, source_type TEXT, dataset_id TEXT, source_locator TEXT)`,
		`CREATE TABLE document (id TEXT PRIMARY KEY, kb_id TEXT, source_type TEXT, source_locator TEXT)`,
		`CREATE TABLE file2document (id TEXT PRIMARY KEY, file_id TEXT, document_id TEXT)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	return db
}

func execDatasetSyncSQL(t *testing.T, db *gorm.DB, q string) {
	t.Helper()
	if err := db.Exec(q).Error; err != nil {
		t.Fatalf("exec %q: %v", q, err)
	}
}

func seedDatasetSyncTenant(t *testing.T, db *gorm.DB) {
	execDatasetSyncSQL(t, db, `INSERT INTO knowledgebase VALUES ('kb1','t1','ds1','u1','u1')`)
	execDatasetSyncSQL(t, db, `INSERT INTO file (id,parent_id,user_id,tenant_id,created_by,name,type,source_type,dataset_id) VALUES ('kbfolder','root','','t1','t1','.knowledgebase','folder','knowledgebase','')`)
	execDatasetSyncSQL(t, db, `INSERT INTO file (id,parent_id,user_id,tenant_id,created_by,name,type,source_type,dataset_id) VALUES ('dsf1','kbfolder','u1','t1','u1','ds1','folder','knowledgebase','kb1')`)
	execDatasetSyncSQL(t, db, `INSERT INTO document VALUES ('d1','kb1','local',NULL)`)
	execDatasetSyncSQL(t, db, `INSERT INTO file (id,parent_id,user_id,tenant_id,created_by,name,type,source_type) VALUES ('f1','dsf1','u1','t1','u1','a.pdf','pdf','knowledgebase')`)
	execDatasetSyncSQL(t, db, `INSERT INTO file2document VALUES ('m1','f1','d1')`)
}

func wantDatasetSyncPending(t *testing.T, dao *FileDAO, db *gorm.DB, ds []entity.Knowledgebase, want ...string) {
	t.Helper()
	pending, err := dao.datasetsNeedingSync(context.Background(), db, "t1", "kbfolder", ds)
	if err != nil {
		t.Fatalf("datasetsNeedingSync: %v", err)
	}
	got := make([]string, 0, len(pending))
	for id := range pending {
		got = append(got, id)
	}
	sort.Strings(got)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("pending = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("pending = %v, want %v", got, want)
		}
	}
}

func TestFileDAODatasetsNeedingSync(t *testing.T) {
	db := setupDatasetSyncTestDB(t)
	seedDatasetSyncTenant(t, db)
	d := &FileDAO{}
	ds := []entity.Knowledgebase{{ID: "kb1", TenantID: "t1", Name: "ds1", UserID: "u1", CreatedBy: "u1"}}

	// Steady state: everything mirrored -> nothing pending.
	wantDatasetSyncPending(t, d, db, ds)

	// Stale mapping parent -> dataset is pending.
	execDatasetSyncSQL(t, db, `UPDATE file SET parent_id='wrong' WHERE id='f1'`)
	wantDatasetSyncPending(t, d, db, ds, "kb1")
	execDatasetSyncSQL(t, db, `UPDATE file SET parent_id='dsf1' WHERE id='f1'`)

	// Stale owner -> pending.
	execDatasetSyncSQL(t, db, `UPDATE file SET user_id='someone-else' WHERE id='f1'`)
	wantDatasetSyncPending(t, d, db, ds, "kb1")
	execDatasetSyncSQL(t, db, `UPDATE file SET user_id='u1' WHERE id='f1'`)

	// Document without mapping -> pending.
	execDatasetSyncSQL(t, db, `DELETE FROM file2document WHERE id='m1'`)
	wantDatasetSyncPending(t, d, db, ds, "kb1")
	execDatasetSyncSQL(t, db, `INSERT INTO file2document VALUES ('m1','f1','d1')`)

	// Missing dataset folder -> pending.
	execDatasetSyncSQL(t, db, `DELETE FROM file WHERE id='dsf1'`)
	wantDatasetSyncPending(t, d, db, ds, "kb1")
	execDatasetSyncSQL(t, db, `INSERT INTO file (id,parent_id,user_id,tenant_id,created_by,name,type,source_type,dataset_id) VALUES ('dsf1','kbfolder','u1','t1','u1','ds1','folder','knowledgebase','kb1')`)

	// Folder with the wrong owner -> pending.
	execDatasetSyncSQL(t, db, `UPDATE file SET user_id='someone-else' WHERE id='dsf1'`)
	wantDatasetSyncPending(t, d, db, ds, "kb1")
	execDatasetSyncSQL(t, db, `UPDATE file SET user_id='u1' WHERE id='dsf1'`)

	// Only the drifted dataset is pending when a second dataset is in sync.
	execDatasetSyncSQL(t, db, `INSERT INTO knowledgebase VALUES ('kb2','t1','ds2','u1','u1')`)
	ds = append(ds, entity.Knowledgebase{ID: "kb2", TenantID: "t1", Name: "ds2", UserID: "u1", CreatedBy: "u1"})
	wantDatasetSyncPending(t, d, db, ds, "kb2")
	execDatasetSyncSQL(t, db, `DELETE FROM knowledgebase WHERE id='kb2'`)
	ds = ds[:1]

	// Mirrored document: an empty owner on the linked file is pending, while a
	// mirrored file kept outside the dataset folder with an owner is in sync.
	execDatasetSyncSQL(t, db, `INSERT INTO document VALUES ('d2','kb1','webdav','/remote/a.pdf')`)
	execDatasetSyncSQL(t, db, `INSERT INTO file (id,parent_id,user_id,tenant_id,created_by,name,type,source_type,source_locator) VALUES ('f2','mirrorfolder','','t1','u1','a.pdf','pdf','webdav','/remote/a.pdf')`)
	execDatasetSyncSQL(t, db, `INSERT INTO file2document VALUES ('m2','f2','d2')`)
	wantDatasetSyncPending(t, d, db, ds, "kb1")
	execDatasetSyncSQL(t, db, `UPDATE file SET user_id='u1' WHERE id='f2'`)
	wantDatasetSyncPending(t, d, db, ds)
}
