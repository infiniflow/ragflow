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
	"ragflow/internal/entity"
)

func init() {
	register("Record chat turn ownership and operation receipts", createChatTurns)
}

func createChatTurns(ctx context.Context, db *gorm.DB) error {
	// The request and operation IDs are case-sensitive, including in unique indexes.
	if db.Dialector.Name() == "mysql" {
		db = db.Set("gorm:table_options", "DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin")
	}
	m := db.WithContext(ctx).Migrator()
	for _, table := range []any{&entity.ChatTurn{}, &entity.ChatTurnOperation{}} {
		if !m.HasTable(table) {
			if err := m.CreateTable(table); err != nil {
				return err
			}
		}
	}
	// Resume a partially applied migration if table creation committed before all indexes were created.
	for _, index := range []string{"idx_turn_request", "idx_turn_active", "idx_turn_heartbeat"} {
		if !m.HasIndex(&entity.ChatTurn{}, index) {
			if err := m.CreateIndex(&entity.ChatTurn{}, index); err != nil {
				return err
			}
		}
	}
	return nil
}
