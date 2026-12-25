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
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/testutil"
)

func openBackfillDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "metadata.db")+"?_pragma=synchronous(OFF)"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec(`CREATE TABLE memory (id TEXT PRIMARY KEY, memory_type INTEGER NOT NULL DEFAULT 0)`).Error; err != nil {
		t.Fatalf("create memory table: %v", err)
	}
	return db
}

// TestBackfillMemoryTypeFacts pins the upgrade path for rows written before the
// pipelines were collapsed: a row carrying raw plus a semantic/episodic/
// procedural bit and no facts bit decodes to no compile kind, so extraction
// stores zero facts while marking the task complete.
func TestBackfillMemoryTypeFacts(t *testing.T) {
	db := openBackfillDB(t)
	rows := map[string]int64{
		"legacy-semantic":   1 | 0b00010,
		"legacy-episodic":   1 | 0b00100,
		"legacy-procedural": 1 | 0b01000,
		"legacy-mixed":      1 | 0b00110,
		"facts-already":     1 | 0b10000,
		"raw-only":          1,
	}
	for id, memoryType := range rows {
		if err := db.Exec(`INSERT INTO memory (id, memory_type) VALUES (?, ?)`, id, memoryType).Error; err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	if err := backfillMemoryTypeFacts(context.Background(), db); err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if err := backfillMemoryTypeFacts(context.Background(), db); err != nil {
		t.Fatalf("backfill is not replayable: %v", err)
	}
	want := map[string]int64{
		"legacy-semantic":   1 | 0b10000,
		"legacy-episodic":   1 | 0b10000,
		"legacy-procedural": 1 | 0b10000,
		"legacy-mixed":      1 | 0b10000,
		"facts-already":     1 | 0b10000,
		"raw-only":          1,
	}
	for id, expected := range want {
		var got int64
		if err := db.Raw(`SELECT memory_type FROM memory WHERE id = ?`, id).Scan(&got).Error; err != nil {
			t.Fatalf("read %s: %v", id, err)
		}
		if got != expected {
			t.Fatalf("%s memory_type = %d, want %d", id, got, expected)
		}
	}
}
