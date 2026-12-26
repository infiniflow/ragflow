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
	register("Add optional chat turn snapshots", addTurnView)
}

type turnViewColumn struct {
	TurnView *string `gorm:"column:turn_view;size:131072"`
}

func (turnViewColumn) TableName() string { return "conversation_message" }

func addTurnView(ctx context.Context, db *gorm.DB) error {
	m := db.WithContext(ctx).Migrator()
	column := &turnViewColumn{}
	if !m.HasTable(column) || m.HasColumn(column, "TurnView") {
		return nil
	}
	return m.AddColumn(column, "TurnView")
}
