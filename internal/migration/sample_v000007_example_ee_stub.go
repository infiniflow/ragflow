//go:build migration_examples && !ee

package migration

import (
	"context"
	"gorm.io/gorm"
)

// In v000007_example_ee_stub.go, register the step from init:
// func init() { register("Reserve the enterprise review migration version", skipEnterpriseReviewMigration) }

func skipEnterpriseReviewMigration(context.Context, *gorm.DB) error {
	return nil
}
