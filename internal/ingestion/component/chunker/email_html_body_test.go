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

	"ragflow/internal/parser/parser"
)

func TestGeneralChunkerKeepsHTMLOnlyEmailBody(t *testing.T) {
	const body = `<html><head><style>style-noise</style></head><body>` +
		`<p>Shipment FX0225 arrives on Friday.</p><p>Contact: Alice &amp; Bob.</p>` +
		`<table><tr><th>Depot</th><th>Units</th></tr><tr><td>Hangzhou</td><td>22393</td></tr></table>` +
		`<p>Please confirm receipt.</p><script>script-noise</script></body></html>`
	for _, message := range []struct{ name, headers, payload, footer string }{
		{"single part", "Content-Type: text/html; charset=utf-8", body, ""},
		{"multipart related", "Content-Type: multipart/related; boundary=parts",
			"--parts\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + body + "\r\n--parts--\r\n", ""},
		{"multipart mixed with plain footer", "Content-Type: multipart/mixed; boundary=parts",
			"--parts\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + body +
				"\r\n--parts\r\nContent-Type: text/plain\r\n\r\nops mailing list\r\n--parts--\r\n", "ops mailing list"},
	} {
		t.Run(message.name, func(t *testing.T) {
			eml := "Subject: Shipment notice\r\nMIME-Version: 1.0\r\n" + message.headers + "\r\n\r\n" + message.payload
			parsed := parser.NewEmailParser().ParseWithResult(t.Context(), "notice.eml", []byte(eml))
			if parsed.Err != nil {
				t.Fatal(parsed.Err)
			}
			if len(parsed.JSON) < 2 {
				t.Fatal("expected a separate table item")
			}
			if table, ok := parsed.JSON[1].(parser.TableItem); !ok || table.Table == nil {
				t.Fatalf("expected structured table, got %#v", parsed.JSON[1])
			}
			out := invokeGeneralChunker(t, map[string]any{
				"name": "notice.eml", "file_type": "email", "json": parsed.JSON,
			})
			text := strings.Join(outputTexts(t, out), "\n")
			for _, want := range []string{"Shipment FX0225 arrives on Friday.", "Contact: Alice & Bob.", "Hangzhou", "22393", "Please confirm receipt.", message.footer} {
				if !strings.Contains(text, want) {
					t.Errorf("indexed text missing %q: %q", want, text)
				}
			}
			if strings.Index(text, "Shipment FX0225") >= strings.Index(text, "Hangzhou") ||
				strings.Index(text, "Hangzhou") >= strings.Index(text, "Please confirm receipt.") {
				t.Errorf("body order changed: %q", text)
			}
			for _, noise := range []string{"style-noise", "script-noise", "<p>", "&amp;"} {
				if strings.Contains(text, noise) {
					t.Errorf("indexed text contains HTML noise %q: %q", noise, text)
				}
			}
		})
	}
}
