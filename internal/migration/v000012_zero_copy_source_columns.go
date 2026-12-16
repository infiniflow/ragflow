package migration

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

func init() {
	register("Add the zero-copy source columns", addZeroCopySourceColumns)
}

// The row shapes below are this step's own definition of each table. A shipped
// step must not change when an entity does: the schema a database migrates to
// would otherwise depend on which binary ran the step. Only the columns this
// step adds are declared, plus the primary key GORM needs to know the table.
type documentSourceColumns struct {
	ID             string  `gorm:"column:id;size:32;primaryKey"`
	SourceLocator  *string `gorm:"column:source_locator;type:longtext"`
	SourceRevision *string `gorm:"column:source_revision;size:64"`
	SourceDir      *string `gorm:"column:source_dir;type:longtext"`
}

func (documentSourceColumns) TableName() string { return "document" }

type fileSourceColumns struct {
	ID             string  `gorm:"column:id;size:32;primaryKey"`
	SourceIdentity *string `gorm:"column:source_identity;type:longtext"`
	SourceLocator  *string `gorm:"column:source_locator;type:longtext"`
}

func (fileSourceColumns) TableName() string { return "file" }

type connectorSourceColumns struct {
	ID           string `gorm:"column:id;size:32;primaryKey"`
	RootIdentity string `gorm:"column:root_identity;size:512;not null;default:''"`
	SourceState  string `gorm:"column:source_state;size:16;not null;default:''"`
}

func (connectorSourceColumns) TableName() string { return "connector" }

type connectorBindingColumns struct {
	ID         string `gorm:"column:id;size:32;primaryKey"`
	ImportMode string `gorm:"column:import_mode;size:16;not null;default:copy"`
}

func (connectorBindingColumns) TableName() string { return "connector2kb" }

// addZeroCopySourceColumns adds the columns a zero-copy source records its
// address in.
//
// They are nullable (or defaulted) so existing rows keep their meaning: a NULL
// source_locator is "RAGFlow holds the copy", which is what every pre-existing
// document is. The step only ever adds a missing column, so rerunning it after a
// partially applied upgrade is a no-op rather than an error.
func addZeroCopySourceColumns(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	specs := []struct {
		model   interface{}
		columns []string
	}{
		{&documentSourceColumns{}, []string{"SourceLocator", "SourceRevision", "SourceDir"}},
		{&fileSourceColumns{}, []string{"SourceIdentity", "SourceLocator"}},
		{&connectorSourceColumns{}, []string{"RootIdentity", "SourceState"}},
		{&connectorBindingColumns{}, []string{"ImportMode"}},
	}
	for _, spec := range specs {
		if !migrator.HasTable(spec.model) {
			// A database that never had the table gets it from the baseline
			// AutoMigrate; nothing to add here.
			continue
		}
		for _, column := range spec.columns {
			if migrator.HasColumn(spec.model, column) {
				continue
			}
			if err := migrator.AddColumn(spec.model, column); err != nil {
				return fmt.Errorf("add %T.%s: %w", spec.model, column, err)
			}
		}
	}
	return nil
}
