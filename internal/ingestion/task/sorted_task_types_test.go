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

package task

import "testing"

// TestSortedTaskTypesEmptyIsNonNil pins the pre-refactor contract: an empty
// input set produced a non-nil empty slice (make([]string, 0, 0)), not nil.
// This matters for callers that serialize the result: nil marshals to `null`
// while an empty slice marshals to `[]`.
func TestSortedTaskTypesEmptyIsNonNil(t *testing.T) {
	got := sortedTaskTypes(map[string]struct{}{})
	if got == nil {
		t.Fatal("sortedTaskTypes(empty) returned nil, want non-nil empty slice")
	}
	if len(got) != 0 {
		t.Fatalf("sortedTaskTypes(empty) = %v, want empty", got)
	}
}
