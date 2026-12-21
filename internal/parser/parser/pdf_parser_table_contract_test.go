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
	"strings"
	"testing"

	"ragflow/internal/entity"
)

// cellTextsContain reports whether any cell of the structured table contains sub.
func cellTextsContain(td *entity.TableData, sub string) bool {
	for _, row := range td.CellTexts() {
		for _, cell := range row {
			if strings.Contains(cell, sub) {
				return true
			}
		}
	}
	return false
}

// Consumers of doc_type_kwd "table" parse the item text as <table> markup
// (the QA chunker reads its <tr> rows), so a table item that carries other
// text loses its rows downstream. The structured TableData contract must also
// be present on every table item so the chunker no longer re-parses HTML.
func TestPDFRemoteParsers_TableItemsCarryTableMarkup(t *testing.T) {
	cells := []any{
		map[string]any{"row": 0, "content": "What is RAGFlow?"},
		map[string]any{"row": 0, "content": "A RAG engine."},
		map[string]any{"row": 1, "content": "Is it open source?"},
		map[string]any{"row": 1, "content": "Yes."},
	}
	rows := map[string]any{"rows": []any{
		[]any{"What is RAGFlow?", "A RAG engine."},
		[]any{"Is it open source?", "Yes."},
	}}
	const tableHTML = "<table><tr><td>What is RAGFlow?</td><td>A RAG engine.</td></tr></table>"
	const pipeText = "What is RAGFlow? | A RAG engine."
	blankCells := []any{
		map[string]any{"row": 0, "content": ""},
		map[string]any{"row": 0, "content": " "},
	}
	blankRows := map[string]any{"rows": []any{[]any{"", " "}}}
	const markdownTable = "| What is RAGFlow? | A RAG engine. |\n| --- | --- |\n| Is it open source? | Yes. |"

	cases := []struct {
		name        string
		produce     func() []map[string]any
		wantDocType string
	}{
		{"opendataloader html", func() []map[string]any {
			items, _ := openDataLoaderItemsWithGeometry(map[string]any{"type": "table", "html": tableHTML}, nil)
			return items
		}, "table"},
		{"opendataloader content only", func() []map[string]any {
			items, _ := openDataLoaderItemsWithGeometry(map[string]any{"type": "table", "content": pipeText}, nil)
			return items
		}, "text"},
		{"opendataloader cells only", func() []map[string]any {
			items, _ := openDataLoaderItemsWithGeometry(map[string]any{"type": "table", "cells": cells}, nil)
			return items
		}, "table"},
		{"opendataloader blank cells keep content", func() []map[string]any {
			items, _ := openDataLoaderItemsWithGeometry(map[string]any{"type": "table", "content": pipeText, "cells": blankCells}, nil)
			return items
		}, "text"},
		{"tcadp html content", func() []map[string]any {
			return tcadpAnyToItems(map[string]any{"type": "table", "content": tableHTML})
		}, "table"},
		{"tcadp content only", func() []map[string]any {
			return tcadpAnyToItems(map[string]any{"type": "table", "content": pipeText})
		}, "text"},
		{"tcadp table_data rows only", func() []map[string]any {
			return tcadpAnyToItems(map[string]any{"type": "table", "table_data": rows})
		}, "table"},
		{"tcadp blank rows keep content", func() []map[string]any {
			return tcadpAnyToItems(map[string]any{"type": "table", "content": pipeText, "table_data": blankRows})
		}, "text"},
		{"somark html", func() []map[string]any {
			block, _, _ := soMarkBlock(t.Context(), map[string]any{"type": "table", "content": tableHTML}, false, &htmlWalkState{budget: newMediaBudgetForTest()})
			return block.Items
		}, "table"},
		{"somark markdown", func() []map[string]any {
			block, _, _ := soMarkBlock(t.Context(), map[string]any{"type": "table", "content": markdownTable}, false, &htmlWalkState{budget: newMediaBudgetForTest()})
			return block.Items
		}, "table"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := tc.produce()
			if len(items) != 1 || items[0] == nil {
				t.Fatalf("items = %v, want one item", items)
			}
			item := items[0]
			docType, _ := item["doc_type_kwd"].(string)
			text, _ := item["text"].(string)
			if docType == "table" && text != "" {
				t.Fatalf("doc_type_kwd table must not carry legacy HTML text %q", text)
			}
			if docType != tc.wantDocType {
				t.Fatalf("doc_type_kwd = %q, want %q (text %q)", docType, tc.wantDocType, text)
			}
			if docType == "table" {
				td, ok := item["table"].(*entity.TableData)
				if !ok || td == nil {
					t.Fatalf("doc_type_kwd table item missing structured *entity.TableData: %#v", item)
				}
				if len(td.CellTexts()) == 0 {
					t.Fatalf("structured table has no rows: %#v", td)
				}
				if !cellTextsContain(td, "What is RAGFlow?") {
					t.Fatalf("structured table missing cell text %q: %#v", "What is RAGFlow?", td)
				}
			}
		})
	}
}
