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
	"testing"
	"time"

	"ragflow/internal/entity"
)

// An upgraded store must be browsable before the next scan: rows written before
// the folder column existed get their folder derived from the locator.
func TestBackfillSourceDirFillsExistingRows(t *testing.T) {
	db := openLegacySchema(t)
	if err := addZeroCopySourceColumns(context.Background(), db); err != nil {
		t.Fatalf("columns: %v", err)
	}
	seed := []struct {
		id      string
		locator string
	}{
		{"doc-root", "index.md"},
		{"doc-nested", "folder/index.md"},
		{"doc-deep", "folder/Q4/plan.md"},
	}
	for _, row := range seed {
		if err := db.Exec("INSERT INTO document (id, source_locator) VALUES (?, ?)", row.id, row.locator).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := backfillSourceDir(context.Background(), db); err != nil {
		t.Fatalf("backfill: %v", err)
	}

	for _, want := range []struct{ id, dir string }{
		{"doc-root", ""},
		{"doc-nested", "folder"},
		{"doc-deep", "folder/Q4"},
	} {
		var row struct{ Dir *string }
		if err := db.Raw("SELECT source_dir AS dir FROM document WHERE id = ?", want.id).Scan(&row).Error; err != nil {
			t.Fatal(err)
		}
		if row.Dir == nil || *row.Dir != want.dir {
			t.Fatalf("%s source_dir = %v, want %q", want.id, row.Dir, want.dir)
		}
	}

	// A second run must not disturb the rows it already filled.
	if err := backfillSourceDir(context.Background(), db); err != nil {
		t.Fatalf("second run: %v", err)
	}
}

// More root documents than one batch: their backfilled source_dir is ""
// (still matching the WHERE clause), so a page made only of root documents must
// still advance. Without keyset pagination this loop reads the same page
// forever.
func TestBackfillSourceDirHandlesMoreRootRowsThanBatch(t *testing.T) {
	db := openLegacySchema(t)
	if err := addZeroCopySourceColumns(context.Background(), db); err != nil {
		t.Fatalf("columns: %v", err)
	}
	total := 500 + 7 // more than one backfill page
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("doc-root-%04d", i)
		if err := db.Exec("INSERT INTO document (id, source_locator) VALUES (?, ?)", id, "index.md").Error; err != nil {
			t.Fatal(err)
		}
	}

	done := make(chan error, 1)
	go func() { done <- backfillSourceDir(context.Background(), db) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("backfill: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("backfill did not finish: a page of root rows is being revisited")
	}

	var unset int64
	if err := db.Raw("SELECT COUNT(*) FROM document WHERE source_dir IS NULL").Scan(&unset).Error; err != nil {
		t.Fatal(err)
	}
	if unset != 0 {
		t.Fatalf("rows still without source_dir = %d", unset)
	}
	var nonEmpty int64
	if err := db.Raw("SELECT COUNT(*) FROM document WHERE source_dir <> ''").Scan(&nonEmpty).Error; err != nil {
		t.Fatal(err)
	}
	if nonEmpty != 0 {
		t.Fatalf("root rows got a non-empty source_dir: %d", nonEmpty)
	}
}

// The migration runner, starting from the last upstream version (11), must
// apply the new zero-copy schema steps to an existing store. This exercises the
// recorded-version path rather than calling the step functions directly.
func TestMigrateFromVersion11UpgradesZeroCopySchema(t *testing.T) {
	db := openMigrationTestDB(t)
	createLegacySchemaOn(t, db)
	if err := db.Exec("ALTER TABLE document ADD COLUMN kb_id TEXT").Error; err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"Type", "ParentID", "TenantID", "SourceType", "Name", "UserID", "CreatedBy"} {
		if err := db.Migrator().AddColumn(&entity.File{}, column); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.File2Document{}); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"INSERT INTO document (id) VALUES ('doc-old')",
		"INSERT INTO file (id, type, parent_id, tenant_id, name, created_by) VALUES ('file-old', 'virtual', 'root', 'tenant', 'old', 'owner')",
		"INSERT INTO connector (id) VALUES ('conn-old')",
		"INSERT INTO connector2kb (id) VALUES ('link-old')",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}
	if err := db.AutoMigrate(&entity.DatabaseVersion{}); err != nil {
		t.Fatal(err)
	}
	for id := 0; id <= 11; id++ {
		if err := recordVersion(db, id, "Prior database version"); err != nil {
			t.Fatal(err)
		}
	}

	if err := Migrate(t.Context(), db); err != nil {
		t.Fatalf("migrate from version 11: %v", err)
	}
	latest, initialized, err := readVersion(t.Context(), db)
	if err != nil || !initialized || latest != appDatabaseVersion {
		t.Fatalf("after migrate: latest=%d initialized=%v err=%v, want %d", latest, initialized, err, appDatabaseVersion)
	}
	migrator := db.Migrator()
	for _, spec := range []struct {
		model   interface{}
		columns []string
	}{
		{&documentSourceColumns{}, []string{"SourceLocator", "SourceRevision", "SourceDir"}},
		{&fileSourceColumns{}, []string{"SourceIdentity", "SourceLocator"}},
		{&connectorSourceColumns{}, []string{"RootIdentity", "SourceState"}},
		{&connectorBindingColumns{}, []string{"ImportMode"}},
	} {
		for _, column := range spec.columns {
			if !migrator.HasColumn(spec.model, column) {
				t.Fatalf("%T.%s missing after runner upgrade", spec.model, column)
			}
		}
	}
	var doc struct {
		SourceLocator  *string
		SourceRevision *string
		SourceDir      *string
	}
	if err := db.Raw("SELECT source_locator, source_revision, source_dir FROM document WHERE id = 'doc-old'").Scan(&doc).Error; err != nil {
		t.Fatal(err)
	}
	if doc.SourceLocator != nil || doc.SourceRevision != nil || doc.SourceDir != nil {
		t.Fatalf("old document changed by upgrade: %+v", doc)
	}
}
