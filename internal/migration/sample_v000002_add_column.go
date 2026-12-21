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

// In v000002_add_column.go, register the step from init:
// func init() { register("Add the reviewer to dataset reviews", addDatasetReviewReviewer) }

// Keep a local model with the column definition as of this version.
type datasetReviewWithReviewer struct {
	Reviewer *string `gorm:"size:32"`
}

func (datasetReviewWithReviewer) TableName() string { return "dataset_reviews" }

func addDatasetReviewReviewer(ctx context.Context, db *gorm.DB) error {
	m := db.WithContext(ctx).Migrator()
	model := &datasetReviewWithReviewer{}
	if m.HasColumn(model, "Reviewer") {
		return nil
	}
	return m.AddColumn(model, "Reviewer")
}
