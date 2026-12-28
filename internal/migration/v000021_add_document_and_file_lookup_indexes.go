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

package migration

import (
	"context"

	"ragflow/internal/dao"

	"gorm.io/gorm"
)

func init() {
	register("Add document lower-name and file tenant-name lookup indexes", addDocumentAndFileLookupIndexes)
}

// addDocumentAndFileLookupIndexes delivers the lookup indexes introduced for
// large datasets to already-versioned metadata stores (which skip the ID 0
// baseline). The composite file index is required; the functional document
// lower-name index is best-effort so older database servers that reject
// functional key parts degrade with a warning rather than failing upgrades.
func addDocumentAndFileLookupIndexes(ctx context.Context, db *gorm.DB) error {
	if err := dao.EnsureFileTenantNameIndex(ctx, db); err != nil {
		return err
	}
	dao.EnsureDocumentLowerNameIndex(ctx, db)
	return nil
}
