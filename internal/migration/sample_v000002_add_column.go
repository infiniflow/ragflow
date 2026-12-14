//go:build migration_examples

package migration

import (
	"context"
	"gorm.io/gorm"
)

// In v000002_add_column.go, register the step from init:
// func init() { register("Add the reviewer to dataset reviews", addDatasetReviewReviewer) }

// Keep a local model with the column definition as of this version.
type datasetReviewWithReviewer struct {
	Reviewer *string `gorm:"size:32"`
}

func (datasetReviewWithReviewer) TableName() string { return "dataset_reviews" }

func addDatasetReviewReviewer(ctx context.Context, db *gorm.DB) error {
	m := db.WithContext(ctx).Migrator()
	model := &datasetReviewWithReviewer{}
	if m.HasColumn(model, "Reviewer") {
		return nil
	}
	return m.AddColumn(model, "Reviewer")
}
