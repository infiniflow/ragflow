package migration

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

func init() {
	register("Backfill the mirrored document folder column", backfillSourceDir)
}

// backfillSourceDir fills document.source_dir from document.source_locator for
// rows written before the column existed.
//
// Without it an upgraded store has every mirrored document at the source root:
// the folder column is NULL, so "the root" matches all of them and the dataset
// page shows one flat list. The value is derived in Go rather than SQL because
// the string functions differ between SQLite, MySQL and PostgreSQL.
//
// Safe to retry: it only touches rows whose folder is still NULL, and a row
// without a slash in its locator legitimately belongs to the root, where the
// empty string is the correct value.
func backfillSourceDir(ctx context.Context, db *gorm.DB) error {
	if !db.WithContext(ctx).Migrator().HasTable("document") {
		return nil
	}
	const batchSize = 500
	for {
		var rows []struct {
			ID      string
			Locator string
		}
		if err := db.WithContext(ctx).Table("document").
			Select("id, source_locator AS locator").
			Where("source_locator IS NOT NULL AND source_locator <> '' AND (source_dir IS NULL OR source_dir = '')").
			Order("id").Limit(batchSize).
			Scan(&rows).Error; err != nil {
			return fmt.Errorf("read mirrored documents: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		for _, row := range rows {
			dir := ""
			if index := strings.LastIndex(row.Locator, "/"); index > 0 {
				dir = row.Locator[:index]
			}
			if err := db.WithContext(ctx).Table("document").
				Where("id = ?", row.ID).
				Update("source_dir", dir).Error; err != nil {
				return fmt.Errorf("backfill document %s: %w", row.ID, err)
			}
		}
		// The WHERE clause no longer matches the rows just updated, so the page
		// is stable without advancing the offset.
		if len(rows) < batchSize {
			return nil
		}
	}
}
