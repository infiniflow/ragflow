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

package document

import (
	"context"

	"ragflow/internal/dao"
)

// HasActiveIngestionTasks reports whether the dataset has ingestion tasks
// in a non-terminal state (CREATED/SCHEDULED/RUNNING/STOPPING).
// It powers the list response's has_active_tasks field so pagination-
// scoped polling does not stall when active docs are off the current page.
func (s *DocumentService) HasActiveIngestionTasks(ctx context.Context, datasetID string) (bool, error) {
	count, err := s.ingestionTaskDAO.CountActiveByDatasetID(ctx, dao.DB, datasetID)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}
