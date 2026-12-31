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

package testsupport

import "gorm.io/gorm"

// DatasetPermissionQueryCount is the dataset query budget for community
// authorization, which loads the resource facts in one batch.
func DatasetPermissionQueryCount(_ int) int {
	return 1
}

// DatasetDeletionLockQueryCount is zero because the community cleanup stub
// does not lock each dataset row before deletion.
func DatasetDeletionLockQueryCount(_ int) int {
	return 0
}

// PrepareEnterprisePermissionFixture is a no-op: the fixtures used by
// permission-aware tests need no role or tenant-membership rows.
func PrepareEnterprisePermissionFixture(_ *gorm.DB, _ string, _ ...string) error {
	return nil
}

// GrantTestResourcePermission is a no-op in the community build, where the
// enterprise permission table does not exist.
func GrantTestResourcePermission(_ *gorm.DB, _, _, _, _ string, _ ...string) error {
	return nil
}
