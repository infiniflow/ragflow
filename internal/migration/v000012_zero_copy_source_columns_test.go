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
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// The tables a zero-copy source predates: they have the base columns but none of
// the address columns this step adds.
type legacyDocumentRow struct {
	ID string `gorm:"column:id;size:32;primaryKey"`
}

func (legacyDocumentRow) TableName() string { return "document" }

type legacyFileRow struct {
	ID string `gorm:"column:id;size:32;primaryKey"`
}

func (legacyFileRow) TableName() string { return "file" }

type legacyConnectorRow struct {
	ID string `gorm:"column:id;size:32;primaryKey"`
}

func (legacyConnectorRow) TableName() string { return "connector" }

type legacyConnector2KbRow struct {
	ID string `gorm:"column:id;size:32;primaryKey"`
}

func (legacyConnector2KbRow) TableName() string { return "connector2kb" }

func createLegacySchemaOn(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, model := range []interface{}{
		&legacyDocumentRow{}, &legacyFileRow{}, &legacyConnectorRow{}, &legacyConnector2KbRow{},
	} {
		if err := db.Migrator().CreateTable(model); err != nil {
			t.Fatalf("create %T: %v", model, err)
		}
	}
}

func openLegacySchema(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	createLegacySchemaOn(t, db)
	return db
}

// A database created before the zero-copy columns existed must gain them: this
// is the difference between "the dataset page works after an upgrade" and
// "every list request fails with no such column".
func TestAddZeroCopySourceColumnsUpgradesExistingStore(t *testing.T) {
	db := openLegacySchema(t)
	migrator := db.Migrator()

	if migrator.HasColumn(&documentSourceColumns{}, "SourceDir") {
		t.Fatal("precondition failed: the legacy schema already has source_dir")
	}

	if err := addZeroCopySourceColumns(context.Background(), db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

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
				t.Fatalf("%T.%s was not added", spec.model, column)
			}
		}
	}

	// A partially applied upgrade re-runs the step; adding an existing column
	// would fail, so the step must check first.
	if err := addZeroCopySourceColumns(context.Background(), db); err != nil {
		t.Fatalf("second run must be a no-op: %v", err)
	}
}

// Existing rows keep their meaning: a NULL locator still says "RAGFlow holds the
// copy", so a document written before the upgrade never looks like a mirror.
func TestAddZeroCopySourceColumnsLeavesExistingRowsNull(t *testing.T) {
	db := openLegacySchema(t)
	if err := db.Exec("INSERT INTO document (id) VALUES ('doc-old')").Error; err != nil {
		t.Fatal(err)
	}
	if err := addZeroCopySourceColumns(context.Background(), db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var row struct {
		SourceLocator  *string
		SourceRevision *string
		SourceDir      *string
	}
	if err := db.Raw("SELECT source_locator, source_revision, source_dir FROM document WHERE id = 'doc-old'").Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.SourceLocator != nil || row.SourceRevision != nil || row.SourceDir != nil {
		t.Fatalf("existing row gained source addresses: %+v", row)
	}
}

// Non-null defaults on existing rows: every pre-existing source stays an active
// copy-mode binding with an unknown volume and no availability mark.
func TestAddZeroCopySourceColumnsDefaultsExistingRows(t *testing.T) {
	db := openLegacySchema(t)
	for _, stmt := range []string{
		"INSERT INTO document (id) VALUES ('doc-old')",
		"INSERT INTO file (id) VALUES ('file-old')",
		"INSERT INTO connector (id) VALUES ('conn-old')",
		"INSERT INTO connector2kb (id) VALUES ('link-old')",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}
	if err := addZeroCopySourceColumns(context.Background(), db); err != nil {
		t.Fatalf("migrate: %v", err)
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
		t.Fatalf("existing document gained source columns: %+v", doc)
	}
	var fileRow struct {
		SourceIdentity *string
		SourceLocator  *string
	}
	if err := db.Raw("SELECT source_identity, source_locator FROM file WHERE id = 'file-old'").Scan(&fileRow).Error; err != nil {
		t.Fatal(err)
	}
	if fileRow.SourceIdentity != nil || fileRow.SourceLocator != nil {
		t.Fatalf("existing file gained source columns: %+v", fileRow)
	}
	var connector struct {
		RootIdentity string
		SourceState  string
	}
	if err := db.Raw("SELECT root_identity, source_state FROM connector WHERE id = 'conn-old'").Scan(&connector).Error; err != nil {
		t.Fatal(err)
	}
	if connector.RootIdentity != "" || connector.SourceState != "" {
		t.Fatalf("existing connector defaults = %+v, want empty strings", connector)
	}
	var binding struct {
		ImportMode string
	}
	if err := db.Raw("SELECT import_mode FROM connector2kb WHERE id = 'link-old'").Scan(&binding).Error; err != nil {
		t.Fatal(err)
	}
	if binding.ImportMode != "copy" {
		t.Fatalf("existing binding import_mode = %q, want copy", binding.ImportMode)
	}
}
