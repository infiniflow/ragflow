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

import "testing"

func TestMigrationExamples(t *testing.T) {
	ctx := t.Context()
	db := openMigrationTestDB(t)
	for _, apply := range []func() error{
		func() error { return addDatasetReviewTable(ctx, db) },
		func() error { return addDatasetReviewReviewer(ctx, db) },
		func() error { return addDatasetReviewIndex(ctx, db) },
		func() error { return renameDatasetReviewTable(ctx, db) },
		func() error { return renameDatasetReviewNote(ctx, db) },
		func() error { return backfillDatasetReviewText(ctx, db) },
	} {
		for range 2 {
			if err := apply(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
