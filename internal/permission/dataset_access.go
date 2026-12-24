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

package permission

import (
	"context"

	"gorm.io/gorm"
)

// CheckDatasetAccess authorizes a dataset for an explicit caller.
//
// The policy reads the caller from the context, so the id is attached here; the
// active tenant is preserved as-is because CheckResource derives the effective
// tenant from the dataset itself.
func CheckDatasetAccess(ctx context.Context, db *gorm.DB, userID, datasetID string, operation Operation) error {
	ctx = WithIdentity(ctx, userID, TenantIDFromContext(ctx))
	return NewDatabaseChecker(db).CheckResource(ctx, ResourceRef{
		Kind: ResourceKindDataset,
		ID:   datasetID,
	}, operation)
}
