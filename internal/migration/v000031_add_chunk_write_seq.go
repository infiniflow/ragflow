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
	register("Add the chunk write sequence to datasets", addChunkWriteSeq)
}

type datasetChunkWriteSeq struct {
	ID            string `gorm:"column:id;primaryKey;size:64"`
	ChunkWriteSeq int64  `gorm:"column:chunk_write_seq;not null;default:0"`
}

func (datasetChunkWriteSeq) TableName() string { return "knowledgebase" }

// addChunkWriteSeq adds the reservation counter an embedding switch compares
// against. Databases initialized before this version never receive the column
// from the historical AutoMigrate baseline.
func addChunkWriteSeq(ctx context.Context, db *gorm.DB) error {
	m := db.WithContext(ctx).Migrator()
	model := &datasetChunkWriteSeq{}
	if !m.HasTable(model) || m.HasColumn(model, "ChunkWriteSeq") {
		return nil
	}
	if err := m.AddColumn(model, "ChunkWriteSeq"); err != nil {
		return fmt.Errorf("add knowledgebase.chunk_write_seq: %w", err)
	}
	return nil
}
