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
	register("Preserve sync task identity in logs", preserveSyncLogIdentity)
}

type syncLogIdentity struct {
	ConnectorName *string `gorm:"column:connector_name;size:128"`
	DatasetName   *string `gorm:"column:dataset_name;size:128"`
	OwnerUserID   *string `gorm:"column:owner_user_id;size:32"`
	OwnerNickname *string `gorm:"column:owner_nickname;size:100"`
	OwnerEmail    *string `gorm:"column:owner_email;size:255"`
}

func (syncLogIdentity) TableName() string { return "sync_logs" }

func preserveSyncLogIdentity(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	model := &syncLogIdentity{}
	for _, column := range []string{"ConnectorName", "DatasetName", "OwnerUserID", "OwnerNickname", "OwnerEmail"} {
		if !db.Migrator().HasColumn(model, column) {
			if err := db.Migrator().AddColumn(model, column); err != nil {
				return err
			}
		}
	}
	statement := &gorm.Statement{DB: db}
	// Missing source records stay unknown; rerunning cannot overwrite captured identity.
	return db.Exec(`UPDATE sync_logs SET
		connector_name = COALESCE(connector_name, (SELECT c.name FROM connector c WHERE c.id = sync_logs.connector_id)),
		dataset_name = COALESCE(dataset_name, (SELECT kb.name FROM knowledgebase kb WHERE kb.id = sync_logs.kb_id)),
		owner_user_id = COALESCE(owner_user_id, (SELECT c.user_id FROM connector c WHERE c.id = sync_logs.connector_id)),
		owner_nickname = COALESCE(owner_nickname, (SELECT u.nickname FROM connector c JOIN ` + statement.Quote("user") + ` u ON u.id = c.user_id WHERE c.id = sync_logs.connector_id)),
		owner_email = COALESCE(owner_email, (SELECT u.email FROM connector c JOIN ` + statement.Quote("user") + ` u ON u.id = c.user_id WHERE c.id = sync_logs.connector_id))
		WHERE connector_name IS NULL OR dataset_name IS NULL OR owner_user_id IS NULL OR owner_nickname IS NULL OR owner_email IS NULL`).Error
}
