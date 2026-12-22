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

package migration

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

func init() {
	register("Add compilation template lifecycle columns", addCompilationTemplateLifecycleColumns)
}

// compilationTemplateLifecycleColumns is this step's own definition of the
// compilation_template table as of this version. A shipped step must not change
// when the entity does, so only the columns this step adds are declared, plus
// the primary key GORM needs to know the table.
type compilationTemplateLifecycleColumns struct {
	ID            string  `gorm:"column:id;primaryKey;size:32"`
	MCPServers    *string `gorm:"column:mcp_servers;type:json"`
	Version       int     `gorm:"column:version;not null;default:0;index"`
	PublishStatus string  `gorm:"column:publish_status;size:16;not null;default:draft;index"`
	PublishedAt   *int64  `gorm:"column:published_at"`
	PublishedBy   *string `gorm:"column:published_by;size:64"`
	ReviewNote    *string `gorm:"column:review_note;type:text"`
	ReviewedBy    *string `gorm:"column:reviewed_by;size:64"`
	ReviewedAt    *int64  `gorm:"column:reviewed_at"`
}

func (compilationTemplateLifecycleColumns) TableName() string {
	return "compilation_template"
}

// addCompilationTemplateLifecycleColumns upgrades databases initialized before
// compilation templates gained publishing state. Fresh databases get the same
// columns from the baseline AutoMigrate; existing databases skipped the baseline
// once their database_version row existed, so the columns have to be added here.
// Every operation checks first so a partially applied step can be retried.
func addCompilationTemplateLifecycleColumns(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	model := &compilationTemplateLifecycleColumns{}
	if !migrator.HasTable(model) {
		// A database that never had the table gets it from the baseline
		// AutoMigrate; nothing to add here.
		return nil
	}
	columns := []struct {
		field  string
		column string
	}{
		{"MCPServers", "mcp_servers"},
		{"Version", "version"},
		{"PublishStatus", "publish_status"},
		{"PublishedAt", "published_at"},
		{"PublishedBy", "published_by"},
		{"ReviewNote", "review_note"},
		{"ReviewedBy", "reviewed_by"},
		{"ReviewedAt", "reviewed_at"},
	}
	for _, spec := range columns {
		if migrator.HasColumn(model, spec.field) {
			continue
		}
		if err := migrator.AddColumn(model, spec.field); err != nil {
			return fmt.Errorf("add compilation_template.%s: %w", spec.column, err)
		}
	}
	for _, index := range []string{
		"idx_compilation_template_version",
		"idx_compilation_template_publish_status",
	} {
		if migrator.HasIndex(model, index) {
			continue
		}
		if err := migrator.CreateIndex(model, index); err != nil {
			return fmt.Errorf("create compilation_template index %s: %w", index, err)
		}
	}
	return nil
}
