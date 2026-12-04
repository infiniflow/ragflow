//go:build migration_examples

package migration

import (
	"context"
	"gorm.io/gorm"
)

// In v000004_rename_table.go, register the step from init:
// func init() { register("Rename dataset reviews to review notes", renameDatasetReviewTable) }

func renameDatasetReviewTable(ctx context.Context, db *gorm.DB) error {
	m := db.WithContext(ctx).Migrator()
	if !m.HasTable("dataset_reviews") && m.HasTable("review_notes") {
		return nil
	}
	return m.RenameTable("dataset_reviews", "review_notes")
}
