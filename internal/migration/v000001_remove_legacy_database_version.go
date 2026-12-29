package migration

import (
	"context"

	"gorm.io/gorm"
)

func init() {
	register("Remove legacy database version setting", removeLegacyDatabaseVersion)
}

func removeLegacyDatabaseVersion(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).Exec("DELETE FROM system_settings WHERE name = ?", "mysql_migration.database.version").Error
}
