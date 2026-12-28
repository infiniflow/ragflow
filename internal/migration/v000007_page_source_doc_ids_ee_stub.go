//go:build !ee

package migration

import (
	"context"

	"gorm.io/gorm"
)

// dataset_version is an enterprise table: the community build has no column to
// add. The step is registered here all the same, so both editions report the same
// highest version - a database migrated by the enterprise build would otherwise
// look newer than a community binary and startup would refuse it.
func init() {
	register("Record the documents a version's pages were built from", skipDatasetVersionPageSourceDocIDs)
}

func skipDatasetVersionPageSourceDocIDs(context.Context, *gorm.DB) error {
	return nil
}
