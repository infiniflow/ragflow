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

// In v000005_rename_column.go, register the step from init:
// func init() { register("Rename review note to review text", renameDatasetReviewNote) }

type reviewNoteColumns struct {
	Note       *string `gorm:"size:255"`
	ReviewText *string `gorm:"size:255"`
}

func (reviewNoteColumns) TableName() string { return "review_notes" }

func renameDatasetReviewNote(ctx context.Context, db *gorm.DB) error {
	m := db.WithContext(ctx).Migrator()
	model := &reviewNoteColumns{}
	if !m.HasColumn(model, "Note") && m.HasColumn(model, "ReviewText") {
		return nil
	}
	return m.RenameColumn(model, "Note", "ReviewText")
}
