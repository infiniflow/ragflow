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

	"gorm.io/gorm"

	"ragflow/internal/entity"
)

func init() {
	register("Add Agent Memory capture operations and raw sources", addAgentMemoryCaptureSchema)
}

func addAgentMemoryCaptureSchema(ctx context.Context, db *gorm.DB) error {
	m := db.WithContext(ctx).Migrator()
	for _, table := range []any{&entity.MemoryCaptureOperation{}, &entity.MemoryRawSource{}} {
		if !m.HasTable(table) {
			if err := m.CreateTable(table); err != nil {
				return err
			}
		}
	}
	// A previous attempt may have committed the table before creating its retry index.
	if !m.HasIndex(&entity.MemoryCaptureOperation{}, "idx_memory_capture_due") {
		return m.CreateIndex(&entity.MemoryCaptureOperation{}, "idx_memory_capture_due")
	}
	return nil
}
