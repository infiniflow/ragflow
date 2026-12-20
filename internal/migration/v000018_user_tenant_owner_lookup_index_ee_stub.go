//go:build !ee

package migration

import (
	"context"

	"gorm.io/gorm"
)

func init() {
	register("Add tenant owner membership lookup index", skipUserTenantOwnerLookupIndex)
}

func skipUserTenantOwnerLookupIndex(context.Context, *gorm.DB) error { return nil }
