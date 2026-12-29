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

package storage

import (
	"context"
	"errors"
	"sync"
	"time"
)

const removeManyConcurrency = 16

type batchRemover interface {
	removeMany(ctx context.Context, bucket string, keys []string) error
}

// RemoveMany deletes all non-empty keys in bucket, deduplicating inputs first.
// Backends that offer native multi-object deletion (such as S3 and MinIO)
// delete in batches; all other backends fall back to bounded concurrent Remove
// calls. Missing objects are treated as already deleted by Storage.Remove.
func RemoveMany(ctx context.Context, impl Storage, bucket string, keys []string) error {
	if impl == nil || len(keys) == 0 {
		return nil
	}
	unique := make([]string, 0, len(keys))
	seen := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, key)
	}
	if len(unique) == 0 {
		return nil
	}
	if len(unique) == 1 {
		return impl.Remove(ctx, bucket, unique[0])
	}
	if remover, ok := impl.(batchRemover); ok {
		return remover.removeMany(ctx, bucket, unique)
	}
	return removeManyConcurrent(ctx, impl, bucket, unique)
}

func removeManyConcurrent(ctx context.Context, impl Storage, bucket string, keys []string) error {
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	workers := min(removeManyConcurrency, len(keys))
	ch := make(chan string, workers)
	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	recordErr := func(err error) {
		errOnce.Do(func() {
			firstErr = err
			cancel()
		})
	}

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for key := range ch {
				if workCtx.Err() != nil {
					return
				}
				if err := impl.Remove(workCtx, bucket, key); err != nil {
					recordErr(err)
					return
				}
			}
		}()
	}

enqueue:
	for _, key := range keys {
		select {
		case <-workCtx.Done():
			break enqueue
		case ch <- key:
		}
	}
	close(ch)
	wg.Wait()

	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

// RemoveBlob deletes the object a write already detached from its row, retrying
// on a context that survives the originating request.
//
// It deliberately does NOT use the request context: a cancelled request must not
// leak the blob it already wrote, nor orphan a blob whose row was deleted. The
// retries are bounded by a timeout so a wedged storage SDK cannot block the
// caller forever, and a cancellation of the cleanup context itself is terminal
// rather than retried.
func RemoveBlob(ctx context.Context, impl Storage, bucket, object string) error {
	newCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := impl.Remove(newCtx, bucket, object); err != nil {
			lastErr = err
			// Treat cancellation of the *new* cleanup ctx as terminal.
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				break
			}
			time.Sleep(time.Duration(attempt+1) * 100 * time.Millisecond)
			continue
		}
		return nil
	}
	return lastErr
}

// RemoveLogicalBucket removes the bucket that holds one dataset's objects.
//
// A deployment can keep several logical buckets in a single physical bucket
// (OSS with OSS_BUCKET set). The backend refuses to remove one logical bucket
// there, because that would take the objects of every dataset sharing it. The
// refusal is an outcome rather than a failure to clean up: kept reports that
// the bucket stays, and err is nil. Any other error is returned unchanged.
func RemoveLogicalBucket(ctx context.Context, impl Storage, bucket string) (kept bool, err error) {
	if removeErr := impl.RemoveBucket(ctx, bucket); removeErr != nil {
		if errors.Is(removeErr, ErrSharedBucketRemoval) {
			return true, nil
		}
		return false, removeErr
	}
	return false, nil
}
