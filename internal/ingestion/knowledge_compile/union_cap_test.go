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

package knowledge_compile

import "testing"

// TestUnionCapEmptyIsNonNil pins the pre-refactor contract: the union of two
// empty id lists produced a non-nil empty slice, not nil. Callers may marshal
// this into a JSON field where nil and [] differ.
func TestUnionCapEmptyIsNonNil(t *testing.T) {
	got := unionCap(nil, nil)
	if got == nil {
		t.Fatal("unionCap(nil, nil) returned nil, want non-nil empty slice")
	}
	if len(got) != 0 {
		t.Fatalf("unionCap(nil, nil) = %v, want empty", got)
	}
}
