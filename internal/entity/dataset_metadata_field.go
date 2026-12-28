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

package entity

// DatasetMetadataField is the value-type contract of one metadata field of a
// dataset: one row per key, never updated.
//
// The type must outlive the values it describes, so it is a row, not a property
// of the current data: it is dropped only once no document holds the key. A
// declared field is recorded here too on its first write, and a declaration may
// not change the type of a field that already has a row.
//
// The primary key (kb_id, metadata_key) makes a concurrent second declaration
// lose the insert; no row is ever updated, so it does not embed BaseModel (its
// four timestamp columns would describe an update that never happens).
type DatasetMetadataField struct {
	// KBID is the dataset's knowledgebase id: a dataset is the scope of a field
	// type, so the same key in another dataset may be a different type.
	KBID string `gorm:"column:kb_id;size:32;not null;primaryKey" json:"kb_id"`
	// Key is the metadata key. The column cannot be named `key` - it is reserved
	// in MySQL.
	Key string `gorm:"column:metadata_key;size:128;not null;primaryKey" json:"metadata_key"`
	// TenantID scopes the row for cleanup by tenant; nothing looks a field up
	// through it.
	TenantID string `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	// Type is one of common.MetadataTypeString/Number/Time/List.
	Type string `gorm:"column:type;size:16;not null" json:"type"`
}

// TableName specifies the table name.
func (DatasetMetadataField) TableName() string {
	return "dataset_metadata_field"
}
