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
	"errors"
	"testing"
	"testing/synctest"
)

func TestLockDocumentIngestionCanceledBatchReleasesItsPrefix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release, err := LockDocumentIngestion(t.Context(), "b")
		if err != nil {
			t.Fatal(err)
		}
		defer release()

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			unlock, err := LockDocumentIngestion(ctx, "b", "a", "a")
			if unlock != nil {
				unlock()
			}
			done <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled batch: %v", err)
		}
		// Both the canceled prefix and the duplicate must be safe to acquire.
		releaseA, err := LockDocumentIngestion(t.Context(), "a", "a")
		if err != nil {
			t.Fatal(err)
		}
		releaseA()
	})
}
