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

package infinity

import "testing"

// The chunk edit path writes pipeline-only fields into the update dict.
// Infinity's default table has summary_with_weight but no summary column, so
// summary must be stripped at the engine write boundary (like ingestion does)
// or an edit with summary extraction enabled fails on an unknown column.
func TestChunkUpdateDeleteFieldsIncludesSummary(t *testing.T) {
	found := false
	for _, key := range chunkUpdateDeleteFields {
		if key == "summary" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("chunkUpdateDeleteFields = %v, want it to contain \"summary\"", chunkUpdateDeleteFields)
	}
}
