package migration

import (
	"context"
	"fmt"
	"testing"
	"time"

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

func openLegacySchema(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, model := range []interface{}{
		&legacyDocumentRow{}, &legacyFileRow{}, &legacyConnectorRow{}, &legacyConnector2KbRow{},
	} {
		if err := db.Migrator().CreateTable(model); err != nil {
			t.Fatalf("create %T: %v", model, err)
		}
	}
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

// More root documents than one batch: their backfilled source_dir is ”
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
