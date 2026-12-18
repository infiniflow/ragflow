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

package doctype

import (
	"context"
	"testing"
)

// BenchmarkInferenceGateAcquireRelease guards the hot-path cost of the
// process-wide gate. Every inference call (DLA/TSR/OCR, in-process or remote)
// acquires and releases one slot, so this must stay allocation-free and O(1).
// Capacity 16 matches a typical budget; the acquire path is uncontended here,
// measuring the steady-state enqueue/dequeue cost.
func BenchmarkInferenceGateAcquireRelease(b *testing.B) {
	restore := swapProcessInferenceLimiter(newInferenceLimiter(16))
	defer restore()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := AcquireInference(ctx); err != nil {
			b.Fatal(err)
		}
		ReleaseInference()
	}
}
