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
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/parser/tableutil"
	"ragflow/internal/utility"
)

func invokeDelimitedQA(t *testing.T, inputs map[string]any) []map[string]any {
	t.Helper()
	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := comp.Invoke(t.Context(), nil, inputs)
	if err != nil {
		t.Fatal(err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok {
		t.Fatalf("unexpected chunks type %T", out["chunks"])
	}
	return chunks
}

func TestDelimitedQAFirstRowIsData(t *testing.T) {
	for _, tc := range []struct{ name, data, first string }{
		{"qa.csv", "q1,a1\nq2,a2\n", "Question: q1\tAnswer: a1"},
		{"qa.TSV", "where, exactly?\tParis, France\nwhen, exactly?\tMay, 2026\n", "Question: where, exactly?\tAnswer: Paris, France"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.data)
			p, fileType, err := parser.GetParser(utility.GetFileType(tc.name), data)
			if err != nil {
				t.Fatal(err)
			}
			res := p.ParseWithResult(t.Context(), tc.name, data)
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			chunks := invokeDelimitedQA(t, map[string]any{
				"name":      tc.name,
				"file_type": string(fileType),
				"json":      res.JSON,
			})
			if len(chunks) != 2 || chunks[0]["text"] != tc.first {
				t.Fatalf("want both QA rows starting with %q, got %#v", tc.first, chunks)
			}
		})
	}
}

func TestCSVQAContinuationDoesNotHideTheDelimiter(t *testing.T) {
	for _, sep := range []string{",", ";", "\t", "|"} {
		input := strings.ReplaceAll("q1,a1\ncontinued\nq2,a2\nunanswered,\n", ",", sep)
		res := parser.NewCSVParser().ParseWithResult(t.Context(), "qa.csv", []byte(input))
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		chunks := invokeDelimitedQA(t, map[string]any{
			"name": "qa.csv", "file_type": "csv", "json": res.JSON,
		})
		if len(chunks) != 2 || chunks[0]["text"] != "Question: q1\tAnswer: a1\ncontinued" ||
			chunks[1]["text"] != "Question: q2\tAnswer: a2" {
			t.Errorf("delimiter %q: expected two pairs with a continuation on the first, got %#v", sep, chunks)
			continue
		}
		// The continuation contributes to the answer but still occupies a source row.
		top, ok := chunks[1]["top_int"].([]any)
		if !ok || len(top) != 1 || top[0] != float64(2) {
			t.Errorf("delimiter %q: second question top_int = %#v, want [2]", sep, chunks[1]["top_int"])
		}
	}
}

func TestCSVTypedRowsFoldMalformedRowIntoPreviousAnswer(t *testing.T) {
	chunks := invokeDelimitedQA(t, map[string]any{
		"name":          "qa.csv",
		"file_type":     "csv",
		"output_format": "json",
		"json": []map[string]any{spreadsheetSegmentItem("Sheet1",
			[]string{"q1", "a1"},
			[][]string{{"question", "", "extra"}}, 1, 2)},
	})
	if len(chunks) != 1 {
		t.Fatalf("malformed row created or removed a pair: %#v", chunks)
	}
	got, _ := chunks[0]["text"].(string)
	if !strings.Contains(got, "Answer: a1\nquestion,,extra") {
		t.Fatalf("malformed row was not folded into the previous answer: %q", got)
	}
}

func TestCSVJSONHTMLTableUsesStrictContinuationRules(t *testing.T) {
	chunks := invokeDelimitedQA(t, map[string]any{
		"name":          "qa.csv",
		"file_type":     "csv",
		"output_format": "json",
		"json": []map[string]any{
			tableItem(t, "<table><tr><td>q1</td><td>a1</td></tr>"+
				"<tr><td>q2</td><td>a2</td><td>trailing</td></tr></table>"),
		},
	})
	if len(chunks) != 1 {
		t.Fatalf("malformed HTML row created a QA pair: %#v", chunks)
	}
	got, _ := chunks[0]["text"].(string)
	if !strings.Contains(got, "Answer: a1\nq2,a2,trailing") {
		t.Fatalf("malformed HTML row was not folded into the previous answer: %q", got)
	}
}

func TestTSVQAContinuationKeepsTabs(t *testing.T) {
	rows := []map[string]any{spreadsheetSegmentItem("Sheet1", []string{"q1", "a1"}, [][]string{{"x", "", "z"}}, 1, 2)}
	htmlTable := []map[string]any{tableItem(t, "<table><tr><td>q1</td><td>a1</td></tr><tr><td>x</td><td></td><td>z</td></tr></table>")}
	earlierRows := []map[string]any{tableItem(t, "<table><tr><td>old question</td><td>old answer</td></tr></table>")}
	for _, tc := range []struct {
		name, fileType    string
		chunks, jsonItems []map[string]any
	}{
		{"qa.tsv", "", nil, rows},
		{"qa.TSV", "csv", rows, earlierRows},
		{"qa", "tsv", htmlTable, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chunks := invokeDelimitedQA(t, map[string]any{
				"name": tc.name, "file_type": tc.fileType, "chunks": tc.chunks, "json": tc.jsonItems,
			})
			if len(chunks) != 1 || chunks[0]["text"] != "Question: q1\tAnswer: a1\nx\t\tz" {
				t.Fatalf("TSV continuation produced %#v", chunks)
			}
		})
	}
}

func TestTSVQAUsesSourceRowWidth(t *testing.T) {
	const data = "q1\ta1\tnote\n\t\t\nq2\ta2\npart\tanswer\t\nend\nq3\ta3\n"
	res := parser.NewCSVParser().ParseWithResult(t.Context(), "qa.tsv", []byte(data))
	if res.Err != nil || len(res.JSON) != 1 {
		t.Fatalf("parse result = %+v", res)
	}
	table := res.JSON[0].(parser.TableItem)
	html := tableutil.RenderTableHTML(table.Table)
	if !strings.Contains(html, "<tr><td>q2</td><td>a2</td><td></td></tr>") {
		t.Fatalf("short row lost its display padding: %s", html)
	}
	chunks := invokeDelimitedQA(t, map[string]any{
		"name": "qa.tsv", "file_type": "csv", "chunks": res.JSON,
	})
	if len(chunks) != 2 || chunks[0]["text"] != "Question: q2\tAnswer: a2\npart\tanswer\t\nend" ||
		chunks[1]["text"] != "Question: q3\tAnswer: a3" {
		t.Fatalf("unexpected Q&A chunks: %#v", chunks)
	}
}
