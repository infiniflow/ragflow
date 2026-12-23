//go:build !ee

package migration

import (
	"context"

	"gorm.io/gorm"
)

// role_default_model and system-scoped role sharing are enterprise concepts;
// the community build has no composite references to normalize. The step is
// registered all the same so both editions report the same highest version —
// a database migrated by the enterprise build would otherwise look newer than
// a community binary and startup would refuse it.
func init() {
	register("Normalize role default model tenant scope and composite references", skipRoleDefaultModels)
}

func skipRoleDefaultModels(context.Context, *gorm.DB) error {
	return nil
}
