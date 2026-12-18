//go:build !ee

package migration

import (
	"context"

	"gorm.io/gorm"
)

func init() {
	register("Create directory sync schema and external identities", skipDirectorySyncMigration)
}

func skipDirectorySyncMigration(context.Context, *gorm.DB) error { return nil }
