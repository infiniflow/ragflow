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

package pipeline

import (
	"context"
	"errors"

	"ragflow/internal/ingestion/chunkcache"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/mediacache"
)

// PurgeTaskState removes the run-scoped cache state for a task using the
// process-wide Kvrocks client. Model results and media use separate manifests.
func PurgeTaskState(ctx context.Context, taskID string) error {
	return purgeTaskStateWithBackend(ctx, chunkcache.Client(), taskID)
}

// purgeTaskStateWithBackend purges the chunk and media manifests on one
// backend. The task-id guard stays in both entry points so an empty id can
// never purge a shared or empty-keyed manifest.
func purgeTaskStateWithBackend(ctx context.Context, backend chunkcache.Store, taskID string) error {
	if taskID == "" {
		return errors.New("task state cleanup requires a task id")
	}
	return errors.Join(
		chunkcache.PurgeTask(ctx, backend, taskID),
		mediacache.PurgeTask(ctx, backend, taskID),
		component.PurgeParserCacheMedia(ctx, backend, taskID),
	)
}
