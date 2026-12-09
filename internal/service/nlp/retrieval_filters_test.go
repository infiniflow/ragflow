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

package nlp

import "testing"

// TestGetFiltersOmitsDocIDWhenDocIDsEmpty pins the contract the whole-dataset
// elision depends on: dropping DocIDs must remove the doc_id term entirely and
// leave the kb_id scope in place. If a future change made an empty DocIDs emit
// a term anyway, the elision would silently widen or break the query.
func TestGetFiltersOmitsDocIDWhenDocIDsEmpty(t *testing.T) {
	req := &RetrievalSearchRequest{KbIDs: []string{"kb-1"}}

	filters := req.GetFilters()

	if _, ok := filters["doc_id"]; ok {
		t.Fatalf("doc_id must be absent when DocIDs is empty: %#v", filters)
	}
	if got, ok := filters["kb_id"]; !ok {
		t.Fatalf("kb_id scope missing: %#v", filters)
	} else if kbIDs, _ := got.([]string); len(kbIDs) != 1 || kbIDs[0] != "kb-1" {
		t.Fatalf("kb_id = %#v, want []string{\"kb-1\"}", got)
	}
}

// TestGetFiltersKeepsDocIDForPartialScope keeps the per-document restriction in
// place: a partial grant must still reach the engine as a doc_id term.
func TestGetFiltersKeepsDocIDForPartialScope(t *testing.T) {
	req := &RetrievalSearchRequest{
		KbIDs:  []string{"kb-1"},
		DocIDs: []string{"doc-1", "doc-2"},
	}

	filters := req.GetFilters()

	got, ok := filters["doc_id"]
	if !ok {
		t.Fatalf("doc_id must be present for a partial scope: %#v", filters)
	}
	docIDs, _ := got.([]string)
	if len(docIDs) != 2 || docIDs[0] != "doc-1" || docIDs[1] != "doc-2" {
		t.Fatalf("doc_id = %#v, want the readable subset", got)
	}
}
