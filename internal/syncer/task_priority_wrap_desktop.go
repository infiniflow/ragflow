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

//go:build desktop

package syncer

import "ragflow/internal/dao"

// runTaskWithBackgroundPriority records task-level progress lifecycle on
// desktop. Thread priority is lowered inside runBatchWithSyncPriority on the
// worker threads that actually hash/upsert files, not by pinning the long-lived
// coordinator goroutine.
func runTaskWithBackgroundPriority(taskContext dao.SyncTaskContext, fn func() (TaskOutcome, error)) (TaskOutcome, error) {
	localProgressTaskStart(taskContext)
	out, runErr := fn()
	localProgressRunEnd(taskContext, runErr)
	return out, runErr
}

func runBatchWithSyncPriority(source string, fn func()) {
	if source == "filesystem" {
		withBackgroundThreadPriority(fn)
		return
	}
	fn()
}
