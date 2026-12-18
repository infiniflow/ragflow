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

	"gorm.io/gorm"
)

func init() {
	register("Create the dataset metadata field table", createDatasetMetadataFieldTable)
}

// datasetMetadataFieldRow is this table's shape at version 3. It is spelled out
// here rather than reusing internal/entity on purpose: a shipped step must not
// change when the entity does, or the table a database migrates to would depend
// on which binary ran the step.
type datasetMetadataFieldRow struct {
	// A metadata field's type is scoped to a dataset, so the same key in another
	// dataset may be a different type.
	KBID string `gorm:"column:kb_id;size:32;not null;primaryKey"`
	// The column cannot be named `key`: it is reserved in MySQL.
	Key string `gorm:"column:metadata_key;size:128;not null;primaryKey"`
	// TenantID scopes the row for cleanup by tenant; reads address the field
	// through KBID, so this column is not part of any lookup.
	TenantID string `gorm:"column:tenant_id;size:32;not null;index:idx_dataset_metadata_field_tenant_id"`
	// Type is one of common.MetadataTypeString/Number/Time/List.
	Type string `gorm:"column:type;size:16;not null"`
}

func (datasetMetadataFieldRow) TableName() string { return "dataset_metadata_field" }

// createDatasetMetadataFieldTable creates the table the metadata write path
// records a field's type in before its first value lands.
//
// Safe to retry: a database that was created from scratch also reaches this step
// (the table is deliberately not in the baseline AutoMigrate list, so the step is
// the only definition of the table), and a run that committed the create but not
// the version lands here again, where the existing table and index are left
// alone.
func createDatasetMetadataFieldTable(ctx context.Context, db *gorm.DB) error {
	migrator := db.WithContext(ctx).Migrator()
	model := &datasetMetadataFieldRow{}
	if !migrator.HasTable(model) {
		if err := migrator.CreateTable(model); err != nil {
			return err
		}
	}
	// CreateTable normally builds the indexes too, but a dialector may create
	// them separately, and a wrapper may skip them: the tenant index is what the
	// per-tenant cleanup reads, so it is added when missing.
	const index = "idx_dataset_metadata_field_tenant_id"
	if !migrator.HasIndex(model, index) {
		return migrator.CreateIndex(model, index)
	}
	return nil
}
