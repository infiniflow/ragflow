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
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestV000021AddsLookupIndexesToAlreadyVersionedStore(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	// Simulate an existing table created before idx_file_tenant_name and
	// idx_document_kb_lower_name existed.
	if err := db.Exec(`CREATE TABLE file (id varchar(32) primary key, parent_id varchar(32) not null, tenant_id varchar(32) not null, name varchar(255) not null)`).Error; err != nil {
		t.Fatalf("create legacy file table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE document (id varchar(32) primary key, kb_id varchar(256) not null, name varchar(255))`).Error; err != nil {
		t.Fatalf("create legacy document table: %v", err)
	}
	if err := addDocumentAndFileLookupIndexes(t.Context(), db); err != nil {
		t.Fatalf("addDocumentAndFileLookupIndexes: %v", err)
	}
	// Replay must be idempotent.
	if err := addDocumentAndFileLookupIndexes(t.Context(), db); err != nil {
		t.Fatalf("addDocumentAndFileLookupIndexes replay: %v", err)
	}
	if !db.Migrator().HasIndex(&entity.File{}, "idx_file_tenant_name") {
		t.Fatalf("expected idx_file_tenant_name on file table")
	}
	if !db.Migrator().HasIndex(&entity.Document{}, "idx_document_kb_lower_name") {
		t.Fatalf("expected idx_document_kb_lower_name on document table")
	}
}
