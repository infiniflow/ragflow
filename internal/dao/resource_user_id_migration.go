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

	"ragflow/internal/entity"
	"ragflow/internal/migration/progress"

	"gorm.io/gorm"
)

const resourceUserIDMigrationTargetVersion = "v1.0.0.1"

type resourceUserIDColumn struct {
	table          string
	model          interface{}
	ownerField     string
	ownerColumn    string
	fallbackField  string
	fallbackColumn string
}

var resourceUserIDColumns = []resourceUserIDColumn{
	{table: "chat_channel", model: &entity.ChatChannel{}, ownerField: "TenantID", ownerColumn: "tenant_id"},
	{table: "compilation_template_group", model: &entity.CompilationTemplateGroup{}, ownerField: "TenantID", ownerColumn: "tenant_id"},
	{table: "compilation_template", model: &entity.CompilationTemplate{}, ownerField: "TenantID", ownerColumn: "tenant_id"},
	{table: "connector", model: &entity.Connector{}, ownerField: "TenantID", ownerColumn: "tenant_id"},
	{table: "dialog", model: &entity.Chat{}, ownerField: "TenantID", ownerColumn: "tenant_id"},
	{table: "file", model: &entity.File{}, ownerField: "CreatedBy", ownerColumn: "created_by", fallbackField: "TenantID", fallbackColumn: "tenant_id"},
	{table: "knowledgebase", model: &entity.Knowledgebase{}, ownerField: "CreatedBy", ownerColumn: "created_by", fallbackField: "TenantID", fallbackColumn: "tenant_id"},
	{table: "memory", model: &entity.Memory{}, ownerField: "TenantID", ownerColumn: "tenant_id"},
	{table: "search", model: &entity.Search{}, ownerField: "CreatedBy", ownerColumn: "created_by", fallbackField: "TenantID", fallbackColumn: "tenant_id"},
	{table: "mcp_server", model: &entity.MCPServer{}, ownerField: "TenantID", ownerColumn: "tenant_id"},
	{table: "skill_spaces", model: &entity.SkillSpace{}, ownerField: "TenantID", ownerColumn: "tenant_id"},
	{table: "document", model: &entity.Document{}, ownerField: "CreatedBy", ownerColumn: "created_by"},
}

func (resource resourceUserIDColumn) hasSourceColumns(migrator gorm.Migrator) bool {
	return migrator.HasColumn(resource.model, resource.ownerField) &&
		(resource.fallbackField == "" || migrator.HasColumn(resource.model, resource.fallbackField))
}

func (resource resourceUserIDColumn) ensureUserIDColumn(migrator gorm.Migrator) error {
	if migrator.HasColumn(resource.model, "UserID") {
		return nil
	}
	return migrator.AddColumn(resource.model, "UserID")
}

func (resource resourceUserIDColumn) ownerExpression() string {
	owner := fmt.Sprintf("NULLIF(%s, '')", resource.ownerColumn)
	if resource.fallbackColumn != "" {
		return fmt.Sprintf("COALESCE(%s, NULLIF(%s, ''), '')", owner, resource.fallbackColumn)
	}
	return fmt.Sprintf("COALESCE(%s, '')", owner)
}

func missingResourceUserID(ownerExpr string) string {
	return "user_id IS NULL OR (user_id = '' AND " + ownerExpr + " <> '')"
}

// prepareResourceUserIDs backfills missing owner columns on existing MySQL
// tables before AutoMigrate builds their secondary indexes. The later pass
// still completes upgrades where the source columns only become available
// after schema convergence.
func prepareResourceUserIDs(ctx context.Context, db *gorm.DB) error {
	if db.Dialector.Name() != "mysql" {
		return nil
	}
	version, err := GetDatabaseMigrationVersion(ctx, db)
	if err != nil || shouldSkipMigration(version, resourceUserIDMigrationTargetVersion) {
		return err
	}
	scoped := db.WithContext(ctx)
	migrator := scoped.Migrator()
	for _, resource := range resourceUserIDColumns {
		if !migrator.HasTable(resource.model) ||
			!resource.hasSourceColumns(migrator) ||
			migrator.HasIndex(resource.model, "UserID") {
			continue
		}
		if err := progress.RunStep(ctx, "table "+resource.table, func() error {
			if err := resource.ensureUserIDColumn(migrator); err != nil {
				return err
			}
			return backfillResourceUserID(scoped, resource)
		}); err != nil {
			return err
		}
	}
	return nil
}

// migrateResourceUserIDs fills owner IDs added to resource tables. Existing
// created_by values identify the resource owner; tables without created_by
// retain the OSS invariant that tenant_id identifies the owner.
func migrateResourceUserIDs(ctx context.Context, db *gorm.DB) error {
	version, err := GetDatabaseMigrationVersion(ctx, db)
	if err != nil {
		return fmt.Errorf("read database migration version: %w", err)
	}
	if shouldSkipMigration(version, resourceUserIDMigrationTargetVersion) {
		return nil
	}

	scoped := db.WithContext(ctx)
	migrator := scoped.Migrator()
	for _, resource := range resourceUserIDColumns {
		if !migrator.HasTable(resource.model) {
			continue
		}
		if err := progress.RunStep(ctx, "table "+resource.table, func() error {
			if !migrator.HasColumn(resource.model, "UserID") {
				return fmt.Errorf("%s.user_id is missing after GORM migration", resource.table)
			}
			if !migrator.HasColumn(resource.model, resource.ownerField) {
				return fmt.Errorf("%s.%s is missing", resource.table, resource.ownerColumn)
			}
			if resource.fallbackField != "" && !migrator.HasColumn(resource.model, resource.fallbackField) {
				return fmt.Errorf("%s.%s is missing", resource.table, resource.fallbackColumn)
			}

			return backfillResourceUserID(scoped, resource)
		}); err != nil {
			return err
		}
	}
	if err := setDatabaseMigrationVersion(ctx, db, resourceUserIDMigrationTargetVersion); err != nil {
		return fmt.Errorf("mark database migration version %s: %w", resourceUserIDMigrationTargetVersion, err)
	}
	return nil
}

func backfillResourceUserID(db *gorm.DB, resource resourceUserIDColumn) error {
	ownerExpr := resource.ownerExpression()
	query := db.Table(resource.table).Where(missingResourceUserID(ownerExpr))
	if db.Dialector.Name() != "mysql" {
		return query.UpdateColumn("user_id", gorm.Expr(ownerExpr)).Error
	}

	// Use primary-key pages to bound transaction and binary-log cache size.
	// The predicate also excludes already-correct empty owner values on retry.
	const pageSize = 4000
	var lastID string
	for {
		page := query.Session(&gorm.Session{}).Order("id").Limit(pageSize)
		if lastID != "" {
			page = page.Where("id > ?", lastID)
		}
		var ids []string
		if err := page.Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		pageEnd := ids[len(ids)-1]
		update := query.Session(&gorm.Session{}).Where("id <= ?", pageEnd)
		if lastID != "" {
			update = update.Where("id > ?", lastID)
		}
		if err := update.UpdateColumn("user_id", gorm.Expr(ownerExpr)).Error; err != nil {
			return fmt.Errorf("backfill %s.user_id from %s: %w", resource.table, resource.ownerColumn, err)
		}
		if len(ids) < pageSize {
			return nil
		}
		lastID = pageEnd
	}
}
