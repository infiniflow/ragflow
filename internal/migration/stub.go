//go:build !ee

package migration

import (
	"context"

	"gorm.io/gorm"
)

func prepareDatasetModels(*gorm.DB) error { return nil }

func migrateDatasetAvailability(context.Context, *gorm.DB) error { return nil }

func migrateDatasetUserExpiry(context.Context, *gorm.DB) error { return nil }

func splitDatasetModelSource(value string) (string, string) { return value, "" }

func resolveDatasetModel(db *gorm.DB, ref datasetModelRef) (string, error) {
	return resolveTenantDatasetModel(db, ref)
}
