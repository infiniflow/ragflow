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

import "testing"

type legacyKnowledgeCompileDataset struct {
	DatasetID string `gorm:"column:dataset_id;primaryKey;size:64"`
	TenantID  string `gorm:"column:tenant_id;size:64;not null;default:''"`
}

func (legacyKnowledgeCompileDataset) TableName() string { return "knowledge_compile_docs" }

type legacyWikiDocumentDirty struct {
	DocumentID string `gorm:"column:document_id;primaryKey;size:64"`
}

func (legacyWikiDocumentDirty) TableName() string { return "wiki_document_dirty" }

func TestAddKnowledgeCompileRetryColumnsIsIdempotent(t *testing.T) {
	db := openSchemaMigrationDB(t)
	if err := db.AutoMigrate(&legacyKnowledgeCompileDataset{}, &legacyWikiDocumentDirty{}); err != nil {
		t.Fatalf("create legacy tables: %v", err)
	}
	ctx := t.Context()
	for i := 0; i < 2; i++ {
		if err := addKnowledgeCompileRetryColumns(ctx, db); err != nil {
			t.Fatalf("addKnowledgeCompileRetryColumns run %d: %v", i+1, err)
		}
	}
	if !db.Migrator().HasColumn(&knowledgeCompileRetryDataset{}, "RetryCount") {
		t.Fatal("knowledge_compile_docs.retry_count was not added")
	}
	if !db.Migrator().HasColumn(&wikiDocumentDirtyAttemptColumn{}, "AttemptCount") {
		t.Fatal("wiki_document_dirty.attempt_count was not added")
	}
}
