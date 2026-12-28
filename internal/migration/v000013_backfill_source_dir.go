package migration

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"ragflow/internal/migration/progress"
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
	base := db.WithContext(ctx).Table("document").
		Where("source_locator IS NOT NULL AND source_locator <> '' AND (source_dir IS NULL OR source_dir = '')")
	tracker := progress.TrackRows(base, "document")
	defer tracker.Close()
	const batchSize = 500
	// Keyset over the primary key: a root document is backfilled to source_dir
	// '' which still matches the WHERE clause (it is the correct value for the
	// root), so relying on the predicate alone to make the page stable would
	// read those rows again forever once a page holds only root documents.
	lastID := ""
	for {
		var rows []struct {
			ID      string
			Locator string
		}
		query := base.Session(&gorm.Session{}).Select("id, source_locator AS locator")
		if lastID != "" {
			query = query.Where("id > ?", lastID)
		}
		if err := query.Order("id").Limit(batchSize).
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
			if err := db.WithContext(ctx).Table("document").Where("id = ?", row.ID).Update("source_dir", dir).Error; err != nil {
				return fmt.Errorf("backfill document %s: %w", row.ID, err)
			}
			lastID = row.ID
		}
		tracker.Add(int64(len(rows)))
	}
}
