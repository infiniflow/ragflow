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

func TestAddAgentMemoryCaptureSchema(t *testing.T) {
	db := openSchemaMigrationDB(t)
	m := db.Migrator()
	operation := &entity.MemoryCaptureOperation{}
	source := &entity.MemoryRawSource{}
	apply := func() {
		t.Helper()
		if err := addAgentMemoryCaptureSchema(t.Context(), db); err != nil {
			t.Fatal(err)
		}
		for _, table := range []any{operation, source} {
			if !m.HasTable(table) || !m.HasIndex(table, "MemoryID") {
				t.Fatalf("missing table or memory index for %T", table)
			}
		}
		if !m.HasIndex(operation, "idx_memory_capture_due") {
			t.Fatal("missing capture retry index")
		}
	}
	apply()
	if err := db.Create(&entity.MemoryCaptureOperation{ID: "existing"}).Error; err != nil {
		t.Fatal(err)
	}
	// Simulate an interruption after creating the first table.
	if err := m.DropTable(source); err != nil {
		t.Fatal(err)
	}
	if err := m.DropIndex(operation, "idx_memory_capture_due"); err != nil {
		t.Fatal(err)
	}
	apply()
	apply()
	if err := db.Where("id = ?", "existing").Take(operation).Error; err != nil {
		t.Fatalf("existing capture operation was lost: %v", err)
	}
}
