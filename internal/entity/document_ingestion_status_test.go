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

package entity

import (
	"testing"

	"ragflow/internal/common"
)

// A restored document's status comes from what the restore put back; the parse
// marker distinguishes an empty parse from never parsed.
func TestIngestionStatusWithRestoredEmptyParse(t *testing.T) {
	restored := int64(3)
	doc := &Document{RestoredVersion: &restored, ChunkNum: 0}

	if got := doc.IngestionStatusWith(""); got != common.UNSTART {
		t.Fatalf("restored empty document without a parse marker = %q, want %q", got, common.UNSTART)
	}

	doc.RestoredFromParse = true
	if got := doc.IngestionStatusWith(""); got != common.COMPLETED {
		t.Fatalf("restored empty document with a parse marker = %q, want %q", got, common.COMPLETED)
	}

	// A live run still wins over the content marker.
	if got := doc.IngestionStatusWith(common.RUNNING); got != common.RUNNING {
		t.Fatalf("restored empty document with a live run = %q, want %q", got, common.RUNNING)
	}
}
