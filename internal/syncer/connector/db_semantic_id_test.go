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

package connector

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// The database connectors name each synced document after the first content
// column. The cap must fall on a character boundary: a byte cut through a
// multi-byte character leaves an invalid UTF-8 document name.
func TestDatabaseConnectorsCapSemanticIDOnRuneBoundary(t *testing.T) {
	// 40 CJK characters are 120 bytes, so byte 100 lands inside a character.
	short := strings.Repeat("数", 40)
	// 150 characters must be capped to 100 characters, not 100 bytes.
	long := strings.Repeat("数", 150)

	builders := map[string]func(title string) (SourceDocument, bool){
		"mysql": func(title string) (SourceDocument, bool) {
			c := &MySQLConnector{contentColumns: []string{"title"}}
			return c.rowToSourceDocument(map[string]any{"title": title}, []string{"title"})
		},
		"postgresql": func(title string) (SourceDocument, bool) {
			c := &PostgreSQLConnector{contentColumns: []string{"title"}}
			return c.rowToSourceDocument(map[string]any{"title": title}, []string{"title"})
		},
		"bigquery": func(title string) (SourceDocument, bool) {
			c := &BigQueryConnector{contentColumns: []string{"title"}}
			return c.rowToSourceDocument(map[string]any{"title": title}, []bigQueryField{{Name: "title", Type: "STRING"}})
		},
	}

	for name, build := range builders {
		t.Run(name, func(t *testing.T) {
			doc, ok := build(short)
			if !ok {
				t.Fatal("row was skipped")
			}
			if !utf8.ValidString(doc.SemanticIdentifier) {
				t.Fatalf("semantic id is not valid UTF-8: %q", doc.SemanticIdentifier)
			}
			if doc.SemanticIdentifier != short {
				t.Fatalf("a 40-character title was shortened to %d characters", utf8.RuneCountInString(doc.SemanticIdentifier))
			}

			doc, ok = build(long)
			if !ok {
				t.Fatal("row was skipped")
			}
			if !utf8.ValidString(doc.SemanticIdentifier) {
				t.Fatalf("semantic id is not valid UTF-8: %q", doc.SemanticIdentifier)
			}
			if got := utf8.RuneCountInString(doc.SemanticIdentifier); got != 100 {
				t.Fatalf("semantic id has %d characters, want 100", got)
			}

			ascii := strings.Repeat("a", 150)
			doc, _ = build(ascii)
			if doc.SemanticIdentifier != ascii[:100] {
				t.Fatalf("ASCII cap changed: got %d bytes", len(doc.SemanticIdentifier))
			}
		})
	}
}
