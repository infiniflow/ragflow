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

//go:build !ee

package dataset

import (
	"context"
	"strings"

	"ragflow/internal/entity"
	"ragflow/internal/permission"

	"gorm.io/gorm"
)

func deleteDatasetAvailabilityTxEE(context.Context, *gorm.DB, string) error { return nil }

func accessUserContext(ctx context.Context, accessUserID string) (context.Context, bool) {
	accessUserID = strings.TrimSpace(accessUserID)
	currentUserID := strings.TrimSpace(permission.UserIDFromContext(ctx))
	if accessUserID == "" || accessUserID == currentUserID || currentUserID == "" {
		return ctx, false
	}
	return permission.WithIdentity(ctx, accessUserID, permission.TenantIDFromContext(ctx)), true
}

func deleteDatasetChunkRuntimeTxEE(_ context.Context, _ *gorm.DB, _ string) error {
	return nil
}

func deleteDatasetMetadataStatesEE(_ context.Context, _ string) {}

func (d *DatasetService) datasetConfigBindingsEE(_ context.Context, _ *gorm.DB, _ *entity.Knowledgebase) ([]entity.JSONMap, error) {
	return nil, nil
}

func (d *DatasetService) seedDatasetBaselineVersionTxEE(_ context.Context, _ *gorm.DB, _ *entity.Knowledgebase, _ string) error {
	return nil
}

func (d *DatasetService) recordDatasetConfigVersionTxEE(_ context.Context, _ *gorm.DB, _, _ *entity.Knowledgebase, _ []entity.JSONMap, _, _ string, _ int64, _ entity.JSONMap) (int64, error) {
	return 0, nil
}

func (d *DatasetService) deleteDatasetVersionsTxEE(_ context.Context, _ *gorm.DB, _ string) error {
	return nil
}

// datasetEngineIntentsEnabled is false here: this build keeps no dataset-level
// debt table. A derived write is still mirrored best effort, exactly as before;
// what this build does not carry is the record a later sweep would repair from.
const datasetEngineIntentsEnabled = false

// beginPagerankIntent records nothing: no debt table exists in this build.
func beginPagerankIntent(_ context.Context, _ *gorm.DB, _, _ string, _ int64) error { return nil }

// recordPagerankIntent retires nothing: no debt was opened.
func recordPagerankIntent(_ context.Context, _ string) {}

// pagerankIntentPending is always false: this build opens no debt.
func pagerankIntentPending(_ context.Context, _ *gorm.DB, _ string) bool { return false }

// MarkPagerankNeedsResync records nothing: there is no table to record it in.
func (d *DatasetService) MarkPagerankNeedsResync(_ context.Context, _ string) error { return nil }

// sweepDatasetEngineIntents repairs nothing: this build keeps no debt table, so
// a request that would repair one has nothing to read.
func sweepDatasetEngineIntents(_ context.Context, _ *DatasetService, _ string, _ int64, _ int) (int, error) {
	return 0, nil
}

// SweepDatasetEngineIntentsOnce is a no-op in the community edition.
func SweepDatasetEngineIntentsOnce(_ context.Context) {}
