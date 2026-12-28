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

//go:build desktop

package localsource

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/testutil"
)

func TestSkipLedgerDiffDedupAndSummary(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: testutil.NewDBLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := EnsureSchema(ctx, db); err != nil {
		t.Fatal(err)
	}

	rows := []SkipEntry{
		{Rel: "a.bin", ReasonCode: ReasonBinary, Reason: "nul bytes", Revision: "10:100", Size: 10},
		{Rel: "b.mp4", ReasonCode: ReasonVideo, Reason: "video", Revision: "20:200", Size: 20},
	}
	seen := map[string]bool{"a.bin": true, "b.mp4": true, "ok.md": true}
	changed, err := SyncScanSkips(ctx, db, "conn-a", rows, seen)
	if err != nil || changed != 2 {
		t.Fatalf("first sync changed=%d err=%v, want 2", changed, err)
	}
	// Second identical scan: no changes -> zero rewrites/reports.
	changed, err = SyncScanSkips(ctx, db, "conn-a", rows, seen)
	if err != nil || changed != 0 {
		t.Fatalf("unchanged scan changed=%d err=%v, want 0", changed, err)
	}
	// One file disappeared; another stays -> deleted skip row removed.
	changed, err = SyncScanSkips(ctx, db, "conn-a", rows[:1], map[string]bool{"a.bin": true})
	if err != nil || changed != 0 {
		t.Fatalf("removal pass changed=%d err=%v, want 0", changed, err)
	}
	total, byReason, examples, err := SkipSummary(ctx, db, "conn-a")
	if err != nil || total != 1 || byReason[ReasonBinary] != 1 || len(examples) != 1 {
		t.Fatalf("summary total=%d by=%v err=%v", total, byReason, err)
	}

	// RecordSkip reports changed=true first time and false on identical repeat.
	record := SkipEntry{ConnectorID: "conn-a", Rel: "big.md", ReasonCode: ReasonOversized, Reason: "too big", Revision: "999:1", Size: 999}
	isNew, err := RecordSkip(ctx, db, record)
	if err != nil || !isNew {
		t.Fatalf("first RecordSkip isNew=%v err=%v", isNew, err)
	}
	isNew, err = RecordSkip(ctx, db, record)
	if err != nil || isNew {
		t.Fatalf("repeat RecordSkip must not re-alert, isNew=%v err=%v", isNew, err)
	}

	// Other connector untouched by cleanup of conn-a.
	_, _ = RecordSkip(ctx, db, SkipEntry{ConnectorID: "conn-b", Rel: "x", ReasonCode: ReasonBinary})
	if err := DeleteForConnector(ctx, db, "conn-a"); err != nil {
		t.Fatal(err)
	}
	totalA, _, _, _ := SkipSummary(ctx, db, "conn-a")
	totalB, _, _, _ := SkipSummary(ctx, db, "conn-b")
	if totalA != 0 || totalB != 1 {
		t.Fatalf("connector-scoped cleanup wrong: A=%d B=%d", totalA, totalB)
	}
}
func TestEnsureSchemaExplicitDDLIdempotentAndGormCompatible(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "desktop-test.db")
	openDB := func() *gorm.DB {
		t.Helper()
		db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
			Logger: testutil.NewDBLogger(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return db
	}

	db1 := openDB()
	ctx := context.Background()
	if err := EnsureSchema(ctx, db1); err != nil {
		t.Fatal(err)
	}
	for _, model := range []any{&FileState{}, &SkipEntry{}, &Meta{}} {
		if !db1.Migrator().HasTable(model) {
			t.Fatalf("table for %T missing", model)
		}
	}
	if !db1.Migrator().HasIndex(&FileState{}, "ConnectorID") {
		t.Fatal("GORM HasIndex could not find connector_id index by field name")
	}
	if !db1.Migrator().HasIndex(&SkipEntry{}, "idx_local_skip_conn_rel") {
		t.Fatal("unique index idx_local_skip_conn_rel missing")
	}
	if err := db1.Create(&Meta{Key: "embd:conn-1", Value: "model-a"}).Error; err != nil {
		t.Fatal(err)
	}

	// Open a second handle to the same file DB (simulating a new process/reopen):
	// schemaState cache misses and EnsureSchema must be idempotent and lossless.
	db2 := openDB()
	if err := EnsureSchema(ctx, db2); err != nil {
		t.Fatalf("second EnsureSchema on existing schema failed: %v", err)
	}
	var got Meta
	if err := db2.Where("key = ?", "embd:conn-1").First(&got).Error; err != nil || got.Value != "model-a" {
		t.Fatalf("existing data lost or unreadable after idempotent EnsureSchema: %+v err=%v", got, err)
	}
}
