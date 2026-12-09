package migration

import (
	"context"

	"gorm.io/gorm"

	"ragflow/internal/dao"
)

func migrateLegacy(ctx context.Context, db *gorm.DB) error {
	return dao.MigrateLegacy(ctx, db)
}
