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

//go:build migration_examples

package migration

import (
	"context"
	"gorm.io/gorm"
)

// In v000001_add_table.go, register the step from init:
// func init() { register("Create the dataset review table", addDatasetReviewTable) }

type datasetReview struct {
	ID   string  `gorm:"primaryKey;size:32"`
	Note *string `gorm:"size:255"`
}

func addDatasetReviewTable(ctx context.Context, db *gorm.DB) error {
	m := db.WithContext(ctx).Migrator()
	if m.HasTable(&datasetReview{}) {
		return nil
	}
	return m.CreateTable(&datasetReview{})
}
