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

// DatasetMetadataField is the value contract of one metadata field of a dataset:
// one row per key. Its type is never updated.
//
// The type must outlive the values it describes, so it is a row, not a property
// of the current data: it is dropped only once no document holds the key. A
// declared field is recorded here too on its first write, and a declaration may
// not change the type of a field that already has a row.
//
// The primary key (kb_id, metadata_key) makes a concurrent second declaration
// lose the insert. The precision and the check result follow the declaration and
// the stored values, and nothing reads when they changed, so the row does not
// embed BaseModel.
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
	// TimePrecision is one of the common.MetadataPrecision constants for a time
	// field that declares one, and blank otherwise.
	TimePrecision string `gorm:"column:time_precision;size:16;not null;default:''" json:"time_precision"`
	// VerifiedContract is the fingerprint of the contract that every stored value
	// of the field was found to meet (common.MetadataFieldContract.Fingerprint).
	// Blank means unchecked, or that a value does not meet it. Only the check of
	// the stored values sets it; a write can only clear it.
	VerifiedContract string `gorm:"column:verified_contract;size:64;not null;default:''" json:"-"`
}

// TableName specifies the table name.
func (DatasetMetadataField) TableName() string {
	return "dataset_metadata_field"
}

// DatasetMetadataCheck asks for the stored metadata values of one dataset to be
// checked against its field contracts. The row is the request: it is deleted when
// the check is done, so a check that a restart interrupts runs again. The
// migration queues every dataset that existed before the contracts, which is the
// one-time backfill of their unrecorded fields.
type DatasetMetadataCheck struct {
	KBID string `gorm:"column:kb_id;size:32;not null;primaryKey" json:"kb_id"`
	// Token changes on every request. A check only commits while the token it
	// started from is still there, so it cannot confirm values it did not read.
	Token string `gorm:"column:token;size:32;not null" json:"token"`
}

// TableName specifies the table name.
func (DatasetMetadataCheck) TableName() string {
	return "dataset_metadata_check"
}
