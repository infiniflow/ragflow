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
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPrintTableSimpleByFormatTruncatesOversizedCells(t *testing.T) {
	long := strings.Repeat("a", 300)
	exact := strings.Repeat("界", maxColWidth/2)
	for _, tc := range []struct {
		column, value, want string
	}{
		{"description", long, strings.Repeat("a", maxColWidth-3) + "..."},
		{"name", exact + "界", strings.Repeat("界", (maxColWidth-3)/2) + "... "},
		{"title", exact, exact},
		{"uri", long, long},
		{"path", long, long},
		{"id", long, long},
	} {
		t.Run(tc.column, func(t *testing.T) {
			output, panicValue := capturePrintOut(t, func() {
				PrintTableSimpleByFormat([]map[string]interface{}{{tc.column: tc.value}}, OutputFormatTable)
			})
			if panicValue != nil {
				t.Fatal(panicValue)
			}
			lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
			if len(lines) != 5 || !utf8.ValidString(output) {
				t.Fatalf("invalid table: %q", output)
			}
			if getStringWidth(tc.want) <= maxColWidth {
				for i, line := range lines {
					if width := getStringWidth(line); width != getStringWidth(lines[0]) {
						t.Errorf("line %d width = %d, separator width = %d", i+1, width, getStringWidth(lines[0]))
					}
				}
			}
			if want := "| " + tc.want + " |"; lines[3] != want {
				t.Errorf("got %q, want %q", lines[3], want)
			}
		})
	}
}
