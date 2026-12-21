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

// TestModelCallTrackerRoundTrip is the RED test for the R2' ctx channel: a
// model-call tracker stamped onto ctx must be readable downstream, and its
// absence must yield nil (so the table assembler can no-op without a guard).
func TestModelCallTrackerRoundTrip(t *testing.T) {
	if got := ModelCallTrackerFrom(context.Background()); got != nil {
		t.Errorf("bare ctx tracker = %v, want nil", got)
	}
	var called string
	tracker := func(op string) func() {
		called = op
		return func() {}
	}
	ctx := WithModelCallTracker(context.Background(), tracker)
	got := ModelCallTrackerFrom(ctx)
	if got == nil {
		t.Fatal("ModelCallTrackerFrom returned nil after WithModelCallTracker")
	}
	finish := got("TSR")
	finish()
	if called != "TSR" {
		t.Errorf("tracker called with %q, want TSR", called)
	}
}
