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
	"slices"
	"sync"
)

// A status switch must check the task before writing to the document store.
// Keep new runs out until the switch commits or compensates. Use a separate
// lock from the projection lock: repairing a pending projection takes that
// lock itself. No SQL transaction is kept open while the store is busy.
var documentIngestionLocks sync.Map // document ID -> chan struct{}

// LockDocumentIngestion coordinates status switches with admission of a new
// parse in this server. Different documents can proceed independently.
func LockDocumentIngestion(ctx context.Context, ids ...string) (func(), error) {
	// Acquire overlapping batches in the same order. Never wait on our own ID.
	ordered := slices.Clone(ids)
	slices.Sort(ordered)
	ordered = slices.Compact(ordered)
	done := make(chan struct{})
	held := 0
	unlock := func() {
		for _, id := range ordered[:held] {
			documentIngestionLocks.Delete(id)
		}
		close(done)
	}
	for _, id := range ordered {
		for {
			if err := ctx.Err(); err != nil {
				unlock()
				return nil, err
			}
			owner, busy := documentIngestionLocks.LoadOrStore(id, done)
			if !busy {
				held++
				break
			}
			select {
			case <-owner.(chan struct{}):
			case <-ctx.Done():
				unlock()
				return nil, ctx.Err()
			}
		}
	}
	return unlock, nil
}
