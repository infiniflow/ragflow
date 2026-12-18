//go:build !ee

package migration

import (
	"context"

	"gorm.io/gorm"
)

func init() {
	register("Create and normalize external directory synchronization schema", skipDirectorySyncMigration)
}

func skipDirectorySyncMigration(context.Context, *gorm.DB) error { return nil }
