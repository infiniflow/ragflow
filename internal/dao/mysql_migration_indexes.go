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
	"gorm.io/gorm/schema"

	"ragflow/internal/common"
)

// MySQL's GORM GetIndexes omits prefix lengths, ordering and visibility. Read
// those attributes before deciding that two physical indexes are equivalent.
type mysqlMigrationIndex struct {
	name    string
	columns []string
	unique  bool
	plain   bool
}

func readMySQLMigrationIndexes(db *gorm.DB, table string) ([]mysqlMigrationIndex, bool, error) {
	var rows []struct {
		IndexName    string
		ColumnName   string
		NonUnique    int
		IndexType    string
		Direction    string
		SubPart      *int
		Visible      string
		IndexComment string
	}
	err := db.Raw(`SELECT INDEX_NAME AS index_name, COLUMN_NAME AS column_name, NON_UNIQUE AS non_unique, INDEX_TYPE AS index_type,
		COLLATION AS direction, SUB_PART AS sub_part, IS_VISIBLE AS visible, INDEX_COMMENT AS index_comment
		FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?
		ORDER BY INDEX_NAME, SEQ_IN_INDEX`, table).Scan(&rows).Error
	if err != nil {
		var mysqlErr *mysqldriver.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == 1054 {
			// Older MySQL-compatible servers cannot report index visibility.
			return nil, false, nil
		}
		return nil, false, err
	}
	var indexes []mysqlMigrationIndex
	for _, row := range rows {
		if len(indexes) == 0 || indexes[len(indexes)-1].name != row.IndexName {
			indexes = append(indexes, mysqlMigrationIndex{name: row.IndexName, unique: row.NonUnique == 0, plain: true})
		}
		index := &indexes[len(indexes)-1]
		index.columns = append(index.columns, row.ColumnName)
		index.plain = index.plain && row.ColumnName != "" && row.SubPart == nil &&
			row.IndexType == "BTREE" && row.Direction == "A" && row.Visible == "YES" && row.IndexComment == ""
	}
	return indexes, true, nil
}

func quoteMySQLMigrationIdentifier(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// mysqlMigrationIndexPlan is scoped to one existing table. Missing ordinary
// indexes are built together after GORM has converged the columns.
type mysqlMigrationIndexPlan struct {
	table string
	skip  map[string]bool
}

func migrateMySQLModelSchema(ctx context.Context, db *gorm.DB, model any, stmt *gorm.Statement) (bool, error) {
	dialector, ok := db.Dialector.(migrationAwareDialector)
	if !ok || !db.Migrator().HasTable(model) {
		return false, nil
	}
	var engine string
	if err := db.Raw("SELECT ENGINE FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?", stmt.Table).Scan(&engine).Error; err != nil {
		return true, err
	}
	if !strings.EqualFold(engine, "InnoDB") {
		return false, nil
	}
	indexes, supported, err := readMySQLMigrationIndexes(db, stmt.Table)
	if err != nil || !supported {
		return supported, err
	}
	expected := stmt.Schema.ParseIndexes()
	expectedNames := make(map[string]bool, len(expected))
	for _, index := range expected {
		expectedNames[index.Name] = true
	}
	plan := &mysqlMigrationIndexPlan{table: stmt.Table, skip: make(map[string]bool)}
	var deferred []*schema.Index
	var changes []string
	// Keep names stable for logs and for choosing among equivalent indexes.
	slices.SortFunc(expected, func(a, b *schema.Index) int {
		return strings.Compare(a.Name, b.Name)
	})
	removed := make(map[string]bool)
	for _, index := range expected {
		name := index.Name
		columns, simple := schemaIndexColumns(index)
		if !simple || index.Comment != "" {
			continue
		}
		unique := strings.EqualFold(index.Class, "UNIQUE")
		if unique {
			exists, err := hasUniqueIndex(ctx, db, stmt.Table, columns)
			if err != nil {
				return true, err
			}
			if exists {
				plan.skip[name] = true
			}
			continue
		}
		var matches []mysqlMigrationIndex
		var canonical *mysqlMigrationIndex
		for i := range indexes {
			stored := &indexes[i]
			if removed[stored.name] {
				continue
			}
			if strings.EqualFold(stored.name, name) {
				canonical = stored
			}
			if stored.plain && sameIndexColumnOrder(stored.columns, columns) {
				matches = append(matches, *stored)
			}
		}
		if canonical != nil && (!canonical.plain || !sameIndexColumnOrder(canonical.columns, columns)) {
			// A same-name index with a different definition is left to the
			// existing schema migration behavior.
			continue
		}
		if len(matches) == 0 {
			if canonical == nil {
				plan.skip[name] = true
				deferred = append(deferred, index)
			}
			continue
		}
		plan.skip[name] = true

		keep := matches[0]
		if canonical != nil {
			keep = *canonical
		} else {
			for _, match := range matches {
				if match.unique || !expectedNames[match.name] {
					keep = match
					if match.unique {
						break
					}
				}
			}
			if !keep.unique && !expectedNames[keep.name] {
				changes = append(changes, "RENAME INDEX "+quoteMySQLMigrationIdentifier(keep.name)+" TO "+quoteMySQLMigrationIdentifier(name))
				for i := range indexes {
					if indexes[i].name == keep.name {
						indexes[i].name = name
						break
					}
				}
			}
		}
		for _, match := range matches {
			if match.name == keep.name || match.unique || expectedNames[match.name] {
				continue
			}
			changes = append(changes, "DROP INDEX "+quoteMySQLMigrationIdentifier(match.name))
			removed[match.name] = true
		}
	}
	table := quoteMySQLMigrationIdentifier(stmt.Table)
	if len(changes) > 0 {
		if err := db.Exec("ALTER TABLE " + table + " " + strings.Join(changes, ", ")).Error; err != nil {
			// An index may support a foreign key even when another index
			// has identical columns. Retain it if InnoDB refuses the drop.
			var mysqlErr *mysqldriver.MySQLError
			if !errors.As(err, &mysqlErr) || mysqlErr.Number != 1553 {
				return true, err
			}
			for _, change := range changes {
				if err := db.Exec("ALTER TABLE " + table + " " + change).Error; err != nil {
					if strings.HasPrefix(change, "DROP INDEX ") && errors.As(err, &mysqlErr) && mysqlErr.Number == 1553 {
						common.Warn("Retaining index used by a foreign key")
						continue
					}
					return true, err
				}
			}
		}
	}
	dialector.indexPlan = plan
	scoped := db.WithContext(ctx).Session(&gorm.Session{})
	scoped.Dialector = dialector
	if err := autoMigrateSafely(ctx, scoped, model); err != nil {
		return true, err
	}
	if len(deferred) == 0 {
		return true, nil
	}
	// A column or foreign-key operation may itself have created an index.
	// Check the final table before submitting all missing indexes together.
	indexes, _, err = readMySQLMigrationIndexes(db, stmt.Table)
	if err != nil {
		return true, err
	}
	var additions []string
	for _, index := range deferred {
		columns, _ := schemaIndexColumns(index)
		if slices.ContainsFunc(indexes, func(stored mysqlMigrationIndex) bool {
			return strings.EqualFold(stored.name, index.Name) ||
				(stored.plain && sameIndexColumnOrder(stored.columns, columns))
		}) {
			continue
		}
		indexes = append(indexes, mysqlMigrationIndex{name: index.Name, columns: slices.Clone(columns), plain: true})
		for i := range columns {
			columns[i] = quoteMySQLMigrationIdentifier(columns[i])
		}
		additions = append(additions, fmt.Sprintf("ADD INDEX %s (%s)", quoteMySQLMigrationIdentifier(index.Name), strings.Join(columns, ", ")))
	}
	if len(additions) > 0 {
		if err := db.Exec("ALTER TABLE " + table + " " + strings.Join(additions, ", ")).Error; err != nil {
			return true, err
		}
	}
	return true, nil
}
