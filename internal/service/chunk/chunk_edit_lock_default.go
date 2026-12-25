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

//go:build !desktop

package chunk

import (
	"context"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/engine/kvrocks"
)

// lockChunkEmbeddingInputs extends the process lock to API replicas.
// The handler bounds each edit, including model calls. Keep the lease
// through that deadline and allow time for cleanup on cancellation.
func lockChunkEmbeddingInputs(ctx context.Context, id string) (func(), error) {
	kv := kvrocks.Get()
	if kv == nil {
		return func() {}, nil
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(30 * time.Minute)
	}
	expires := deadline.Add(time.Minute)
	key, owner := "chunk-edit:"+id, common.GenerateUUID()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !time.Now().Before(deadline) {
			return nil, context.DeadlineExceeded
		}
		acquired, err := tryChunkEmbeddingLock(ctx, kv, key, owner, expires)
		if err != nil {
			return nil, err
		}
		if acquired {
			return func() { releaseChunkEmbeddingLock(kv, key, owner, expires) }, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// A lost SET NX reply can surface as an error or as contention when
// the client retries its own successful SET. Keep the reservation short.
// Only the matching owner can extend it and start the edit.
func tryChunkEmbeddingLock(ctx context.Context, kv *kvrocks.Client, key, owner string, expires time.Time) (bool, error) {
	const reservation = 3 * time.Second
	reservedUntil := time.Now().Add(reservation)
	if _, err := kv.SetNX(ctx, key, owner, reservation); err != nil {
		releaseChunkEmbeddingLock(kv, key, owner, reservedUntil)
		return false, err
	}
	held, err := kv.UpdateLease(ctx, key, owner, time.Until(expires))
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		// The extension may also have succeeded before its reply was lost.
		releaseChunkEmbeddingLock(kv, key, owner, expires)
		return false, err
	}
	return held, nil
}

// An edit can already be committed when the cache goes down. Retry failed
// commands without holding the caller or deleting a later owner's
// lease. A missing key or a different owner ends recovery.
func releaseChunkEmbeddingLock(kv *kvrocks.Client, key, owner string, expires time.Time) {
	release := func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, err := kv.DeleteIfEqual(ctx, key, owner)
		return err == nil
	}
	if release() {
		return
	}
	go func() {
		for delay := time.Second; time.Until(expires) > delay; delay = min(2*delay, 30*time.Second) {
			time.Sleep(delay)
			if release() {
				return
			}
		}
	}()
}
