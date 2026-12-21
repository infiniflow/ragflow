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

package core

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"ragflow/internal/harness/core/schema"
)

func TestForkRunCtxSharedValuesConcurrentAccess(t *testing.T) {
	parent := setRunCtx(t.Context(), &runContext{Session: newRunSession()})
	const workers = 8
	const writes = 500
	contexts := make([]context.Context, workers)
	for i := range contexts {
		contexts[i] = forkRunCtx(parent)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	for worker, ctx := range contexts {
		wg.Add(1)
		go func(worker int, ctx context.Context) {
			defer wg.Done()
			<-start
			for i := 0; i < writes; i++ {
				if err := SetRunLocalValue(ctx, "shared", fmt.Sprintf("%d-%d", worker, i)); err != nil {
					t.Errorf("SetRunLocalValue: %v", err)
					return
				}
				if _, _, err := GetRunLocalValue(ctx, "shared"); err != nil {
					t.Errorf("GetRunLocalValue: %v", err)
					return
				}
				_ = resolveTemplate("{shared}", ctx)
				setOutputToSession(ctx, &schema.Message{Content: fmt.Sprintf("%d-%d", worker, i)}, "output")
				if i%2 == 0 {
					if err := DeleteRunLocalValue(ctx, "shared"); err != nil {
						t.Errorf("DeleteRunLocalValue: %v", err)
						return
					}
				}
			}
		}(worker, ctx)
	}
	close(start)
	wg.Wait()

	if _, ok, err := GetRunLocalValue(parent, "output"); err != nil || !ok {
		t.Fatalf("shared output value missing: ok=%v err=%v", ok, err)
	}
}
