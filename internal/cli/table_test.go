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

package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPrintTableSimpleByFormatTruncatesOversizedCells(t *testing.T) {
	longASCII := strings.Repeat("a", maxColWidth+44)
	longCJK := strings.Repeat("日", maxColWidth/2+22)
	data := []map[string]interface{}{
		{"name": longASCII, "description": "fits"},
		{"name": "short", "description": longCJK},
	}

	output, panicValue := capturePrintOut(t, func() {
		PrintTableSimpleByFormat(data, OutputFormatTable)
	})
	if panicValue != nil {
		t.Fatalf("PrintTableSimpleByFormat panicked: %v", panicValue)
	}
	if !utf8.ValidString(output) {
		t.Fatalf("output is not valid UTF-8: %q", output)
	}
	if !strings.Contains(output, "...") {
		t.Fatalf("output does not contain truncated cells with ellipsis:\n%s", output)
	}
	if strings.Contains(output, longASCII) {
		t.Fatalf("output contains the untruncated ASCII cell:\n%s", output)
	}
	if strings.Contains(output, longCJK) {
		t.Fatalf("output contains the untruncated CJK cell:\n%s", output)
	}

	lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	if len(lines) != 6 {
		t.Fatalf("expected 6 table lines, got %d:\n%s", len(lines), output)
	}
	separatorWidth := getStringWidth(lines[0])
	for i, line := range lines {
		if width := getStringWidth(line); width != separatorWidth {
			t.Fatalf("line %d display width = %d, want separator width %d:\n%s", i, width, separatorWidth, output)
		}
	}

	if !strings.Contains(lines[3], "fits") || !strings.Contains(lines[4], "short") {
		t.Fatalf("fitting cells were not printed unchanged:\n%s", output)
	}
}

func TestPrintTableSimpleByFormatKeepsURIAndPlainAndJSON(t *testing.T) {
	longURI := strings.Repeat("u", maxColWidth+20)
	longName := strings.Repeat("n", maxColWidth+20)
	data := []map[string]interface{}{{"uri": longURI, "name": longName}}

	bordered, panicValue := capturePrintOut(t, func() {
		PrintTableSimpleByFormat(data, OutputFormatTable)
	})
	if panicValue != nil {
		t.Fatalf("table output panicked: %v", panicValue)
	}
	if !strings.Contains(bordered, longURI) {
		t.Fatalf("URI column was truncated in bordered mode:\n%s", bordered)
	}
	if strings.Contains(bordered, longName) {
		t.Fatalf("non-URI column was not truncated in bordered mode:\n%s", bordered)
	}

	plain, panicValue := capturePrintOut(t, func() {
		PrintTableSimpleByFormat(data, OutputFormatPlain)
	})
	if panicValue != nil {
		t.Fatalf("plain output panicked: %v", panicValue)
	}
	if !strings.Contains(plain, longURI) {
		t.Fatalf("URI column was truncated in plain mode:\n%s", plain)
	}
	if strings.Contains(plain, longName) || !strings.Contains(plain, "...") {
		t.Fatalf("non-URI column was not truncated in plain mode:\n%s", plain)
	}

	jsonOutput, panicValue := capturePrintOut(t, func() {
		PrintTableSimpleByFormat(data, OutputFormatJSON)
	})
	if panicValue != nil {
		t.Fatalf("JSON output panicked: %v", panicValue)
	}
	var decoded []map[string]interface{}
	if err := json.Unmarshal([]byte(jsonOutput), &decoded); err != nil {
		t.Fatalf("JSON output is invalid: %v\n%s", err, jsonOutput)
	}
	if len(decoded) != 1 || decoded[0]["uri"] != longURI || decoded[0]["name"] != longName {
		t.Fatalf("JSON output altered cell values:\n%s", jsonOutput)
	}
}
