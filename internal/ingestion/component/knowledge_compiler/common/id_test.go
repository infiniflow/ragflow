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

package common

import "testing"

// TestStableRowID_NULCollision locks that distinct part sequences can never
// share an id even when a part contains a NUL byte (length-prefixed encoding).
func TestStableRowID_NULCollision(t *testing.T) {
	a := StableRowID("a\x00b")
	b := StableRowID("a", "b")
	if a == b {
		t.Fatalf("StableRowID collided for [\"a\\x00b\"] and [\"a\",\"b\"]: %s", a)
	}
	// Determinism: same inputs always yield the same id.
	if StableRowID("a", "b") != b {
		t.Fatal("StableRowID is not deterministic")
	}
	// Order matters.
	if StableRowID("a", "b") == StableRowID("b", "a") {
		t.Fatal("StableRowID ignored part ordering")
	}
}
