//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package dao

import (
	"context"
	"fmt"

	"ragflow/internal/common"
	licensepkg "ragflow/internal/license"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// The two versions record the two license replacement rules: V1 payloads are
// removed, and V2 payloads are preserved. Both sort after the latest
// saas_v0.26.4-x tag and before the expected 1.1.0-1-mt release tag.
const (
	licenseV1CleanupTargetVersion   = "v1.0.0.7"
	licenseV2PreservedTargetVersion = "v1.0.0.8"
)

type legacyLicenseRow struct {
	ID      string `gorm:"column:id"`
	License string `gorm:"column:encrypted_data"`
}

func migrateLegacyLicense(ctx context.Context, db *gorm.DB) error {
	version, err := GetDatabaseMigrationVersion(ctx, db)
	if err != nil || shouldSkipMigration(version, licenseV2PreservedTargetVersion) {
		return err
	}
	scoped := db.WithContext(ctx)
	if !scoped.Migrator().HasTable("license") {
		return setDatabaseMigrationVersion(ctx, db, licenseV2PreservedTargetVersion)
	}

	var rows []legacyLicenseRow
	if err := scoped.Table("license").Select("id", "encrypted_data").Find(&rows).Error; err != nil {
		return fmt.Errorf("read license rows: %w", err)
	}

	var legacyIDs []string
	for _, row := range rows {
		switch licensepkg.ClassifyLicenseFormat(row.License) {
		case licensepkg.LicenseFormatV2:
			continue
		case licensepkg.LicenseFormatV1:
			legacyIDs = append(legacyIDs, row.ID)
		default:
			// The payload cannot be classified, which is what a build without the
			// license keys reports for every row. Delete nothing and leave the
			// marker untouched so a build that can classify the payloads still
			// applies the rule instead of silently dropping evidence it lacked.
			common.Warn("Skipped license cleanup, stored license format is indeterminate", zap.Int("rows", len(rows)))
			return nil
		}
	}

	for _, id := range legacyIDs {
		result := scoped.Exec("DELETE FROM license WHERE id = ?", id)
		if result.Error != nil {
			return fmt.Errorf("delete legacy license row %s: %w", id, result.Error)
		}
		common.Info("Deleted legacy V1 license row", zap.String("id", id))
	}

	marker := licenseV2PreservedTargetVersion
	if len(legacyIDs) > 0 {
		marker = licenseV1CleanupTargetVersion
	}
	return setDatabaseMigrationVersion(ctx, db, marker)
}
