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

package chunker

import (
	"testing"

	"ragflow/internal/ingestion/component/schema"
)

// TestQAStripPrefixIgnoresLeadingWhitespace pins rmPrefix parity: the reference
// strips the cell before removing the Q/A label, so leading whitespace must not
// leave the label in the chunk text (which would duplicate the prefix the
// chunker adds itself).
func TestQAStripPrefixIgnoresLeadingWhitespace(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Q: foo", "foo"},
		{" Q: foo", "foo"},
		{"\t Question: foo", "foo"},
		{"  A: bar", "bar"},
		{" 回答： 检索增强生成。", "检索增强生成。"},
		{" 问题： 什么是RAG？", "什么是RAG？"},
		{"plain", "plain"},
		{"Q:: answer", "answer"},
	}
	for _, tc := range cases {
		if got := rmQAPrefix(tc.in); got != tc.want {
			t.Errorf("rmQAPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestQATableCellKeepsNoDuplicatedLabel drives the table/JSON path end to end:
// cells that carry the label after a leading space must come out as one
// "问题：…\t回答：…" pair, not "问题：问题：…".
func TestQATableCellKeepsNoDuplicatedLabel(t *testing.T) {
	comp, err := NewQAChunker(map[string]any{"lang": "chinese"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := comp.Invoke(t.Context(), nil, map[string]any{
		"name":          "qa.xlsx",
		"file_type":     "xlsx",
		"output_format": "json",
		"json": []map[string]any{spreadsheetSegmentItem("Sheet1",
			[]string{"q", "a"},
			[][]string{{" 问题： 什么是RAG？", " 回答： 检索增强生成。"}}, 1, 1)},
	})
	if err != nil {
		t.Fatal(err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	var got string
	for _, c := range chunks {
		text, _ := c["text"].(string)
		if text == "问题：什么是RAG？\t回答：检索增强生成。" {
			got = text
		}
	}
	if got == "" {
		var texts []string
		for _, c := range chunks {
			text, _ := c["text"].(string)
			texts = append(texts, text)
		}
		t.Fatalf("chunks = %q, want one pair without a duplicated label", texts)
	}
}

// TestQAPrefixFollowsDatasetLanguage: with no lang on the component, the
// dataset language passed in inputs picks the prefixes, as in the Python qa.chunk.
func TestQAPrefixFollowsDatasetLanguage(t *testing.T) {
	cases := []struct{ lang, want string }{
		{"English", "Question: What is RAG?\tAnswer: Retrieval."},
		{"Chinese", "问题：What is RAG?\t回答：Retrieval."},
		{"", "问题：What is RAG?\t回答：Retrieval."},
	}
	for _, tc := range cases {
		comp, err := NewQAChunker(map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		out, err := comp.Invoke(t.Context(), nil, map[string]any{
			"name":          "qa.xlsx",
			"file_type":     "xlsx",
			"output_format": "json",
			"lang":          tc.lang,
			"json": []map[string]any{spreadsheetSegmentItem("Sheet1",
				[]string{"q", "a"},
				[][]string{{"What is RAG?", "Retrieval."}}, 1, 1)},
		})
		if err != nil {
			t.Fatal(err)
		}
		chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
		if got, _ := chunks[len(chunks)-1]["text"].(string); got != tc.want {
			t.Errorf("lang %q: text = %q, want %q", tc.lang, got, tc.want)
		}
	}
}

// TestQAStripPrefixKeepsLeadingWords pins that an English label is only a label
// when a colon or tab follows it. Ordinary text that merely starts with the same
// word ("A dog ...", "User accounts ...", "Answer is ...") is content, and
// stripping it rewrote the indexed question or answer.
func TestQAStripPrefixKeepsLeadingWords(t *testing.T) {
	cases := []struct{ in, want string }{
		{"A dog is a mammal.", "A dog is a mammal."},
		{"A RAG engine.", "A RAG engine."},
		{"a tale of two cities", "a tale of two cities"},
		{"Answer is 42.", "Answer is 42."},
		{"User accounts need admin rights.", "User accounts need admin rights."},
		{"Assistant managers approve refunds.", "Assistant managers approve refunds."},
		{"Q factor of a resonator", "Q factor of a resonator"},
		{"Question marks end questions.", "Question marks end questions."},
		// Real labels still go, with the separator in any of its forms.
		{"A: a dog", "a dog"},
		{"A : a dog", "a dog"},
		{"Answer:\tforty-two", "forty-two"},
		{"Q\tWhat is RAG?", "What is RAG?"},
		{"user: hi", "hi"},
		{"Question：什么是RAG？", "什么是RAG？"},
		// Chinese labels keep the space separator they always accepted.
		{"问题 什么是RAG？", "什么是RAG？"},
	}
	for _, tc := range cases {
		if got := rmQAPrefix(tc.in); got != tc.want {
			t.Errorf("rmQAPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
