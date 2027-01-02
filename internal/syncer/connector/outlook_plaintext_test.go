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
	"context"
	"strings"
	"testing"

	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

func TestOutlookConvertedHTMLPreservesTextDuringParsing(t *testing.T) {
	for _, bodyType := range []string{"html", "HTML", "text", ""} {
		t.Run("body_"+bodyType, func(t *testing.T) {
			message := outlookTestMessage("msg-plain", "Use <b> tags", "2026-01-02T03:04:05Z")
			content := "Use <b>bold</b> for emphasis.\n\nLiteral &amp; stays."
			if strings.EqualFold(bodyType, "html") {
				content = "<style>.hidden{display:none}</style><p>Use &lt;b&gt;bold&lt;/b&gt; for emphasis.</p>\n\n<p>Literal &amp;amp; stays.</p>"
			}
			message.Body = outlookMessageBody{ContentType: bodyType, Content: content}
			connector := newFixtureOutlookConnector()
			connector.OutlookConnector.getDeltaPage = func(context.Context, string) (outlookDeltaPage, error) {
				return outlookDeltaPage{Value: []outlookMessage{message}}, nil
			}
			session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			batch, err := session.NextBatch(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(batch.Documents) != 1 {
				t.Fatalf("documents = %d, want 1", len(batch.Documents))
			}
			doc := batch.Documents[0]
			filename := syncSourceDocumentFilenameFromDocument(doc)
			p, _, err := parser.GetParser(utility.GetFileType(filename), doc.Blob)
			if err != nil {
				t.Fatal(err)
			}
			result := p.ParseWithResult(t.Context(), filename, doc.Blob)
			if result.Err != nil {
				t.Fatal(result.Err)
			}
			var parts []string
			for _, item := range result.JSON {
				if text, ok := item.ToMap()["text"].(string); ok {
					parts = append(parts, text)
				}
			}
			parsed := strings.Join(parts, "\n")
			normalize := func(s string) string { return strings.Join(strings.Fields(s), " ") }
			for _, want := range []string{
				"From: Alice Example <alice@example.com>",
				"To: bob@example.com",
				"Cc: carol@example.com",
				"Subject: Use <b> tags",
				"Use <b>bold</b> for emphasis.",
				"Literal &amp; stays.",
			} {
				if !strings.Contains(normalize(parsed), normalize(want)) {
					t.Errorf("parsed %s lost %q; parsed text: %q", filename, want, parsed)
				}
			}
			if strings.EqualFold(bodyType, "html") {
				if doc.Fingerprint == "" || doc.Fingerprint == contentFingerprint(doc.Blob) {
					t.Errorf("fingerprint must change for previously stored HTML documents: %q", doc.Fingerprint)
				}
			} else if doc.Fingerprint != contentFingerprint(doc.Blob) {
				t.Errorf("plain-text fingerprint changed: %q", doc.Fingerprint)
			}
			if doc.SourceID != message.ID {
				t.Errorf("source ID = %q, want %q", doc.SourceID, message.ID)
			}
			if doc.Extension != ".txt" {
				t.Errorf("extension = %q, want .txt", doc.Extension)
			}
			if strings.Contains(parsed, ".hidden") {
				t.Errorf("parsed text contains removed style: %q", parsed)
			}
		})
	}
}
