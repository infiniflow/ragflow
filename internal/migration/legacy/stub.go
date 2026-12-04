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

package legacy

import (
	"context"
	"gorm.io/gorm"
)

func mysqlColumnPolicyEE(table, column string) (kind, defaultValue string) { return "", "" }

// permissionDataModelsEE returns no additional entities in the community
// edition.
func permissionDataModelsEE() []interface{} { return nil }

// billingDataModelsEE returns no billing tables in the community edition.
func billingDataModelsEE() []interface{} { return nil }

// chunkVersionDataModelsEE returns no chunk history table in the community
// edition.
func chunkVersionDataModelsEE() []interface{} { return nil }

// datasetVersionDataModelsEE returns no dataset history table in the community
// edition.
func datasetVersionDataModelsEE() []interface{} { return nil }

// migrateBillingSchemaEE is a no-op in the community edition.
func migrateBillingSchemaEE(ctx context.Context, db *gorm.DB) error { return nil }

// migratePermissionDataEE is a no-op in the community edition.
func migratePermissionDataEE(ctx context.Context, db *gorm.DB) error { return nil }

// fileCommitDataModelsEE returns no models in the community edition: the
// workspace commit tables back wiki page history, which is enterprise-only.
func fileCommitDataModelsEE() []interface{} {
	return nil
}
