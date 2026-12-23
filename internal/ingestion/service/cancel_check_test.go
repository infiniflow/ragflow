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

package service

import (
	"context"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
)

// TestDefaultCancelCheckReadsStoppingStatusOnly pins the single-signal cancel
// design: the DB STOPPING status is the only cancel source, so a stale flag
// from a previous run can never cancel a freshly retried RUNNING run.
func TestDefaultCancelCheckReadsStoppingStatusOnly(t *testing.T) {
	db := testutil.SetupTestDB(t)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()
	_, _, _, taskID := testutil.SeedTestData(t, db)
	ingestor := newUnitIngestor("cancel-check", 1)

	for _, tc := range []struct {
		status string
		want   bool
	}{
		{common.CREATED, false},
		{common.SCHEDULED, false},
		{common.RUNNING, false},
		{common.STOPPING, true},
		{common.COMPLETED, false},
		{common.STOPPED, false},
		{common.FAILED, false},
	} {
		if err := db.Model(&entity.IngestionTask{}).Where("id = ?", taskID).Update("status", tc.status).Error; err != nil {
			t.Fatalf("set status %s: %v", tc.status, err)
		}
		if got := ingestor.defaultCancelCheck(context.Background(), taskID); got != tc.want {
			t.Fatalf("defaultCancelCheck(%s) = %v, want %v", tc.status, got, tc.want)
		}
	}

	if ingestor.defaultCancelCheck(context.Background(), "missing-task") {
		t.Fatal("defaultCancelCheck(missing) = true, want false")
	}
}
