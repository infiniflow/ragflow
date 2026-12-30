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

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"ragflow/internal/entity"
)

// InsertMissingSystemSettings inserts seed rows into system_settings,
// ignoring rows whose name already exists so operator edits survive restarts.
// It returns the number of inserted rows.
func InsertMissingSystemSettings(ctx context.Context, db *gorm.DB, seeds []entity.SystemSettings) (int64, error) {
	if len(seeds) == 0 {
		return 0, nil
	}
	result := db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "name"}},
		DoNothing: true,
	}).Create(&seeds)
	if result.Error != nil {
		return 0, fmt.Errorf("failed to insert system settings: %w", result.Error)
	}
	return result.RowsAffected, nil
}
