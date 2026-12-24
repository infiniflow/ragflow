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

// In v000003_add_index.go, register the step from init:
// func init() { register("Index dataset reviews by reviewer", addDatasetReviewIndex) }

type datasetReviewReviewerIndex struct {
	Reviewer *string `gorm:"size:32;index:idx_dataset_reviews_reviewer"`
}

func (datasetReviewReviewerIndex) TableName() string { return "dataset_reviews" }

func addDatasetReviewIndex(ctx context.Context, db *gorm.DB) error {
	const index = "idx_dataset_reviews_reviewer"
	m := db.WithContext(ctx).Migrator()
	model := &datasetReviewReviewerIndex{}
	if m.HasIndex(model, index) {
		return nil
	}
	return m.CreateIndex(model, index)
}
