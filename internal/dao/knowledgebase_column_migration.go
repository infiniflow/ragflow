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
	"errors"
	"fmt"
	"slices"
	"strings"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"ragflow/internal/common"
)

func mysqlInstantUnsupported(err error) bool {
	var mysqlErr *mysqldriver.MySQLError
	if !errors.As(err, &mysqlErr) {
		return false
	}
	switch mysqlErr.Number {
	case 1064, 1235, 1800, 1845, 1846, 4080, 4092, 4158:
		return true
	}
	return false
}

func isLegacyIntegerColumn(columnType string) bool {
	columnType = normalizeColumnType(strings.TrimSuffix(columnType, " unsigned"))
	switch columnType {
	case "tinyint", "smallint", "mediumint", "int", "bigint":
		return true
	}
	return false
}

// migrateKnowledgebaseColumnsInstant avoids copying large unrelated dataset
// payloads when the old MySQL model ID and timestamp columns can be replaced
// using instant DDL. The final swap is atomic; until then the original
// timestamp columns remain authoritative, including after an interrupted run.
func migrateKnowledgebaseColumnsInstant(ctx context.Context, db *gorm.DB) error {
	if db.Dialector.Name() != "mysql" || !db.Migrator().HasTable("knowledgebase") {
		return nil
	}
	db = db.WithContext(ctx)
	const modelColumn = "tenant_embd_id"
	type timestampColumn struct {
		name, shadow string
	}
	timestamps := []timestampColumn{
		{"raptor_task_finish_at", "migration_raptor_task_finish_at"},
		{"mindmap_task_finish_at", "migration_mindmap_task_finish_at"},
	}
	modelType, modelNullable, modelExists, err := columnDefinition(ctx, db, "knowledgebase", modelColumn)
	if err != nil {
		return err
	}
	replaceModel := modelExists && isLegacyIntegerColumn(modelType)
	eligible := !modelExists || replaceModel || (modelType == "varchar(35)" && modelNullable)
	var pending []timestampColumn
	var shadows []string
	var additions []string
	for _, timestamp := range timestamps {
		columnType, nullable, exists, err := columnDefinition(ctx, db, "knowledgebase", timestamp.name)
		if err != nil {
			return err
		}
		shadowType, shadowNullable, shadowExists, err := columnDefinition(ctx, db, "knowledgebase", timestamp.shadow)
		if err != nil {
			return err
		}
		if shadowExists {
			if !exists || shadowType != "datetime" || !shadowNullable {
				return fmt.Errorf("unexpected migration column knowledgebase.%s", timestamp.shadow)
			}
			shadows = append(shadows, timestamp.shadow)
		}
		if exists && strings.HasPrefix(columnType, "varchar(") {
			pending = append(pending, timestamp)
			if !shadowExists {
				additions = append(additions, "ADD COLUMN "+timestamp.shadow+" DATETIME NULL")
			}
		} else if exists && (columnType != "datetime" || !nullable || shadowExists) {
			eligible = false
		}
	}

	// On unsupported schemas leave the original columns to the existing
	// grouped type migration. Remove any unpublished shadow columns first.
	fallback := func() error {
		if len(shadows) == 0 {
			return nil
		}
		drops := make([]string, 0, len(shadows))
		for _, shadow := range shadows {
			drops = append(drops, "DROP COLUMN "+shadow)
		}
		return db.Exec("ALTER TABLE knowledgebase " + strings.Join(drops, ", ")).Error
	}
	if !eligible || (!replaceModel && len(pending) == 0) {
		return fallback()
	}
	var supported int
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = 'information_schema'
		AND TABLE_NAME = 'INNODB_TABLES' AND COLUMN_NAME = 'TOTAL_ROW_VERSIONS'`).Scan(&supported).Error; err != nil {
		return err
	}
	if supported == 0 {
		return fallback()
	}
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.INNODB_TABLES
		WHERE NAME = CONCAT(DATABASE(), '/knowledgebase') AND ROW_FORMAT <> 'Compressed'
		AND TOTAL_ROW_VERSIONS <= 62`).Scan(&supported).Error; err != nil {
		// INNODB_TABLES requires the global PROCESS privilege. Managed
		// database accounts may have all schema privileges without it.
		var mysqlErr *mysqldriver.MySQLError
		if errors.As(err, &mysqlErr) {
			switch mysqlErr.Number {
			case 1044, 1142, 1227:
				common.Info("InnoDB table metadata access denied, using standard knowledgebase column migration")
				return fallback()
			}
		}
		return err
	}
	if supported == 0 {
		return fallback()
	}
	indexes, supportedIndexes, err := readMySQLMigrationIndexes(db, "knowledgebase")
	if err != nil {
		return err
	}
	if !supportedIndexes {
		return fallback()
	}
	var indexDrops []string
	columns := []string{modelColumn}
	for _, timestamp := range pending {
		columns = append(columns, timestamp.name)
	}
	for _, index := range indexes {
		for _, timestamp := range pending {
			if slices.Contains(index.columns, timestamp.name) {
				return fallback()
			}
		}
		if !replaceModel || !slices.Contains(index.columns, modelColumn) {
			continue
		}
		// Only drop the ordinary model index that schema convergence will
		// recreate. Custom, unique and composite indexes need a normal ALTER.
		if !index.plain || index.unique || len(index.columns) != 1 ||
			(index.name != "idx_knowledgebase_tenant_embd_id" && index.name != "knowledgebase_tenant_embd_id") {
			return fallback()
		}
		indexDrops = append(indexDrops, "DROP INDEX "+quoteMySQLMigrationIdentifier(index.name))
	}
	var foreignKeys int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.KEY_COLUMN_USAGE
		WHERE (TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'knowledgebase' AND COLUMN_NAME IN ? AND REFERENCED_TABLE_NAME IS NOT NULL)
		   OR (REFERENCED_TABLE_SCHEMA = DATABASE() AND REFERENCED_TABLE_NAME = 'knowledgebase' AND REFERENCED_COLUMN_NAME IN ?)`,
		columns, columns).Scan(&foreignKeys).Error; err != nil {
		return err
	}
	if foreignKeys != 0 {
		return fallback()
	}

	if len(additions) > 0 {
		if err := db.Exec("ALTER TABLE knowledgebase " + strings.Join(additions, ", ") + ", ALGORITHM=INSTANT").Error; err != nil {
			if mysqlInstantUnsupported(err) {
				return fallback()
			}
			return err
		}
		shadows = shadows[:0]
		for _, timestamp := range pending {
			shadows = append(shadows, timestamp.shadow)
		}
	}
	var swap, assignments, conditions, invalid []string
	for _, timestamp := range pending {
		assignments = append(assignments, timestamp.shadow+" = CAST("+timestamp.name+" AS DATETIME)")
		conditions = append(conditions, timestamp.name+" IS NOT NULL OR "+timestamp.shadow+" IS NOT NULL")
		invalid = append(invalid, "("+timestamp.name+" IS NOT NULL AND "+timestamp.shadow+" IS NULL)")
		swap = append(swap, "DROP COLUMN "+timestamp.name, "RENAME COLUMN "+timestamp.shadow+" TO "+timestamp.name)
	}
	if len(assignments) > 0 {
		if err := db.Exec("UPDATE knowledgebase SET " + strings.Join(assignments, ", ") + " WHERE " + strings.Join(conditions, " OR ")).Error; err != nil {
			var mysqlErr *mysqldriver.MySQLError
			if errors.As(err, &mysqlErr) && (mysqlErr.Number == 1292 || mysqlErr.Number == 1411 || mysqlErr.Number == 1525) {
				// Leave unusual date strings to the original ALTER, which
				// uses the server's established conversion and SQL-mode rules.
				return fallback()
			}
			return fmt.Errorf("copy knowledgebase timestamps: %w", err)
		}
		var invalidCount int64
		if err := db.Raw("SELECT COUNT(*) FROM knowledgebase WHERE " + strings.Join(invalid, " OR ")).Scan(&invalidCount).Error; err != nil {
			return err
		}
		if invalidCount != 0 {
			return fallback()
		}
	}
	if replaceModel {
		// No integer can contain a valid 32-character model ID or 35-character
		// model-group reference. All these values would otherwise be cleared.
		swap = append(swap, "DROP COLUMN "+modelColumn, fmt.Sprintf("ADD COLUMN %s VARCHAR(%d) NULL", modelColumn, common.GroupModelRefWidth))
	}
	if len(indexDrops) > 0 {
		if err := db.Exec("ALTER TABLE knowledgebase " + strings.Join(indexDrops, ", ") + ", ALGORITHM=INPLACE, LOCK=NONE").Error; err != nil {
			var mysqlErr *mysqldriver.MySQLError
			if mysqlInstantUnsupported(err) || (errors.As(err, &mysqlErr) && mysqlErr.Number == 1553) {
				return fallback()
			}
			return err
		}
	}
	if err := db.Exec("ALTER TABLE knowledgebase " + strings.Join(swap, ", ") + ", ALGORITHM=INSTANT").Error; err != nil {
		if mysqlInstantUnsupported(err) {
			return fallback()
		}
		return err
	}
	common.Info("Converted knowledgebase legacy columns using instant DDL")
	return nil
}
