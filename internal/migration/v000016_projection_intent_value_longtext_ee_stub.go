//go:build !ee

package migration

import (
	"context"

	"gorm.io/gorm"
)

// document_projection_intent is an enterprise table: the community build never
// writes an intent, so it has no value column to widen. The step is registered
// here all the same, so both editions report the same highest version - a
// database migrated by the enterprise build would otherwise look newer than a
// community binary and startup would refuse it.
func init() {
	register("Widen projection intent values for whole-row graph edits", skipProjectionIntentValueWiden)
}

func skipProjectionIntentValueWiden(context.Context, *gorm.DB) error {
	return nil
}
