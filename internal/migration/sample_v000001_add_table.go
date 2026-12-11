//go:build migration_examples

package migration

import (
	"context"
	"gorm.io/gorm"
)

// In v000001_add_table.go, register the step from init:
// func init() { register("Create the dataset review table", addDatasetReviewTable) }

type datasetReview struct {
	ID   string  `gorm:"primaryKey;size:32"`
	Note *string `gorm:"size:255"`
}

func addDatasetReviewTable(ctx context.Context, db *gorm.DB) error {
	m := db.WithContext(ctx).Migrator()
	if m.HasTable(&datasetReview{}) {
		return nil
	}
	return m.CreateTable(&datasetReview{})
}
