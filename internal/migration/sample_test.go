//go:build migration_examples

package migration

import "testing"

func TestMigrationExamples(t *testing.T) {
	ctx := t.Context()
	db := openMigrationTestDB(t)
	for _, apply := range []func() error{
		func() error { return addDatasetReviewTable(ctx, db) },
		func() error { return addDatasetReviewReviewer(ctx, db) },
		func() error { return addDatasetReviewIndex(ctx, db) },
		func() error { return renameDatasetReviewTable(ctx, db) },
		func() error { return renameDatasetReviewNote(ctx, db) },
		func() error { return backfillDatasetReviewText(ctx, db) },
	} {
		for range 2 {
			if err := apply(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
