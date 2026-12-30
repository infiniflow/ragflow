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

package document

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
)

// TestApplyDocCounts_ReparseCarriesDelta checks that re-applying a document with
// a different count - a re-parse - moves the knowledge base aggregate by the
// delta to the new absolute value, rather than summing the two runs.
func TestApplyDocCounts_ReparseCarriesDelta(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.Create(&entity.Knowledgebase{ID: "kb-1"}).Error; err != nil {
		t.Fatalf("create kb: %v", err)
	}
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: "kb-1", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("create doc: %v", err)
	}
	svc := testDocumentService(t)
	ctx := t.Context()

	// First parse produces 5 chunks / 100 tokens; a re-parse produces 7 / 140.
	if err := svc.ApplyDocCounts(ctx, "doc-1", "kb-1", 5, 100, 1); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	if err := svc.ApplyDocCounts(ctx, "doc-1", "kb-1", 7, 140, 1); err != nil {
		t.Fatalf("reparse apply: %v", err)
	}

	// The document holds the new absolute counts; the KB aggregate follows the
	// delta to 7/140, not 5+7 / 100+140.
	var kb entity.Knowledgebase
	if err := db.First(&kb, "id = ?", "kb-1").Error; err != nil {
		t.Fatalf("load kb: %v", err)
	}
	var doc entity.Document
	if err := db.First(&doc, "id = ?", "doc-1").Error; err != nil {
		t.Fatalf("load doc: %v", err)
	}
	if kb.ChunkNum != 7 || kb.TokenNum != 140 {
		t.Errorf("kb = (chunk %d, token %d), want (7, 140)", kb.ChunkNum, kb.TokenNum)
	}
	if doc.ChunkNum != 7 || doc.TokenNum != 140 {
		t.Errorf("doc = (chunk %d, token %d), want (7, 140)", doc.ChunkNum, doc.TokenNum)
	}
}

// TestApplyDocCounts_KBAggregateClampsAtZero checks that an aggregate driven
// below zero from an inconsistent starting state clamps to 0 instead of
// underflowing.
func TestApplyDocCounts_KBAggregateClampsAtZero(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	// The KB aggregate is inconsistent: below this document's own contribution.
	if err := db.Create(&entity.Knowledgebase{ID: "kb-1", ChunkNum: 2, TokenNum: 40}).Error; err != nil {
		t.Fatalf("create kb: %v", err)
	}
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: "kb-1", ChunkNum: 5, TokenNum: 100, ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("create doc: %v", err)
	}
	svc := testDocumentService(t)

	// A run that clears the document (0 chunks) drives the aggregate delta to -5;
	// 2 - 5 is negative and must clamp to 0 rather than underflow.
	if err := svc.ApplyDocCounts(t.Context(), "doc-1", "kb-1", 0, 0, 1); err != nil {
		t.Fatalf("apply: %v", err)
	}
	var kb entity.Knowledgebase
	if err := db.First(&kb, "id = ?", "kb-1").Error; err != nil {
		t.Fatalf("load kb: %v", err)
	}
	if kb.ChunkNum != 0 || kb.TokenNum != 0 {
		t.Errorf("kb = (chunk %d, token %d), want (0, 0) - aggregate must clamp, not underflow", kb.ChunkNum, kb.TokenNum)
	}
}

// TestApplyDocCounts_ProcessDurationIsAbsolute checks that process_duration is
// the last run's value, not a cumulative sum: a later run replaces the prior
// value rather than adding to it.
func TestApplyDocCounts_ProcessDurationIsAbsolute(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	if err := db.Create(&entity.Knowledgebase{ID: "kb-1"}).Error; err != nil {
		t.Fatalf("create kb: %v", err)
	}
	if err := db.Create(&entity.Document{ID: "doc-1", KbID: "kb-1", ParserConfig: entity.JSONMap{}}).Error; err != nil {
		t.Fatalf("create doc: %v", err)
	}
	svc := testDocumentService(t)
	ctx := t.Context()

	// A run sets process_duration to its own value; a later run replaces it rather
	// than accumulating, so the stored value is the last run's, not the 3.5+1.25 sum.
	if err := svc.ApplyDocCounts(ctx, "doc-1", "kb-1", 5, 100, 3.5); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	if err := svc.ApplyDocCounts(ctx, "doc-1", "kb-1", 5, 100, 1.25); err != nil {
		t.Fatalf("second apply: %v", err)
	}
	var doc entity.Document
	if err := db.First(&doc, "id = ?", "doc-1").Error; err != nil {
		t.Fatalf("load doc: %v", err)
	}
	if doc.ProcessDuration != 1.25 {
		t.Errorf("process_duration = %v, want 1.25 (last run's value, not the 4.75 sum)", doc.ProcessDuration)
	}
}

// TestApplyDocCounts_ConcurrentWALKeepsAggregateConsistent exercises concurrent
// ApplyDocCounts calls from separate SQLite connections in WAL mode. Leading
// with the sqlite write lock plus RetryWrite must avoid dropping doc-count
// updates, and the KB aggregate must equal the sum of document counters.
func TestApplyDocCounts_ConcurrentWALKeepsAggregateConsistent(t *testing.T) {
	dsn := "file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "counts.db")) + "?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	sqlDB.SetMaxOpenConns(6)
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.Document{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&entity.Knowledgebase{ID: "kb-wal"}).Error; err != nil {
		t.Fatalf("create kb: %v", err)
	}
	const docN = 8
	for i := 0; i < docN; i++ {
		id := fmt.Sprintf("doc-%d", i)
		if err := db.Create(&entity.Document{ID: id, KbID: "kb-wal", ParserConfig: entity.JSONMap{}}).Error; err != nil {
			t.Fatalf("create doc: %v", err)
		}
	}
	pushServiceDB(t, db)
	svc := testDocumentService(t)

	const iterations = 5
	errs := make(chan error, docN*iterations)
	var wg sync.WaitGroup
	for i := 0; i < docN; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("doc-%d", i)
			for j := 1; j <= iterations; j++ {
				if err := svc.ApplyDocCounts(t.Context(), id, "kb-wal", j, j*10, float64(j)); err != nil {
					errs <- err
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent ApplyDocCounts: %v", err)
	}

	var kb entity.Knowledgebase
	if err := db.First(&kb, "id = ?", "kb-wal").Error; err != nil {
		t.Fatalf("load kb: %v", err)
	}
	var docs []entity.Document
	if err := db.Where("kb_id = ?", "kb-wal").Find(&docs).Error; err != nil {
		t.Fatalf("load docs: %v", err)
	}
	var sum int64
	for _, d := range docs {
		if d.ChunkNum != iterations {
			t.Errorf("doc %s chunk_num = %d, want %d", d.ID, d.ChunkNum, iterations)
		}
		sum += d.ChunkNum
	}
	if kb.ChunkNum != sum {
		t.Fatalf("kb chunk_num = %d, want sum of doc chunk_num %d", kb.ChunkNum, sum)
	}
}
