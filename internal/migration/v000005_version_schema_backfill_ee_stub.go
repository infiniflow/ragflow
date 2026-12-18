//go:build !ee

package migration

import (
	"context"

	"gorm.io/gorm"
)

// The version schema and the write intent tables are enterprise tables: the
// community build carries neither. The step is registered here all the same, so
// both editions report the same highest version - otherwise a database migrated
// by the enterprise build looks newer than a community binary and startup
// refuses it with "application database version ... is older than database
// version ...".
func init() {
	register("Backfill the dataset version schema and create the write intent tables", skipVersionSchemaBackfill)
}

func skipVersionSchemaBackfill(context.Context, *gorm.DB) error {
	return nil
}
