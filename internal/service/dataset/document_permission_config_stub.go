//go:build !ee

package dataset

import (
	"context"

	"gorm.io/gorm"
)

func deleteKnowledgebasePermissionConfigEE(context.Context, *gorm.DB, string) error { return nil }
