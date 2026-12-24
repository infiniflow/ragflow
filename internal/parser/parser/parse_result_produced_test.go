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

package parser

import (
	"errors"
	"testing"
)

// TestParseResultProduced pins the success/failure boundary that replaced the
// old produced != "" check. A result is "produced" only when it carries a
// structured payload (JSON items or enriched File metadata) and has no error.
func TestParseResultProduced(t *testing.T) {
	someErr := errors.New("boom")

	// Error set => never produced, even when a payload is present.
	if (ParseResult{Err: someErr}).Produced() {
		t.Error("result with Err must not be Produced")
	}
	if (ParseResult{Err: someErr, JSON: []DocItem{NewTextJSONItem("x")}}).Produced() {
		t.Error("result with Err and JSON must not be Produced")
	}

	// Success with JSON items.
	if !(ParseResult{JSON: []DocItem{NewTextJSONItem("x")}}).Produced() {
		t.Error("success with JSON must be Produced")
	}

	// Success with enriched File but no JSON (e.g. emptyPDFResult / metadata-only).
	if !(ParseResult{File: map[string]any{"name": "x"}}).Produced() {
		t.Error("success with File must be Produced")
	}

	// Success with neither JSON nor File => raw-text fallback path.
	if (ParseResult{}).Produced() {
		t.Error("empty success must not be Produced (raw fallback expected)")
	}
}
