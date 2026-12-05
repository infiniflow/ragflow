//go:build migration_examples

package migration

import (
	"context"
	"gorm.io/gorm"
)

// In v000003_add_index.go, register the step from init:
// func init() { register("Index dataset reviews by reviewer", addDatasetReviewIndex) }

type datasetReviewReviewerIndex struct {
	Reviewer *string `gorm:"size:32;index:idx_dataset_reviews_reviewer"`
}

func (datasetReviewReviewerIndex) TableName() string { return "dataset_reviews" }

func addDatasetReviewIndex(ctx context.Context, db *gorm.DB) error {
	const index = "idx_dataset_reviews_reviewer"
	m := db.WithContext(ctx).Migrator()
	model := &datasetReviewReviewerIndex{}
	if m.HasIndex(model, index) {
		return nil
	}
	return m.CreateIndex(model, index)
}
