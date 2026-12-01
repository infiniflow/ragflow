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

package retrievalaccount

import (
	"reflect"
	"testing"
)

func TestDocNameStem(t *testing.T) {
	cases := []struct{ name, want string }{
		{"75314", "75314"},
		{"a/b/75314.md", "75314"},
		{"/abs/path/doc.md", "doc"},
		{"report.MD", "report.MD"}, // only the exact .md suffix is trimmed
		{"", ""},
	}
	for _, tc := range cases {
		if got := DocNameStem(tc.name); got != tc.want {
			t.Errorf("DocNameStem(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCountChunkElements(t *testing.T) {
	const twoChunks = `<chunks>` +
		`<chunk chunk_id="c1" doc_name="a.md">text</chunk>` +
		`<chunk chunk_id="c2" doc_name="b.md">text</chunk>` +
		`</chunks>`
	cases := []struct {
		name string
		out  string
		want int
	}{
		{"empty", "", 0},
		{"wrapper only is not a chunk", `<chunks></chunks>`, 0},
		{"two chunks", twoChunks, 2},
		{"self closing chunk", `<chunk chunk_id="c1"/>`, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CountChunkElements(tc.out); got != tc.want {
				t.Errorf("CountChunkElements = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRecordedDocIDs(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want []string
	}{
		{"empty", "", nil},
		{"stems are basename without .md", `<chunk doc_name="a/b/one.md"/><chunk doc_name="two"/>`, []string{"one", "two"}},
		{"not deduplicated", `<chunk doc_name="x.md"/><chunk doc_name="x.md"/>`, []string{"x", "x"}},
		{"empty doc_name skipped", `<chunk doc_name=""/>`, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RecordedDocIDs(tc.out)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("RecordedDocIDs = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestRecordedChunkIDs(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want []string
	}{
		{"empty", "", nil},
		{"match order preserved, trimmed", `<chunk chunk_id=" c1 " doc_name="a.md"/><chunk chunk_id="c2"/>`, []string{"c1", "c2"}},
		{"not deduplicated", `<chunk chunk_id="c1"/><chunk chunk_id="c1"/>`, []string{"c1", "c1"}},
		{"empty id skipped", `<chunk chunk_id=""/>`, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RecordedChunkIDs(tc.out)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("RecordedChunkIDs = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestAccountToolOutput(t *testing.T) {
	const full = `<chunks>` +
		`<chunk chunk_id="c1" doc_name="a/one.md">content</chunk>` +
		`<chunk chunk_id="c2" doc_name="two.md">content</chunk>` +
		`</chunks>`
	const snippet = `<chunks>` +
		`<chunk chunk_id="c3" doc_name="a/one.md"><match_snippet>window</match_snippet></chunk>` +
		`</chunks>`

	cases := []struct {
		name string
		tool string
		out  string
		want ToolAccounting
	}{
		{"empty tool", "", full, ToolAccounting{}},
		{"empty output", "search_chunks", "", ToolAccounting{}},
		{"web search accounts for nothing", "web_search", full, ToolAccounting{}},
		{
			"full content tool retrieves and deep-reads",
			"search_chunks", full,
			ToolAccounting{
				RetrievedDocs: []string{"one", "two"},
				ServedDocs:    []string{"one", "two"},
				DeepChunks:    2,
				DeepChunkIDs:  []string{"c1", "c2"},
				ShallowChunks: 0,
			},
		},
		{
			"locator serves and shallow-reads but never retrieves",
			"grep_chunks", snippet,
			ToolAccounting{
				ServedDocs:      []string{"one"},
				ShallowChunks:   1,
				ShallowChunkIDs: []string{"c3"},
			},
		},
		{
			"bm25 locator is shallow too",
			"search_bm25_chunks", snippet,
			ToolAccounting{
				ServedDocs:      []string{"one"},
				ShallowChunks:   1,
				ShallowChunkIDs: []string{"c3"},
			},
		},
		{
			"semantic search is full content",
			"search_semantic_chunks", snippet,
			ToolAccounting{
				RetrievedDocs: []string{"one"},
				ServedDocs:    []string{"one"},
				DeepChunks:    1,
				DeepChunkIDs:  []string{"c3"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AccountToolOutput(tc.tool, tc.out)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("AccountToolOutput = %#v, want %#v", got, tc.want)
			}
		})
	}
}
