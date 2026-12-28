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
	"context"
	"fmt"

	"gorm.io/gorm"
)

func init() {
	register("Add knowledge compile retry counters", addKnowledgeCompileRetryColumns)
}

type knowledgeCompileRetryDataset struct {
	DatasetID  string `gorm:"column:dataset_id;primaryKey;size:64"`
	RetryCount int    `gorm:"column:retry_count;not null;default:0"`
}

func (knowledgeCompileRetryDataset) TableName() string { return "knowledge_compile_docs" }

type wikiDocumentDirtyAttemptColumn struct {
	DocumentID   string `gorm:"column:document_id;primaryKey;size:64"`
	AttemptCount int    `gorm:"column:attempt_count;not null;default:0"`
}

func (wikiDocumentDirtyAttemptColumn) TableName() string { return "wiki_document_dirty" }

// addKnowledgeCompileRetryColumns adds durable retry counters used to bound
// automatic retries for dataset compilation and dirty Wiki rebuilds.
func addKnowledgeCompileRetryColumns(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	if migrator.HasTable(&knowledgeCompileRetryDataset{}) && !migrator.HasColumn(&knowledgeCompileRetryDataset{}, "RetryCount") {
		if err := migrator.AddColumn(&knowledgeCompileRetryDataset{}, "RetryCount"); err != nil {
			return fmt.Errorf("add knowledge_compile_docs.retry_count: %w", err)
		}
	}
	if migrator.HasTable(&wikiDocumentDirtyAttemptColumn{}) && !migrator.HasColumn(&wikiDocumentDirtyAttemptColumn{}, "AttemptCount") {
		if err := migrator.AddColumn(&wikiDocumentDirtyAttemptColumn{}, "AttemptCount"); err != nil {
			return fmt.Errorf("add wiki_document_dirty.attempt_count: %w", err)
		}
	}
	return nil
}
