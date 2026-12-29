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
	register("Record metadata field contracts and queue legacy datasets for a check", addMetadataFieldContract)
}

type metadataFieldContractColumns struct {
	TimePrecision    string `gorm:"column:time_precision;size:16;not null;default:''"`
	VerifiedContract string `gorm:"column:verified_contract;size:64;not null;default:''"`
}

func (metadataFieldContractColumns) TableName() string { return "dataset_metadata_field" }

type datasetMetadataCheckRow struct {
	KBID  string `gorm:"column:kb_id;size:32;not null;primaryKey"`
	Token string `gorm:"column:token;size:32;not null"`
}

func (datasetMetadataCheckRow) TableName() string { return "dataset_metadata_check" }

// addMetadataFieldContract adds the contract columns and queues every existing
// dataset for one check of its stored metadata.
//
// The values live in the document engine, which a migration cannot reach, so this
// step only writes the queue. The server reads the values and records the fields
// (service.StartMetadataContractChecks). A dataset created later needs no backfill
// and is not queued here.
//
// Safe to retry: columns, table and queued rows that exist are left alone.
func addMetadataFieldContract(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	migrator := db.Migrator()
	columns := &metadataFieldContractColumns{}
	if !migrator.HasTable(columns) {
		return nil
	}
	for _, field := range []string{"TimePrecision", "VerifiedContract"} {
		if migrator.HasColumn(columns, field) {
			continue
		}
		if err := migrator.AddColumn(columns, field); err != nil {
			return err
		}
	}
	if !migrator.HasTable(&datasetMetadataCheckRow{}) {
		if err := migrator.CreateTable(&datasetMetadataCheckRow{}); err != nil {
			return err
		}
	}
	if !migrator.HasTable("knowledgebase") {
		return nil
	}
	return db.Exec(
		"INSERT INTO dataset_metadata_check (kb_id, token) " +
			"SELECT kb.id, 'backfill' FROM knowledgebase kb " +
			"WHERE NOT EXISTS (SELECT 1 FROM dataset_metadata_check queued WHERE queued.kb_id = kb.id)",
	).Error
}
