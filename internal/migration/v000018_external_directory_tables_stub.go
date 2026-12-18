//go:build !ee

package migration

import (
	"context"

	"gorm.io/gorm"
)

func init() {
	register("Rename directory sync tables and use external group UUIDs", skipExternalDirectoryTableMigration)
}

func skipExternalDirectoryTableMigration(context.Context, *gorm.DB) error { return nil }
