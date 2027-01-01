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

package tokenizertest

import (
	"testing"

	"ragflow/internal/tokenizer"
)

func TestInitClosesOnlyThePoolItCreated(t *testing.T) {
	t.Run("owner", func(t *testing.T) {
		Init(t)
		if !tokenizer.IsInitialized() {
			t.Fatal("pool was not initialized")
		}
		t.Run("reuse", func(t *testing.T) {
			Init(t)
		})
		if !tokenizer.IsInitialized() {
			t.Fatal("nested test closed its parent's pool")
		}
	})
	if tokenizer.IsInitialized() {
		t.Fatal("pool still open after owner cleanup")
	}
}
