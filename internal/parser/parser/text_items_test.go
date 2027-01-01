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

import "testing"

// itemTexts returns the text of every item and checks that each is a text item.
func itemTexts(t *testing.T, res ParseResult) []string {
	t.Helper()
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	texts := make([]string, 0, len(res.JSON))
	for i, item := range ItemsToMaps(res.JSON) {
		if got, _ := item[DocTypeKey].(string); got != DocTypeText {
			t.Errorf("item %d doc_type_kwd = %q, want %q", i, got, DocTypeText)
		}
		text, _ := item["text"].(string)
		texts = append(texts, text)
	}
	return texts
}

func assertItemTexts(t *testing.T, res ParseResult, want ...string) {
	t.Helper()
	got := itemTexts(t, res)
	if len(got) != len(want) {
		t.Fatalf("got %d items %q, want %q", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("item %d = %q, want %q", i, got[i], want[i])
		}
	}
}
