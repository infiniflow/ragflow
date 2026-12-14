//go:build migration_examples

package migration

import (
	"context"
	"gorm.io/gorm"
)

// In v000006_backfill_field.go, register the step from init:
// func init() { register("Fill missing review text", backfillDatasetReviewText) }

func backfillDatasetReviewText(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).Table("review_notes").
		Where("review_text IS NULL").
		UpdateColumn("review_text", "").Error
}
