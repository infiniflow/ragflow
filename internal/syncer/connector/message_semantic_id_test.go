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

// A Teams thread is named "<channel>: <first 50 of the text>...". The cut
// must fall on a character boundary: a byte cut through a multi-byte
// character leaves an invalid UTF-8 document name.
func TestTeamsSemanticIDCutsSnippetOnRuneBoundary(t *testing.T) {
	team := teamsTeam{ID: "t1", DisplayName: "Team"}
	channel := teamsChannel{ID: "c1", DisplayName: "General"}
	message := func(text string) teamsMessage {
		return teamsMessage{ID: "m1", Body: teamsMessageBody{Content: text, ContentType: "text"}}
	}

	// 20 CJK characters are 60 bytes, so byte 50 lands inside a character.
	short := strings.Repeat("数", 20)
	doc := message(short).toSourceDocument(team, channel, nil)
	if !utf8.ValidString(doc.SemanticIdentifier) {
		t.Fatalf("semantic id is not valid UTF-8: %q", doc.SemanticIdentifier)
	}
	if want := "General: " + short; doc.SemanticIdentifier != want {
		t.Fatalf("a 20-character message was shortened: got %q, want %q", doc.SemanticIdentifier, want)
	}

	// 80 characters must be cut to 50 characters, not 50 bytes.
	doc = message(strings.Repeat("数", 80)).toSourceDocument(team, channel, nil)
	if want := "General: " + strings.Repeat("数", 50) + "..."; doc.SemanticIdentifier != want {
		t.Fatalf("semantic id = %q, want %q", doc.SemanticIdentifier, want)
	}

	// ASCII text keeps its existing shape.
	doc = message(strings.Repeat("a", 49)+" "+strings.Repeat("b", 30)).toSourceDocument(team, channel, nil)
	if want := "General: " + strings.Repeat("a", 49) + "..."; doc.SemanticIdentifier != want {
		t.Fatalf("semantic id = %q, want %q", doc.SemanticIdentifier, want)
	}
}

// The REST API connector names a document after its first content field,
// capped at 100. The cap must fall on a character boundary.
func TestRestAPISemanticIDCapsOnRuneBoundary(t *testing.T) {
	withRestAPITestHooks(t)
	c := mustRestAPIConnector(t, map[string]any{
		"url":            "https://example.com",
		"id_field":       "id",
		"content_fields": "title",
	})
	build := func(title string) SourceDocument {
		t.Helper()
		doc, err := c.itemToDocument(map[string]any{"id": "abc", "title": title})
		if err != nil {
			t.Fatalf("itemToDocument: %v", err)
		}
		return doc
	}

	// 40 CJK characters are 120 bytes, so byte 100 lands inside a character.
	short := strings.Repeat("数", 40)
	doc := build(short)
	if !utf8.ValidString(doc.SemanticIdentifier) {
		t.Fatalf("semantic id is not valid UTF-8: %q", doc.SemanticIdentifier)
	}
	if doc.SemanticIdentifier != short {
		t.Fatalf("a 40-character title was shortened to %d characters", utf8.RuneCountInString(doc.SemanticIdentifier))
	}

	// 150 characters must be capped to 100 characters, not 100 bytes.
	doc = build(strings.Repeat("数", 150))
	if want := strings.Repeat("数", 100); doc.SemanticIdentifier != want {
		t.Fatalf("semantic id has %d characters, want 100", utf8.RuneCountInString(doc.SemanticIdentifier))
	}

	// ASCII titles keep the existing 100-character cap.
	doc = build(strings.Repeat("a", 150))
	if want := strings.Repeat("a", 100); doc.SemanticIdentifier != want {
		t.Fatalf("semantic id has %d characters, want 100", len(doc.SemanticIdentifier))
	}
}
