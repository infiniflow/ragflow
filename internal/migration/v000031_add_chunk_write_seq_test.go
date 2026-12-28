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

package migration

import (
	"testing"

	"ragflow/internal/entity"
)

func TestChunkWriteSeqMigration(t *testing.T) {
	db := openMigrationTestDB(t)
	if err := db.Exec("CREATE TABLE knowledgebase (id TEXT PRIMARY KEY, chunk_num INTEGER NOT NULL DEFAULT 0)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO knowledgebase (id, chunk_num) VALUES ('kb-1', 3)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().CreateTable(&entity.DatabaseVersion{}); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(db, 30, "Previous metadata schema"); err != nil {
		t.Fatal(err)
	}
	if needed, err := NeedsMigration(t.Context(), db, false); err != nil || !needed {
		t.Fatalf("upgrade needed = %v, err = %v", needed, err)
	}
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if !db.Migrator().HasColumn(&datasetChunkWriteSeq{}, "ChunkWriteSeq") {
		t.Fatal("upgrade did not add knowledgebase.chunk_write_seq")
	}
	var seq int64
	if err := db.Table("knowledgebase").Where("id = ?", "kb-1").Select("chunk_write_seq").Scan(&seq).Error; err != nil || seq != 0 {
		t.Fatalf("existing row chunk_write_seq = %d, %v; want 0", seq, err)
	}
	if err := addChunkWriteSeq(t.Context(), db); err != nil {
		t.Fatalf("re-running the migration: %v", err)
	}
}
