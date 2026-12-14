//go:build migration_examples

package migration

import (
	"context"
	"gorm.io/gorm"
)

// In v000005_rename_column.go, register the step from init:
// func init() { register("Rename review note to review text", renameDatasetReviewNote) }

type reviewNoteColumns struct {
	Note       *string `gorm:"size:255"`
	ReviewText *string `gorm:"size:255"`
}

func (reviewNoteColumns) TableName() string { return "review_notes" }

func renameDatasetReviewNote(ctx context.Context, db *gorm.DB) error {
	m := db.WithContext(ctx).Migrator()
	model := &reviewNoteColumns{}
	if !m.HasColumn(model, "Note") && m.HasColumn(model, "ReviewText") {
		return nil
	}
	return m.RenameColumn(model, "Note", "ReviewText")
}
