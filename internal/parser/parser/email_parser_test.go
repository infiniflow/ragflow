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
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime/multipart"
	"net/textproto"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/korean"

	"ragflow/internal/parser/tableutil"
)

func mustParseEML(t *testing.T, reader io.Reader, fields []string) map[string]any {
	t.Helper()
	content, _, err := parseEMLWithError(reader, fields)
	if err != nil {
		t.Fatalf("parseEMLWithError: %v", err)
	}
	return content
}

func TestEmailParserMultipartDefaultBodyType(t *testing.T) {
	for _, tc := range []struct {
		name, subtype, part, want string
	}{
		{"mixed", "mixed", "\r\nService window moved to Friday.", "Service window moved to Friday."},
		{"nested alternative", "mixed", "Content-Type: multipart/alternative; boundary=alt\r\n\r\n" +
			"--alt\r\nContent-Transfer-Encoding: base64\r\n\r\nRnJpZGF5\r\n--alt--", "Friday"},
		{"digest message", "digest", "\r\nSubject: forwarded\r\n\r\nDigest body", ""},
		{"unselected attachment", "mixed", "Content-Disposition: attachment; filename=note.txt\r\n\r\nAttachment", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := "MIME-Version: 1.0\r\nContent-Type: multipart/" + tc.subtype + "; boundary=parts\r\n\r\n" +
				"--parts\r\n" + tc.part + "\r\n--parts--\r\n"
			p := NewEmailParser()
			p.ConfigureFromSetup(map[string]any{"fields": []string{"body"}})
			result := p.ParseWithResult(t.Context(), "message.eml", []byte(message))
			if result.Err != nil {
				t.Fatal(result.Err)
			}
			if len(result.JSON) != 1 {
				t.Fatalf("got %d items, want the body item", len(result.JSON))
			}
			if got := result.JSON[0].ToMap()["text"]; got != tc.want {
				t.Errorf("body = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEmailParserHTMLBodySelection(t *testing.T) {
	const htmlBody = `<html><head><meta charset="windows-1252"><style>noise</style></head>` +
		`<body><p>仓库 &amp; dispatch</p><p>Next line<br>Friday</p></body></html>`
	for _, tc := range []struct {
		name, plain, want string
		fields            []string
	}{
		{"plain alternative", "Keep the plain body.", "Keep the plain body.", []string{"body"}},
		{"blank alternative", " \t ", "仓库 & dispatch\nNext line\nFriday", []string{"body"}},
		{"body not selected", "", "", []string{"subject"}},
		{"only attachments selected", "", "", []string{"attachments"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := "Subject: Dispatch\r\nContent-Type: multipart/alternative; boundary=parts\r\n\r\n" +
				"--parts\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + tc.plain + "\r\n" +
				"--parts\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + htmlBody + "\r\n--parts--\r\n"
			p := NewEmailParser()
			p.ConfigureFromSetup(map[string]any{"fields": tc.fields})
			result := p.ParseWithResult(t.Context(), "dispatch.eml", []byte(message))
			if result.Err != nil {
				t.Fatal(result.Err)
			}
			item := result.JSON[0].ToMap()
			if got, _ := item["text"].(string); got != tc.want {
				t.Errorf("text = %q, want %q", got, tc.want)
			}
			if !slices.Contains(tc.fields, "body") {
				for _, key := range []string{"text", "text_html"} {
					if _, ok := item[key]; ok {
						t.Errorf("unselected body field %q is present", key)
					}
				}
			} else if got := item["text_html"]; got != htmlBody {
				t.Errorf("text_html = %q, want original HTML %q", got, htmlBody)
			}
		})
	}
}

// Each inline child of a mixed message is a body of its own, so plain text in
// one must not hide the HTML of another.
func TestEmailParserMixedBodyParts(t *testing.T) {
	part := func(contentType, payload string) string {
		return "Content-Type: " + contentType + "\r\n\r\n" + payload
	}
	group := func(subtype, boundary string, parts ...string) string {
		delimiter := "\r\n--" + boundary
		return part("multipart/"+subtype+"; boundary="+boundary,
			delimiter+"\r\n"+strings.Join(parts, delimiter+"\r\n")+delimiter+"--\r\n")
	}
	note := part("text/plain", "Order 42")
	footer := part("text/plain", "-- \r\nops mailing list\r\n")
	detail := part("text/html", "<p>Gate A &amp; B</p>")
	table := part("text/html", "<p>Stock</p><table><tr><td>Hangzhou</td><td>22393</td></tr></table><p>End</p>")
	versions := group("alternative", "versions", note, part("text/html", "<b>Duplicate</b>"))
	blankPlain := group("alternative", "blank", part("text/plain", " \r\n"), detail)
	related := group("related", "related", detail, part("image/png", "png"))
	attached := part("text/plain\r\nContent-Disposition: attachment; filename=log.txt", "attached log")

	for _, tc := range []struct {
		name, message string
		want          []string
	}{
		{"HTML then plain footer", group("mixed", "outer", detail, footer), []string{"Gate A & B\n-- \r\nops mailing list\r\n"}},
		{"plain note then HTML", group("mixed", "outer", note, detail), []string{"Order 42\nGate A & B"}},
		{"table between texts", group("mixed", "outer", note, table, footer), []string{"Order 42\nStock", "<table>", "End", "-- \r\nops mailing list\r\n"}},
		{"inline image then footer", group("mixed", "outer", related, footer), []string{"Gate A & B\n-- \r\nops mailing list\r\n"}},
		{"separate alternatives", group("mixed", "outer", versions, blankPlain), []string{"Order 42\nGate A & B"}},
		{"nested mixed", group("mixed", "outer", group("mixed", "inner", detail, attached), footer), []string{"Gate A & B\n-- \r\nops mailing list\r\n", "attached log"}},
		{"signed", group("signed", "outer", group("mixed", "inner", detail, footer), part("application/pgp-signature", "sig")), []string{"Gate A & B\n-- \r\nops mailing list\r\n"}},
		{"plain and HTML version side by side", group("mixed", "outer", note, part("text/html", "<p>Order <b>42</b></p>"), footer), []string{"Order 42\n-- \r\nops mailing list\r\n"}},
		{"repeated text with a table", group("mixed", "outer", part("text/plain", "Stock"), table), []string{"Stock\nStock", "<table>", "End"}},
		{"texts that start alike", group("mixed", "outer", note, part("text/html", "<p>Order 43</p>")), []string{"Order 42\nOrder 43"}},
		{"HTML version before a wrapped plain version", group("mixed", "outer", part("text/html", "<p>Order <b>42</b> shipped</p>"), part("text/plain", "Order 42\r\nshipped")), []string{"Order 42\r\nshipped"}},
		{"HTML repeats part of a plain text", group("mixed", "outer", part("text/plain", "Gate A & B closes"), detail), []string{"Gate A & B closes\nGate A & B"}},
		{"related HTML and plain text", group("related", "outer", detail, footer), []string{"Gate A & B\n-- \r\nops mailing list\r\n"}},
		{"unreadable HTML", group("mixed", "outer", note, part("text/html", strings.Repeat("<div>", 600)+"x"), detail), []string{"Order 42\nGate A & B"}},
		{"plain and HTML table version", group("mixed", "outer", part("text/plain", "Stock\r\nHangzhou 22393\r\nEnd"), table), []string{"Stock\r\nHangzhou 22393\r\nEnd"}},
		{"image in a layout table", group("mixed", "outer", note, part("text/html", "<table><tr><td><img src=cid:logo></td></tr></table>")), []string{"Order 42"}},
		{"image table without plain text", group("mixed", "outer", part("text/plain", " \r\n"), part("text/html", "<table><tr><td><img src=cid:logo></td></tr></table>")), []string{"", "<table>"}},
		{"image and text in a cell", group("mixed", "outer", note, part("text/html", "<table><tr><td><img src=cid:logo>Order (42)</td></tr></table>")), []string{"Order 42", "<table>"}},
		{"named image", group("mixed", "outer", note, part("text/html", "<table><tr><td>Order 42<img src=cid:logo alt=Approved></td></tr></table>")), []string{"Order 42", "<table>"}},
		{"table with more rows than the plain text", group("mixed", "outer", note, part("text/html", "<table><tr><td>Order 42</td></tr><tr><td>Gate A</td></tr></table>")), []string{"Order 42", "<table>"}},
		{"table caption", group("mixed", "outer", part("text/plain", "Hangzhou 22393"), part("text/html", "<table><caption>Stock</caption><tr><td>Hangzhou</td><td>22393</td></tr></table>")), []string{"Hangzhou 22393", "<table>"}},
		{"HTML without text", group("mixed", "outer", note, part("text/plain", " \r\n"), part("text/html", "<img src=logo.png>")), []string{"Order 42\n \r\n"}},
		{"one HTML text in two parts", group("mixed", "outer", part("text/html", "<p>Gate <b>A"), part("text/html", "& B</b> opens</p>")), []string{"Gate A & B opens"}},
		{"HTML parts", group("mixed", "outer", detail, part("text/html", "<p>Footer</p>")), []string{"Gate A & B\nFooter"}},
		{"plain parts keep their bytes", group("mixed", "outer", versions, footer), []string{"Order 42\n-- \r\nops mailing list\r\n"}},
		{"mixed HTML version of a plain text", group("alternative", "outer", note, group("mixed", "inner", detail, attached)), []string{"Order 42", "attached log"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := NewEmailParser().ParseWithResult(t.Context(), "dispatch.eml", []byte(tc.message))
			if result.Err != nil {
				t.Fatal(result.Err)
			}
			var got []string
			for _, item := range result.JSON {
				if table, ok := item.(TableItem); ok {
					got = append(got, "<table>")
					if row := table.Table.Grid[0]; len(row) > 1 && row[1].Text != "22393" {
						t.Errorf("table cell = %q, want 22393", row[1].Text)
					}
					continue
				}
				text, _ := item.ToMap()["text"].(string)
				got = append(got, text)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("items = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEmailParserUnreadableHTMLBody(t *testing.T) {
	// The HTML parser stops at 512 open elements.
	nested := "Content-Type: text/html\r\n\r\n" + strings.Repeat("<div>", 600) + "x"
	if result := NewEmailParser().ParseWithResult(t.Context(), "notice.eml", []byte(nested)); result.Err == nil {
		t.Error("a message with only unreadable HTML must fail")
	}
	withNote := func(part string) []byte {
		return []byte("Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n\r\nOrder 42\r\n--b\r\n" + part + "\r\n--b--\r\n")
	}
	const readable = "Content-Type: text/html\r\n\r\n<p>Gate A</p>"
	forwarded := "Content-Type: message/rfc822\r\nContent-Disposition: attachment; filename=inner.eml\r\n\r\n" +
		strings.ReplaceAll(string(withNote(nested)), "=b\r", "=c\r")
	forwarded = strings.ReplaceAll(forwarded, "--b", "--c")
	for _, parts := range []string{nested, nested + "\r\n--b\r\n" + readable, forwarded} {
		result := NewEmailParser().ParseWithResult(t.Context(), "notice.eml", withNote(parts))
		if result.Err != nil || len(result.Warnings) != 1 {
			t.Errorf("err = %v, warnings = %q, want the plain text and one warning", result.Err, result.Warnings)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result := NewEmailParser().ParseWithResult(ctx, "notice.eml", withNote(readable))
	if !errors.Is(result.Err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", result.Err)
	}
}

func TestEmailParserHTMLTableBudget(t *testing.T) {
	const message = "Content-Type: text/html; charset=utf-8\r\n\r\n" +
		`<table><tr><td colspan="2" rowspan="3">A</td></tr><tr></tr></table>` +
		`<p>Between</p><table><tr><td colspan="2"><p>B</p>` + "\n    " + `<p>C</p></td><td>D</td></tr></table>`
	// Only two rows exist. The first merge uses exactly three extra slots.
	p := NewEmailParser()
	p.tableBudget = &tableutil.SpanBudget{Remaining: 3}
	result := p.parseEmail(t.Context(), "notice.eml", []byte(message), 0)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if len(result.JSON) != 4 || result.JSON[2].ToMap()["text"] != "Between" {
		t.Fatalf("unexpected body order: %#v", result.JSON)
	}
	first := result.JSON[1].(TableItem).Table.Grid
	if len(first) != 2 || len(first[1]) != 2 || !first[1][1].Covered {
		t.Fatalf("merge within budget lost: %#v", first)
	}
	second := result.JSON[3].(TableItem).Table.Grid
	if p.tableBudget.Simplified != 1 || len(second) != 1 || len(second[0]) != 2 ||
		second[0][0].Text != "B\nC" || second[0][1].Text != "D" {
		t.Fatalf("expected original cells without expansion: %#v", second)
	}
}

func TestEmailParserHTMLBodyDecodedOnce(t *testing.T) {
	// The XML declaration still names the source encoding after MIME
	// decoding. It must not be applied to the resulting UTF-8 again.
	const htmlBody = `<?xml version="1.0" encoding="iso-8859-1"?><html><body><p>café</p></body></html>`
	raw, err := charmap.ISO8859_1.NewEncoder().Bytes([]byte(htmlBody))
	if err != nil {
		t.Fatal(err)
	}
	message := append([]byte("Content-Type: text/html; charset=iso-8859-1\r\n\r\n"), raw...)
	result := NewEmailParser().ParseWithResult(t.Context(), "notice.eml", message)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	item := result.JSON[0].ToMap()
	if got := item["text"]; got != "café" {
		t.Errorf("text = %q, want café", got)
	}
	if got := item["text_html"]; got != htmlBody {
		t.Errorf("text_html = %q, want decoded HTML %q", got, htmlBody)
	}
}

func TestEmailParser_EmlJSON(t *testing.T) {
	ctx := t.Context()
	raw := strings.Join([]string{
		"From: sender@example.com",
		"To: recipient@example.com",
		"Cc: cc@example.com",
		"Date: Mon, 07 Jul 2025 10:00:00 +0000",
		"Subject: Test Email",
		"Content-Type: text/plain; charset=utf-8",
		"X-Custom-Header: custom-value",
		"",
		"This is the body of the test email.",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "to", "cc", "date", "subject", "body", "metadata"},
	})

	result := p.ParseWithResult(ctx, "test.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	if !result.Produced() {
		t.Fatalf("expected json output, got %t", result.Produced())
	}
	if len(result.JSON) != 2 {
		t.Fatalf("expected body and header JSON items, got %d", len(result.JSON))
	}
	item := result.JSON[0].ToMap()

	if v, ok := item["from"].(string); !ok || v != "sender@example.com" {
		t.Errorf("from: got %q", v)
	}
	if v, ok := item["to"].(string); !ok || v != "recipient@example.com" {
		t.Errorf("to: got %q", v)
	}
	if v, ok := item["subject"].(string); !ok || v != "Test Email" {
		t.Errorf("subject: got %q", v)
	}
	if v, ok := item["text"].(string); !ok || !strings.Contains(v, "body of the test email") {
		t.Errorf("text: got %q", v)
	}
	if meta, ok := item["metadata"].(map[string]any); ok {
		if v, ok := meta["x-custom-header"].(string); !ok || v != "custom-value" {
			t.Errorf("metadata x-custom-header: got %q", v)
		}
	} else {
		t.Error("metadata missing or wrong type")
	}
	if v, ok := item["doc_type_kwd"].(string); !ok || v != "text" {
		t.Errorf("doc_type_kwd: got %q", v)
	}

	header := result.JSON[1].ToMap()
	headerText, ok := header["text"].(string)
	if !ok {
		t.Fatalf("header item text missing: %#v", header)
	}
	for _, want := range []string{"from:sender@example.com", "to:recipient@example.com", "subject:Test Email"} {
		if !strings.Contains(headerText, want) {
			t.Errorf("header item missing %q: %q", want, headerText)
		}
	}
	if strings.Contains(headerText, "This is the body of the test email.") {
		t.Errorf("header item must not duplicate body text: %q", headerText)
	}
	if v, ok := header["doc_type_kwd"].(string); !ok || v != "text" {
		t.Errorf("header doc_type_kwd: got %q", v)
	}
}

// Outlook writes the encoded-words of a subject and a sender name in the
// legacy charset of the mail: windows-1252 for Western Europe, iso-8859-2 for
// Central Europe, koi8-r or windows-1251 for Russian. They reached the item
// fields undecoded, as "=?windows-1252?Q?...?=".
func TestEmailParser_EmlDecodesLegacyCharsetHeaders(t *testing.T) {
	raw := strings.Join([]string{
		"From: =?iso-8859-2?Q?Pawe=B3_Kowalski?= <pawel@example.com>",
		"To: =?koi8-r?B?8NLJ18XU?= <ivan@example.com>",
		"Subject: =?windows-1252?Q?R=E9union_=93Budget_2025=94_=96_ordre_du_jour?=",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Body.",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{"fields": []string{"from", "to", "subject", "body"}})
	result := p.ParseWithResult(t.Context(), "legacy.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	item := result.JSON[0].ToMap()
	for field, want := range map[string]string{
		"from":    "Paweł Kowalski <pawel@example.com>",
		"to":      "Привет <ivan@example.com>",
		"subject": "Réunion “Budget 2025” – ordre du jour",
	} {
		if got, _ := item[field].(string); got != want {
			t.Errorf("%s: got %q, want %q", field, got, want)
		}
	}
}

// A non-ASCII attachment name arrives as RFC 2047 encoded-words inside the
// filename or name parameter, from Outlook, Gmail and Chinese mail clients
// alike. Left encoded, the name had no extension and the attachment was not
// parsed. 合同草稿.txt in base64 contains a "/".
func TestEmailParser_EmlParsesAttachmentsWithEncodedNames(t *testing.T) {
	b64 := func(charset string, raw []byte) string {
		return "=?" + charset + "?B?" + base64.StdEncoding.EncodeToString(raw) + "?="
	}
	attachment := func(headers []string, text string) string {
		return strings.Join(append(append([]string{"--b"}, headers...), "", text), "\r\n")
	}
	raw := strings.Join([]string{
		"From: a@example.com",
		"Subject: Attachments",
		"MIME-Version: 1.0",
		"Content-Type: multipart/mixed; boundary=b",
		"",
		"--b",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Body.",
		attachment([]string{
			"Content-Type: text/plain; charset=utf-8",
			`Content-Disposition: attachment; filename="` + b64("utf-8", []byte("Übersicht.txt")) + `"`,
		}, "First attachment text."),
		attachment([]string{
			"Content-Type: text/plain; charset=utf-8",
			`Content-Disposition: attachment; filename="` + b64("gb2312", []byte{0xD4, 0xA4, 0xCB, 0xE3, 0xB1, 0xA8, 0xB8, 0xE6, '.', 't', 'x', 't'}) + `"`,
		}, "Second attachment text."),
		attachment([]string{
			"Content-Type: text/plain; charset=utf-8",
			`Content-Disposition: attachment; filename="` + b64("utf-8", []byte("合同草稿.txt")) + `"`,
		}, "Third attachment text."),
		attachment([]string{
			"Content-Type: text/plain; charset=utf-8",
			`Content-Disposition: attachment; filename="=?iso-8859-1?Q?R=E9sum=E9.txt?="`,
		}, "Fourth attachment text."),
		attachment([]string{
			`Content-Type: text/plain; charset=utf-8; name="` + b64("utf-8", []byte("Notizen.txt")) + `"`,
			"Content-Disposition: attachment",
		}, "Fifth attachment text."),
		"--b--",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{"fields": []string{"body", "attachments"}})
	result := p.ParseWithResult(t.Context(), "attachments.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	var texts []string
	for _, item := range result.JSON {
		text, _ := item.ToMap()["text"].(string)
		texts = append(texts, text)
	}
	joined := strings.Join(texts, "\n")
	for _, want := range []string{"First", "Second", "Third", "Fourth", "Fifth"} {
		if !strings.Contains(joined, want+" attachment text.") {
			t.Errorf("%s attachment was not parsed; items: %q", want, texts)
		}
	}
}

// A file must be read whatever way its sender described it: Apple Mail marks
// attached documents "inline", some senders write no disposition, and others
// write a filename the mime package rejects.
func TestEmailParser_EmlReadsFilesWithUnusualDisposition(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers []string
	}{
		{"inline", []string{`Content-Type: text/markdown; name="report.md"`, `Content-Disposition: inline; filename=report.md`}},
		{"no disposition", []string{`Content-Type: application/octet-stream; name="report.md"`}},
		{"unquoted name with a space", []string{`Content-Type: application/octet-stream`, `Content-Disposition: attachment; name=upload; filename=my report.md`}},
		{"raw UTF-8 name", []string{`Content-Type: application/octet-stream`, `Content-Disposition: attachment; filename=отчёт.md; size=12`}},
		{"unquoted name with quotes in it", []string{`Content-Type: text/plain`, `Content-Disposition: attachment; filename=Quarterly "Sales" notes.txt`}},
		{"no disposition, unquoted name with a space", []string{`Content-Type: application/octet-stream; name=my report.md`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := []string{
				"From: sender@test.com",
				"Content-Type: multipart/mixed; boundary=parts",
				"",
				"--parts",
				"Content-Type: text/plain",
				"",
				"See the report.",
				"--parts",
			}
			lines = append(lines, tc.headers...)
			lines = append(lines, "", "Revenue grew.", "--parts",
				"Content-Type: image/png; name=logo.png",
				"Content-Disposition: inline; filename=logo.png",
				"",
				"not text",
				"--parts--", "")

			p := NewEmailParser()
			p.ConfigureFromSetup(map[string]any{"fields": []string{"body", "attachments"}})
			res := p.ParseWithResult(t.Context(), "message.eml", []byte(strings.Join(lines, "\r\n")))
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			var texts []string
			for _, item := range res.JSON {
				text, _ := item.ToMap()["text"].(string)
				texts = append(texts, text)
			}
			if want := []string{"See the report.", "Revenue grew."}; !slices.Equal(texts, want) {
				t.Fatalf("texts = %q, want %q", texts, want)
			}
		})
	}
}

// Three header charset labels the WHATWG lookup alone gets wrong: an ISO-8859-1
// alias reads as windows-1252 like the label itself, a bare UTF-16 word honours
// its byte order mark, and a charset WHATWG only knows as its replacement
// decoder stays undecoded instead of turning into U+FFFD.
func TestDecodeHeaderWord_CharsetLabelsBeyondTheWHATWGLookup(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"=?iso_8859-1?Q?=93Hi=94?=", "\u201cHi\u201d"},
		{"=?iso8859-1?Q?=93Hi=94?=", "\u201cHi\u201d"},
		{"=?l1?Q?=80?=", "\u20ac"},
		{"=?UTF-16?B?/v8ASABp?=", "Hi"},
		{"=?UTF-16?B?//5IAGkA?=", "Hi"},
		{"=?UTF-16?B?AEgAaQ==?=", "Hi"},
		{"=?iso-2022-kr?B?GyQpQw4hIQ8=?=", "=?iso-2022-kr?B?GyQpQw4hIQ8=?="},
	} {
		if got := decodeHeaderWord(tc.in); got != tc.want {
			t.Errorf("decodeHeaderWord(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEmailParser_InvalidEMLReturnsError(t *testing.T) {
	p := NewEmailParser()
	result := p.ParseWithResult(t.Context(), "broken.eml", []byte("not a valid RFC 5322 header"))
	if result.Err == nil {
		t.Fatalf("expected malformed EML error, got result %#v", result)
	}
}

// TestEmailParser_EmlTextChunkText covers the KB chunk-quality bug behind
// Feishu issue om_x100b675dcd7a18a4c2cbfff662a404e: an .eml with an RFC 2047
// encoded subject, transport headers (DKIM/ARC/Received) and an HTML part used
// to carry (1) the flattened metadata dump, (2) the raw "=?utf-8?B?...?="
// subject blob and (3) shredded HTML markup — all of which ended up in chunks.
// The chunkable body text (the JSON item's "text" field) must instead skip the
// metadata/transport-header dump, decode the subject, and flatten the HTML part
// to its visible text. The JSON output keeps metadata and raw text_html
// unchanged.
func TestEmailParser_EmlTextChunkText(t *testing.T) {
	ctx := t.Context()
	// "=?utf-8?B?5bim6ZmE5Lu255qEZW1haWw=?=" decodes to "带附件的email";
	// "=?utf-8?B?5a6J?=" decodes to "安".
	raw := strings.Join([]string{
		"From: =?utf-8?B?5a6J?= <asiro@qq.com>",
		"To: someone@test.com",
		"Subject: =?utf-8?B?5bim6ZmE5Lu255qEZW1haWw=?=",
		"DKIM-Signature: v=1; a=rsa-sha256; b=abc123",
		"ARC-Seal: i=1; cv=none",
		"Received: from mail.example.com by mx.example.com",
		"MIME-Version: 1.0",
		"Content-Type: multipart/alternative; boundary=altbound",
		"",
		"--altbound",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"带附件的email",
		"--altbound",
		"Content-Type: text/html; charset=utf-8",
		"",
		`<div><img style="width:100%" src="http://example.com/x.png"><div>带附件的email</div></div>`,
		"--altbound--",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "to", "subject", "body"},
	})

	result := p.ParseWithResult(ctx, "test.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	if !result.Produced() {
		t.Fatalf("expected json output, got %t", result.Produced())
	}

	item := result.JSON[0].ToMap()
	bodyText, _ := item["text"].(string)

	// (1) No transport-header dump in the chunkable body text.
	for _, noise := range []string{"metadata:", "dkim-signature", "arc-seal", "received:"} {
		if strings.Contains(strings.ToLower(bodyText), noise) {
			t.Errorf("body text contains header noise %q: %q", noise, bodyText)
		}
	}
	// (2) Subject/from decoded from RFC 2047 into the item fields.
	if v, _ := item["subject"].(string); v != "带附件的email" {
		t.Errorf("subject not decoded: %q", v)
	}
	if v, _ := item["from"].(string); v != "安 <asiro@qq.com>" {
		t.Errorf("from not decoded: %q", v)
	}
	if strings.Contains(bodyText, "=?utf-8?") {
		t.Errorf("raw encoded-word leaked into text: %q", bodyText)
	}
	// (3) HTML part flattened to visible text, no markup.
	for _, tag := range []string{"<div", "<img", "style="} {
		if strings.Contains(bodyText, tag) {
			t.Errorf("raw HTML markup %q leaked into text: %q", tag, bodyText)
		}
	}
	// The plain body text must be present exactly once in the body text.
	if c := strings.Count(bodyText, "带附件的email"); c != 1 {
		t.Errorf("expected plain body text once, got %d occurrences in: %q", c, bodyText)
	}
	// The HTML part is kept separately as raw text_html (the chunkable body
	// text never carries shredded HTML markup).
	if v, _ := item["text_html"].(string); !strings.Contains(v, "带附件的email") {
		t.Errorf("html body text missing from text_html: %q", v)
	}

	// (4) The JSON output keeps the full metadata and raw text_html.
	if _, ok := item["metadata"].(map[string]any); !ok {
		t.Errorf("json output must keep metadata: %#v", item)
	}
	if v, _ := item["text_html"].(string); !strings.Contains(v, "<img") {
		t.Errorf("json output must keep raw text_html: %q", v)
	}
}

// TestEmailParser_MsgSupported parses a real Outlook .msg fixture and verifies
// the Go output aligns with the Python flow parser _email() .msg branch
// (rag/flow/parser/parser.py). Replaces the old "MsgNotSupported" test now that
// .msg is supported via gomsg.
func TestEmailParser_MsgSupported(t *testing.T) {
	ctx := t.Context()
	data, err := os.ReadFile("testdata/sample.msg")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "to", "cc", "bcc", "date", "subject", "body", "attachments", "metadata"},
	})

	result := p.ParseWithResult(ctx, "sample.msg", data)
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	if len(result.JSON) != 2 {
		t.Fatalf("expected body and header JSON items, got %d", len(result.JSON))
	}
	item := result.JSON[0].ToMap()

	if v, ok := item["from"].(string); !ok || v != "<christoph@freiraum.xyz>" {
		t.Errorf("from: got %q", v)
	}
	if v, ok := item["to"].(string); !ok || v != "<christoph@freiraum.xyz>" {
		t.Errorf("to: got %q", v)
	}
	if v, ok := item["subject"].(string); !ok || v != "asdf" {
		t.Errorf("subject: got %q", v)
	}
	// The rendered offset follows the host timezone, so assert the layout and the
	// instant instead of one host's spelling.
	if v, ok := item["date"].(string); !ok {
		t.Errorf("date: got %T, want string", item["date"])
	} else if got, err := time.Parse("2006-01-02 15:04:05-0700", v); err != nil {
		t.Errorf("date %q: %v", v, err)
	} else if want := time.Date(2018, 3, 23, 16, 6, 29, 0, time.UTC); !got.Equal(want) {
		t.Errorf("date: got %q = %v, want %v", v, got.UTC(), want)
	}
	if v, ok := item["text"].(string); !ok || v != " \r\n\r\n" {
		t.Errorf("text: got %q", v)
	}
	// The .msg branch must NOT emit text_html (matches Python _email .msg branch).
	if _, ok := item["text_html"]; ok {
		t.Error("text_html must be absent for .msg")
	}
	meta, ok := item["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("metadata missing or wrong type: %T", item["metadata"])
	}
	if v, ok := meta["message_id"].(string); !ok || v == "" {
		t.Errorf("metadata message_id: got %q", v)
	}
	// Empty in_reply_to mirrors extract_msg's None -> JSON null.
	if v, ok := meta["in_reply_to"]; ok && v != nil {
		t.Errorf("metadata in_reply_to: got %v, want nil", v)
	}
	if _, ok := meta["in_reply_to"]; !ok {
		t.Error("metadata in_reply_to key must be present")
	}
	// attachments are extracted by the .msg branch but deliberately dropped
	// from the final ParseResult (consumed by rechunkEmailAttachments;
	// buildPagesFromBytes keeps only text+doc_type_kwd). Verify the
	// high-level result no longer carries the heavy payload...
	if _, ok := item["attachments"]; ok {
		t.Error("attachments must be dropped from the final ParseResult")
	}
	// ...and verify the .msg branch still extracts them at the parse level.
	msgContent, err := parseMSG(data, []string{"from", "to", "cc", "bcc", "date", "subject", "body", "attachments", "metadata"})
	if err != nil {
		t.Fatalf("parseMSG: %v", err)
	}
	atts, ok := msgContent["attachments"].([]map[string]any)
	if !ok {
		t.Fatalf("parseMSG attachments missing or wrong type: %T", msgContent["attachments"])
	}
	if len(atts) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(atts))
	}
	if fn, _ := atts[0]["filename"].(string); fn != "5AAoPFgV-nJ965R7o-98C38840-4454-4750-9AEF-F53DB3E37548.jpg" {
		t.Errorf("filename = %q", fn)
	}
	if pl, _ := atts[0]["payload"].(string); len(pl) != 122784 {
		t.Errorf("payload length = %d, want 122784", len(pl))
	}
}

// TestEmailParser_MsgMetadataAlwaysPresent verifies the .msg branch emits
// metadata unconditionally (matching the Python contract) even when "metadata"
// is omitted from the configured fields.
func TestEmailParser_MsgMetadataAlwaysPresent(t *testing.T) {
	ctx := t.Context()
	data, err := os.ReadFile("testdata/sample.msg")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "subject"}, // "metadata" intentionally absent
	})

	result := p.ParseWithResult(ctx, "sample.msg", data)
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	item := result.JSON[0].ToMap()

	if _, ok := item["metadata"].(map[string]any); !ok {
		t.Fatalf("metadata must always be present for .msg, got %T", item["metadata"])
	}
	// Basic fields not in fields are dropped.
	for _, dropped := range []string{"to", "date", "body", "attachments"} {
		if _, ok := item[dropped]; ok {
			t.Errorf("%s should be dropped when not in fields", dropped)
		}
	}
}

// TestEmailParser_MsgTextOutputExcludesMetadata verifies the .msg text
// output: .msg content flows through the same flatten loop as .eml, so the
// unconditionally emitted metadata map stays out of the chunkable text
// (while remaining available in the JSON output) and the basic fields are
// still flattened.
func TestEmailParser_MsgTextOutputExcludesMetadata(t *testing.T) {
	ctx := t.Context()
	data, err := os.ReadFile("testdata/sample.msg")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	p := NewEmailParser() // json output; default fields
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "to", "cc", "bcc", "date", "subject", "body", "attachments", "metadata"},
	})
	result := p.ParseWithResult(ctx, "sample.msg", data)
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	if !result.Produced() {
		t.Fatalf("output = %t, want true", result.Produced())
	}
	if len(result.JSON) == 0 {
		t.Fatalf("expected non-empty JSON items")
	}

	// The json path no longer duplicates the flattened body into
	// result.Text; the searchable text lives in the JSON items instead
	// (the header text item from searchableEmailHeaders). Assert on the
	// concatenated item text so the test survives the json-path Text removal.
	var sb strings.Builder
	for _, it := range result.JSON {
		if txt, _ := it.ToMap()["text"].(string); txt != "" {
			sb.WriteString(txt)
			sb.WriteString("\n")
		}
	}
	joined := sb.String()
	if !strings.Contains(joined, "subject:asdf") {
		t.Errorf("json output missing subject in item text, got %q", joined)
	}
	if !strings.Contains(joined, "from:<christoph@freiraum.xyz>") {
		t.Errorf("json output missing from in item text, got %q", joined)
	}
	for _, leaked := range []string{"metadata", "message_id", "in_reply_to"} {
		if strings.Contains(joined, leaked) {
			t.Errorf("json item text must not contain %q, got %q", leaked, joined)
		}
	}
}

func TestEmailParser_BodyOnlySkipsAttachments(t *testing.T) {
	message := `MIME-Version: 1.0
Content-Type: multipart/mixed; boundary=parts

--parts
Content-Type: text/plain
Content-Disposition: attachment; filename=notes.txt

Text attachment
--parts
Content-Type: text/plain
Content-Disposition: attachment; filename=my notes.txt

Attachment with an unquoted name
--parts
Content-Type: text/html
Content-Disposition: attachment; filename=notes.html

<p>HTML attachment</p>
--parts
Content-Type: multipart/alternative; boundary=alt
Content-Disposition: attachment

--alt
Content-Type: text/plain

Attached alternative
--alt--
--parts
Content-Type: text/plain
Content-Disposition: inline

Message body
--parts
Content-Type: text/html

<p>Message body</p>
--parts--
`
	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{"fields": []string{"body"}})
	res := p.ParseWithResult(t.Context(), "message.eml", []byte(strings.ReplaceAll(message, "\n", "\r\n")))
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if len(res.JSON) != 1 {
		t.Fatalf("got %d items, want only the message body", len(res.JSON))
	}
	body := res.JSON[0].ToMap()
	if body["text"] != "Message body" || body["text_html"] != "<p>Message body</p>" {
		t.Fatalf("text = %q, text_html = %q", body["text"], body["text_html"])
	}
}

func TestEmailParser_Base64Attachment(t *testing.T) {
	ctx := t.Context()
	attachmentContent := "Hello! This is the decoded content of the attachment."
	encoded := base64.StdEncoding.EncodeToString([]byte(attachmentContent))
	// MIME ignores whitespace and other characters outside the base64 alphabet.
	if len(encoded) > 20 {
		encoded = encoded[:20] + " \r\n\t!" + encoded[20:]
	}

	boundary := "attachboundary"
	raw := strings.Join([]string{
		"From: sender@test.com",
		"To: receiver@test.com",
		"Subject: Base64 Attachment Test",
		"Content-Type: multipart/mixed; boundary=" + boundary,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Body text here.",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"Content-Disposition: attachment; filename=\"test.txt\"",
		"Content-Transfer-Encoding: base64",
		"",
		encoded,
		"--" + boundary + "--",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "body", "attachments"},
	})

	result := p.ParseWithResult(ctx, "test.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	item := result.JSON[0].ToMap()

	// attachments are dropped from the final ParseResult (consumed by
	// rechunk, then deleted); verify the high-level result is clean...
	if _, ok := item["attachments"]; ok {
		t.Error("attachments must be dropped from the final ParseResult")
	}
	// ...and verify the .eml branch still decodes the base64 attachment.
	eml := mustParseEML(t, bytes.NewReader([]byte(raw)), []string{"from", "body", "attachments"})
	atts, ok := eml["attachments"].([]map[string]any)
	if !ok {
		t.Fatalf("attachments missing or wrong type: %T", eml["attachments"])
	}
	if len(atts) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(atts))
	}
	payload, ok := atts[0]["payload"].(string)
	if !ok {
		t.Fatalf("payload missing or wrong type: %T", atts[0]["payload"])
	}
	if payload != attachmentContent {
		t.Errorf("attachment payload = %q, want %q (should be decoded from base64, not raw base64)", payload, attachmentContent)
	}
	if fn, _ := atts[0]["filename"].(string); fn != "test.txt" {
		t.Errorf("filename = %q, want test.txt", fn)
	}
}

func TestEmailParser_HTMLAttachmentDoesNotCacheMedia(t *testing.T) {
	const boundary = "html-media-boundary"
	attachment := `<html><body><p>Embedded figure</p><img alt="attachment image" src="` +
		htmlMediaDataURI + `"></body></html>`
	raw := strings.Join([]string{
		"From: sender@test.com",
		"To: receiver@test.com",
		"Subject: HTML attachment",
		"Content-Type: multipart/mixed; boundary=" + boundary,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Outer body.",
		"--" + boundary,
		"Content-Type: text/html; charset=utf-8; name=\"embedded.html\"",
		"Content-Disposition: attachment; filename=\"embedded.html\"",
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte(attachment)),
		"--" + boundary + "--",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "body", "attachments"},
	})
	ctx, cache := recordingMediaContext()
	result := p.ParseWithResult(ctx, "message.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("ParseWithResult: %v", result.Err)
	}
	if cache.putCalls != 0 {
		t.Fatalf("unexpected media cache writes = %d", cache.putCalls)
	}
}

func TestEmailParser_Base64AttachmentInMixedMultipart(t *testing.T) {
	ctx := t.Context()
	// Simulates the original test email structure:
	// multipart/mixed → multipart/alternative (text/plain + text/html) + base64 attachment
	innerBoundary := "inneralt"
	outerBoundary := "outermixed"
	attachmentContent := "<html><body><h1>Bookmarks</h1><p>Test data</p></body></html>"
	encoded := base64.StdEncoding.EncodeToString([]byte(attachmentContent))
	// Simulate MIME line-wrapping (typically 76 chars per line).
	if len(encoded) > 20 {
		encoded = encoded[:20] + "\r\n" + encoded[20:]
	}

	raw := strings.Join([]string{
		"From: sender@test.com",
		"To: receiver@test.com",
		"Subject: Mixed Multipart Test",
		"Content-Type: multipart/mixed; boundary=" + outerBoundary,
		"",
		"--" + outerBoundary,
		"Content-Type: multipart/alternative; boundary=" + innerBoundary,
		"",
		"--" + innerBoundary,
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Plain text body.",
		"--" + innerBoundary,
		"Content-Type: text/html; charset=utf-8",
		"",
		"<p>HTML body.</p>",
		"--" + innerBoundary + "--",
		"--" + outerBoundary,
		"Content-Type: text/html; charset=utf-8",
		"Content-Disposition: attachment; filename=\"bookmarks.html\"",
		"Content-Transfer-Encoding: base64",
		"",
		encoded,
		"--" + outerBoundary + "--",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "body", "attachments"},
	})

	result := p.ParseWithResult(ctx, "test.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	item := result.JSON[0].ToMap()

	// Verify body text was extracted from nested multipart/alternative
	if v, ok := item["text"].(string); !ok || !strings.Contains(v, "Plain text body") {
		t.Errorf("text: got %q, want to contain 'Plain text body'", v)
	}
	if v, ok := item["text_html"].(string); !ok || !strings.Contains(v, "HTML body") {
		t.Errorf("text_html: got %q, want to contain 'HTML body'", v)
	}

	// attachments are dropped from the final ParseResult; verify the
	// high-level result is clean...
	if _, ok := item["attachments"]; ok {
		t.Error("attachments must be dropped from the final ParseResult")
	}
	// ...and verify the .eml branch still decodes the base64 attachment.
	eml := mustParseEML(t, bytes.NewReader([]byte(raw)), []string{"from", "body", "attachments"})
	atts, ok := eml["attachments"].([]map[string]any)
	if !ok || len(atts) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(atts))
	}
	payload, _ := atts[0]["payload"].(string)
	if payload != attachmentContent {
		t.Errorf("attachment payload = %q, want %q (should be decoded from base64)", payload, attachmentContent)
	}
}

func TestEmailParser_Multipart(t *testing.T) {
	ctx := t.Context()
	boundary := "boundary123"
	raw := strings.Join([]string{
		"From: multipart@test.com",
		"To: receiver@test.com",
		"Subject: Multipart Test",
		"Content-Type: multipart/alternative; boundary=" + boundary,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Plain text body.",
		"--" + boundary,
		"Content-Type: text/html; charset=utf-8",
		"",
		"<p>HTML body.</p>",
		"--" + boundary + "--",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "body"},
	})

	result := p.ParseWithResult(ctx, "test.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	item := result.JSON[0].ToMap()
	if v, ok := item["text"].(string); !ok || !strings.Contains(v, "Plain text body") {
		t.Errorf("text: got %q", v)
	}
	if v, ok := item["text_html"].(string); !ok || !strings.Contains(v, "HTML body") {
		t.Errorf("text_html: got %q", v)
	}
}

// TestEmailParser_MetadataAlwaysPresent aligns Go with the Python flow parser
// contract: metadata is emitted unconditionally and every non-basic header is
// collected into it, even when "metadata" is NOT listed in fields.
func TestEmailParser_MetadataAlwaysPresent(t *testing.T) {
	ctx := t.Context()
	raw := strings.Join([]string{
		"From: sender@example.com",
		"To: recipient@example.com",
		"Cc: cc@example.com",
		"Date: Mon, 07 Jul 2025 10:00:00 +0000",
		"Subject: Test Email",
		"Message-ID: <abc@def.example>",
		"X-Custom-Header: custom-value",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"This is the body of the test email.",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		// Note: "metadata" is intentionally NOT in fields.
		"fields": []string{"from", "subject", "body"},
	})

	result := p.ParseWithResult(ctx, "test.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	item := result.JSON[0].ToMap()

	// metadata must exist even though it is not in fields (Python contract).
	meta, ok := item["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("metadata missing or wrong type (must always be present): %T", item["metadata"])
	}
	if v, ok := meta["x-custom-header"].(string); !ok || v != "custom-value" {
		t.Errorf("metadata x-custom-header: got %q", v)
	}
	if v, ok := meta["message-id"].(string); !ok || v != "<abc@def.example>" {
		t.Errorf("metadata message-id: got %q", v)
	}
	if v, ok := meta["content-type"].(string); !ok || !strings.Contains(v, "text/plain") {
		t.Errorf("metadata content-type: got %q", v)
	}

	// Basic fields requested in fields appear at top level.
	if v, ok := item["from"].(string); !ok || v != "sender@example.com" {
		t.Errorf("from: got %q", v)
	}
	if v, ok := item["subject"].(string); !ok || v != "Test Email" {
		t.Errorf("subject: got %q", v)
	}

	// Basic fields NOT in fields are dropped (neither top-level nor metadata).
	for _, dropped := range []string{"to", "cc", "date"} {
		if _, ok := item[dropped]; ok {
			t.Errorf("%s should be dropped when not in fields, but was present", dropped)
		}
		if _, ok := meta[dropped]; ok {
			t.Errorf("%s should not leak into metadata when not in fields", dropped)
		}
	}
}

// TestEmailParser_TextHTMLAlwaysPresent aligns Go with the Python flow parser
// contract: text and text_html are always emitted (empty string when the part
// is missing), not omitted when empty.
func TestEmailParser_TextHTMLAlwaysPresent(t *testing.T) {
	ctx := t.Context()
	raw := strings.Join([]string{
		"From: sender@example.com",
		"To: recipient@example.com",
		"Subject: Plain only",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Plain body, no html part.",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "body"},
	})

	result := p.ParseWithResult(ctx, "test.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	item := result.JSON[0].ToMap()

	if v, ok := item["text"].(string); !ok || !strings.Contains(v, "Plain body") {
		t.Errorf("text: got %q", v)
	}
	// text_html must be present (empty) for a plain-text email.
	v, ok := item["text_html"].(string)
	if !ok {
		t.Fatalf("text_html should always be present (even empty), got %T", item["text_html"])
	}
	if v != "" {
		t.Errorf("text_html: expected empty for plain-text email, got %q", v)
	}
}

// TestEmailParser_AttachmentsWithoutBody aligns Go with the Python flow
// parser contract: attachments are extracted whenever "attachments" is in
// fields, independently of whether "body" is requested. The Python _email
// attachment block is separate from the body block, so a config that selects
// only attachments must still yield them. Previously Go silently returned an
// empty list because attachment extraction was coupled to the body branch
// (the "else if needAttachments" fallback set an empty slice instead of
// walking the message).
// TestEmailParser_AttachmentSearchableJSON verifies the user-oriented
// behaviour: an email attachment is re-parsed by its file extension and its
// content becomes a retrievable chunk in the SAME document (mirrors Python
// legacy rag/app/email.py naive_chunk). The attachment text must appear as a
// separate JSON item, while the email body stays on the main item.
func TestEmailParser_AttachmentSearchableJSON(t *testing.T) {
	ctx := t.Context()
	attachmentContent := "QUOTE: the quick brown fox jumps over the lazy dog."
	encoded := base64.StdEncoding.EncodeToString([]byte(attachmentContent))
	boundary := "attachboundary"
	raw := strings.Join([]string{
		"From: sender@test.com",
		"To: receiver@test.com",
		"Subject: Attachment Test",
		"Content-Type: multipart/mixed; boundary=" + boundary,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Email body text.",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"Content-Disposition: attachment; filename=\"note.txt\"",
		"Content-Transfer-Encoding: base64",
		"",
		encoded,
		"--" + boundary + "--",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "body", "attachments"},
	})

	result := p.ParseWithResult(ctx, "test.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}

	// Body must remain on the main item.
	if v, ok := result.JSON[0].ToMap()["text"].(string); !ok || !strings.Contains(v, "Email body text") {
		t.Errorf("body missing on main item: %v", result.JSON[0].ToMap()["text"])
	}

	// Attachment text must appear as a separate retrievable JSON item.
	found := false
	for _, it := range ItemsToMaps(result.JSON) {
		if txt, ok := it["text"].(string); ok && strings.Contains(txt, "quick brown fox") {
			found = true
		}
	}
	if !found {
		t.Errorf("attachment text not found in JSON output:\n%#v", result.JSON)
	}
}

// TestEmailParser_AttachmentEmptyPayloadSkipped verifies error isolation:
// an attachment with an empty payload (the legacy .msg nested-attachment
// case, where gomsg exposes no raw bytes) is skipped without breaking the
// email, and a valid sibling attachment is still re-chunked.
func TestEmailParser_AttachmentEmptyPayloadSkipped(t *testing.T) {
	ctx := t.Context()
	validContent := "VALID attachment payload"
	validEncoded := base64.StdEncoding.EncodeToString([]byte(validContent))
	boundary := "mixedbound"
	raw := strings.Join([]string{
		"From: sender@test.com",
		"To: receiver@test.com",
		"Subject: Empty Payload",
		"Content-Type: multipart/mixed; boundary=" + boundary,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Hello body.",
		"--" + boundary,
		"Content-Type: application/octet-stream; name=\"empty.bin\"",
		"Content-Disposition: attachment; filename=\"empty.bin\"",
		"Content-Transfer-Encoding: base64",
		"",
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"Content-Disposition: attachment; filename=\"valid.txt\"",
		"Content-Transfer-Encoding: base64",
		"",
		validEncoded,
		"--" + boundary + "--",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "body", "attachments"},
	})

	result := p.ParseWithResult(ctx, "test.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("email must not fail on empty-payload attachment: %v", result.Err)
	}

	found := false
	for _, it := range ItemsToMaps(result.JSON) {
		if txt, ok := it["text"].(string); ok && strings.Contains(txt, "VALID attachment payload") {
			found = true
		}
	}
	if !found {
		t.Errorf("valid attachment text not found despite empty-payload sibling: %#v", result.JSON)
	}
}

// TestEmailParser_AttachmentUnknownExtSkipped verifies that an attachment
// with an unrecognized extension is skipped (no parser available) while a
// valid sibling attachment is still re-chunked. Mirrors the legacy email.py
// behaviour, which only re-chunks known file types.
func TestEmailParser_AttachmentUnknownExtSkipped(t *testing.T) {
	ctx := t.Context()
	validContent := "KNOWN attachment payload"
	validEncoded := base64.StdEncoding.EncodeToString([]byte(validContent))
	boundary := "mixedbound"
	raw := strings.Join([]string{
		"From: sender@test.com",
		"To: receiver@test.com",
		"Subject: Unknown Ext",
		"Content-Type: multipart/mixed; boundary=" + boundary,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Hello body.",
		"--" + boundary,
		"Content-Type: application/octet-stream; name=\"data.xyz\"",
		"Content-Disposition: attachment; filename=\"data.xyz\"",
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte("opaque bytes")),
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"Content-Disposition: attachment; filename=\"known.txt\"",
		"Content-Transfer-Encoding: base64",
		"",
		validEncoded,
		"--" + boundary + "--",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "body", "attachments"},
	})

	result := p.ParseWithResult(ctx, "test.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("email must not fail on unknown-extension attachment: %v", result.Err)
	}

	found := false
	for _, it := range ItemsToMaps(result.JSON) {
		if txt, ok := it["text"].(string); ok && strings.Contains(txt, "KNOWN attachment payload") {
			found = true
		}
	}
	if !found {
		t.Errorf("known attachment text not found despite unknown-ext sibling: %#v", result.JSON)
	}
}

func TestEmailParser_AttachmentsWithoutBody(t *testing.T) {
	ctx := t.Context()
	attachmentContent := "SECRET attachment payload"
	encoded := base64.StdEncoding.EncodeToString([]byte(attachmentContent))
	boundary := "mixedbound"
	raw := strings.Join([]string{
		"From: sender@test.com",
		"To: receiver@test.com",
		"Subject: Attach Test",
		"Content-Type: multipart/mixed; boundary=" + boundary,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Hello body.",
		"--" + boundary,
		"Content-Type: application/octet-stream; name=\"a.txt\"",
		"Content-Disposition: attachment; filename=\"a.txt\"",
		"Content-Transfer-Encoding: base64",
		"",
		encoded,
		"--" + boundary + "--",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		// NOTE: "body" is intentionally NOT in fields.
		"fields": []string{"from", "attachments"},
	})

	result := p.ParseWithResult(ctx, "test.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}
	item := result.JSON[0].ToMap()

	// text/text_html must be absent (gated by "body"), matching Python.
	if _, ok := item["text"]; ok {
		t.Error("text should be absent when body not in fields")
	}
	if _, ok := item["text_html"]; ok {
		t.Error("text_html should be absent when body not in fields")
	}

	// attachments are dropped from the final ParseResult (consumed by
	// rechunk, then deleted); verify the high-level result is clean...
	if _, ok := item["attachments"]; ok {
		t.Error("attachments must be dropped from the final ParseResult")
	}
	// ...and verify the .eml branch still extracts them even without body.
	eml := mustParseEML(t, bytes.NewReader([]byte(raw)), []string{"from", "attachments"})
	atts, ok := eml["attachments"].([]map[string]any)
	if !ok {
		t.Fatalf("attachments missing or wrong type: %T", eml["attachments"])
	}
	if len(atts) != 1 {
		t.Fatalf("expected 1 attachment without body, got %d (bug: attachments silently dropped)", len(atts))
	}
	if fn, _ := atts[0]["filename"].(string); fn != "a.txt" {
		t.Errorf("filename = %q, want a.txt", fn)
	}
	if pl, _ := atts[0]["payload"].(string); pl != attachmentContent {
		t.Errorf("payload = %q, want %q", pl, attachmentContent)
	}
}

// TestEmailParser_NestedEMLAttachmentRechunk locks the regression where a
// nested .eml attachment was re-chunked with an UNCONFIGURED EmailParser
// (fields == nil), so parseEML emitted only metadata and the text path indexed
// "metadata:{...}" garbage. The nested email must instead be parsed with the
// top-level field configuration (including "body") so its body becomes the
// indexed text. The outer email's own metadata flattening is expected; the
// nested email must NOT contribute a second "metadata:{" segment.
func TestEmailParser_NestedEMLAttachmentRechunk(t *testing.T) {
	ctx := t.Context()

	innerRaw := strings.Join([]string{
		"From: inner@x.com",
		"To: outer@y.com",
		"Subject: inner",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"INNER BODY SECRET",
	}, "\r\n")

	boundary := "outerbound"
	raw := strings.Join([]string{
		"From: outer@y.com",
		"To: someone@z.com",
		"Subject: outer",
		"MIME-Version: 1.0",
		"Content-Type: multipart/mixed; boundary=" + boundary,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"",
		"OUTER BODY VISIBLE",
		"--" + boundary,
		"Content-Type: message/rfc822",
		"Content-Disposition: attachment; filename=\"inner.eml\"",
		"",
		innerRaw,
		"--" + boundary + "--",
	}, "\r\n")

	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "to", "subject", "body", "attachments", "metadata"},
	})

	result := p.ParseWithResult(ctx, "outer.eml", []byte(raw))
	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}

	// Collect all indexed text across JSON items.
	var indexed strings.Builder
	for _, it := range ItemsToMaps(result.JSON) {
		if txt, ok := it["text"].(string); ok {
			indexed.WriteString(txt)
			indexed.WriteString("\n")
		}
	}

	// The nested email body must be retrievable.
	if !strings.Contains(indexed.String(), "INNER BODY SECRET") {
		t.Errorf("nested body not indexed: %q", indexed.String())
	}
	if !strings.Contains(indexed.String(), "OUTER BODY VISIBLE") {
		t.Errorf("outer body missing: %q", indexed.String())
	}

	// The nested email must be a distinct, clean item, carrying no metadata
	// key (the old bug leaked a "metadata:{...}" string as its text).
	found := false
	for _, it := range ItemsToMaps(result.JSON) {
		if txt, ok := it["text"].(string); ok && strings.Contains(txt, "INNER BODY SECRET") {
			found = true
			if _, hasMeta := it["metadata"]; hasMeta {
				t.Errorf("nested item must not carry metadata key: %#v", it)
			}
		}
	}
	if !found {
		t.Errorf("nested body not found as separate item: %#v", result.JSON)
	}
}

// TestEmailParser_RechunkAttachmentTextPath exercises rechunkEmailAttachments
// directly with the {filename, payload} attachment shape that both .eml and
// .msg parsing feed into it. It verifies text attachments are indexed while
// binary (VISUAL) attachments are skipped, and that binary payloads never leak
// into the indexed text.
func TestEmailParser_RechunkAttachmentTextPath(t *testing.T) {
	ctx := t.Context()
	content := map[string]any{
		"attachments": []map[string]any{
			{"filename": "note.txt", "payload": "hello from attachment"},
			{"filename": "pic.jpg", "payload": "<binary bytes>"},
			{"filename": "notice.eml", "payload": "Content-Type: text/html; charset=utf-8\r\n\r\n" +
				`<table><tr><th>Depot</th></tr><tr><td>Hangzhou</td></tr></table>`},
		},
	}

	p := NewEmailParser()
	extra, err := p.rechunkEmailAttachments(ctx, content, 0)
	if err != nil {
		t.Fatal(err)
	}

	if len(extra) != 2 {
		t.Fatalf("expected text and table attachment items, got %d: %#v", len(extra), extra)
	}
	if v, _ := extra[0]["text"].(string); v != "hello from attachment" {
		t.Errorf("text = %q, want hello from attachment", v)
	}
	table, ok := DocItemFromMap(extra[1]).(TableItem)
	if !ok || table.Table == nil || len(table.Table.Grid) != 2 || table.Table.Grid[1][0].Text != "Hangzhou" {
		t.Errorf("nested HTML email table was lost: %#v", extra[1])
	}
	// Binary attachments must not appear in searchable items.
	for _, item := range extra {
		if s, _ := item["text"].(string); strings.Contains(s, "<binary bytes>") {
			t.Errorf("binary payload leaked into indexed text: %q", s)
		}
	}
}

// TestFormatMsgDate verifies the .msg date rendering: a zero time (date
// missing from the .msg) maps to nil (JSON null, matching extract_msg's
// None) instead of a bogus sentinel like "0001-01-01 00:00:00+0000".
func TestFormatMsgDate(t *testing.T) {
	if got := formatMsgDate(time.Time{}); got != nil {
		t.Errorf("zero date should map to nil, got %#v", got)
	}
	got := formatMsgDate(time.Date(2018, 3, 24, 0, 6, 29, 0, time.FixedZone("CST", 8*3600)))
	if got != "2018-03-24 00:06:29+0800" {
		t.Errorf("formatted date = %q, want 2018-03-24 00:06:29+0800", got)
	}
}

// TestRechunkEmailAttachments_ContextCancelled verifies that an already
// cancelled context short-circuits re-chunking instead of re-parsing
// attachments (mirrors the cancellation check CodeRabbit flagged).
func TestRechunkEmailAttachments_ContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // task already aborted
	content := map[string]any{
		"attachments": []map[string]any{
			{"filename": "note.txt", "payload": "must not be re-chunked"},
		},
	}
	extra, err := NewEmailParser().rechunkEmailAttachments(ctx, content, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(extra) != 0 {
		t.Errorf("cancelled context should short-circuit re-chunk: extra=%#v", extra)
	}
}

// TestRecoverParse_IsolatesPanic verifies that a panic from an untrusted
// attachment parser is converted into a zero ParseResult with panicked=true
// and does NOT propagate out of recoverParse (so a single bad attachment can
// be skipped instead of failing the whole email).
func TestRecoverParse_IsolatesPanic(t *testing.T) {
	res, panicked := recoverParse(func() ParseResult {
		panic("boom")
	})
	if !panicked {
		t.Error("expected panicked=true")
	}
	if res.Err != nil || res.JSON != nil {
		t.Errorf("panic should yield a zero ParseResult, got %#v", res)
	}
}

// TestRecoverParse_PassesThrough verifies a normal parser result is returned
// unchanged with panicked=false.
func TestRecoverParse_PassesThrough(t *testing.T) {
	want := ParseResult{JSON: []DocItem{NewTextJSONItem("hello")}}
	res, panicked := recoverParse(func() ParseResult {
		return want
	})
	if panicked {
		t.Error("expected panicked=false for a normal result")
	}
	if txt, ok := res.JSON[0].ToMap()["text"].(string); !ok || txt != "hello" {
		t.Errorf("result not passed through: %#v", res)
	}
}

// TestEmailParser_RechunkPrefersRaw verifies that rechunkEmailAttachments
// re-parses the byte-exact "raw" bytes when present, rather than the
// charset-decoded "payload". The fallback (no "raw") still uses "payload".
func TestEmailParser_RechunkPrefersRaw(t *testing.T) {
	ctx := t.Context()
	p := NewEmailParser()

	withRaw, err := p.rechunkEmailAttachments(ctx, map[string]any{
		"attachments": []map[string]any{
			{"filename": "note.txt", "payload": "WORLD", "raw": "HELLO"},
		},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(withRaw) != 1 || withRaw[0]["text"] != "HELLO" {
		t.Fatalf("raw not preferred: extra=%#v", withRaw)
	}

	fallback, err := p.rechunkEmailAttachments(ctx, map[string]any{
		"attachments": []map[string]any{
			{"filename": "note.txt", "payload": "WORLD"},
		},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(fallback) != 1 || fallback[0]["text"] != "WORLD" {
		t.Fatalf("payload fallback broken: extra=%#v", fallback)
	}
}

// TestReadMailBody_AttachmentPreservesRaw verifies that .eml attachment
// collection stores the byte-exact decoded-CTE bytes under "raw" alongside the
// charset-decoded "payload". Declaring charset=gbk makes decodeMailPayload
// decode GBK bytes to a UTF-8 string, so the two differ — re-chunk relies on
// "raw" to avoid silently corrupting the attachment.
func TestReadMailBody_AttachmentPreservesRaw(t *testing.T) {
	// GBK-encoded "中文" (中=0xD6D0, 文=0xCEC4).
	gbk := []byte{0xD6, 0xD0, 0xCE, 0xC4}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	bp, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"text/plain"}})
	bp.Write([]byte("body"))
	ap, _ := mw.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"application/octet-stream; charset=gbk"},
		"Content-Disposition":       {`attachment; filename="x.bin"`},
		"Content-Transfer-Encoding": {"base64"},
	})
	ap.Write([]byte(base64.StdEncoding.EncodeToString(gbk)))
	mw.Close()

	_, attachments := readMailBody(strings.NewReader(buf.String()), "multipart/mixed; boundary="+mw.Boundary(), "", true)
	if len(attachments) != 1 {
		t.Fatalf("expected 1 attachment, got %d: %#v", len(attachments), attachments)
	}
	att := attachments[0]
	if raw, _ := att["raw"].(string); raw != string(gbk) {
		t.Errorf("raw = %q, want byte-exact %q", raw, string(gbk))
	}
	if payload, _ := att["payload"].(string); payload != "中文" {
		t.Errorf("payload = %q, want 中文 (charset-decoded)", payload)
	}
}

// TestDecodeHeaderWord_Charsets verifies the charset routing behind RFC 2047
// encoded-word decoding. The "gb2312" label must decode plain 8-bit
// GB2312/GBK bytes — not HZ escape sequences — because real-world mail
// labeled gb2312 carries plain bytes. HZ decoding stays available under its
// own "hz-gb-2312" label. An unsupported charset leaves the value untouched.
func TestDecodeHeaderWord_Charsets(t *testing.T) {
	encodedWord := func(charset string, raw []byte) string {
		return "=?" + charset + "?B?" + base64.StdEncoding.EncodeToString(raw) + "?="
	}

	tests := []struct {
		name   string
		header string
		want   string
	}{
		{"gb2312 label decodes plain GB2312 bytes", encodedWord("gb2312", []byte{0xD6, 0xD0, 0xCE, 0xC4}), "中文"},
		{"gbk", encodedWord("gbk", []byte{0xD6, 0xD0, 0xCE, 0xC4}), "中文"},
		{"gb18030", encodedWord("gb18030", []byte{0xD6, 0xD0, 0xCE, 0xC4}), "中文"},
		{"big5", encodedWord("big5", []byte{0xA4, 0xA4, 0xA4, 0xE5}), "中文"},
		{"shift_jis", encodedWord("shift_jis", []byte{0x93, 0xFA, 0x96, 0x7B}), "日本"},
		{"euc-kr", encodedWord("euc-kr", []byte{0xC7, 0xD1, 0xB1, 0xB9}), "한국"},
		// Code page 949 labels; 0x8C 0x63 is "똠", which strict EUC-KR lacks.
		{"cp949", encodedWord("cp949", []byte{0x8C, 0x63, 0xB9, 0xE6}), "똠방"},
		{"ms949", encodedWord("ms949", []byte{0xC7, 0xD1, 0xB1, 0xB9}), "한국"},
		{"x-windows-949", encodedWord("x-windows-949", []byte{0xC7, 0xD1, 0xB1, 0xB9}), "한국"},
		{"iso-8859-1", encodedWord("iso-8859-1", []byte{'c', 'a', 'f', 0xE9}), "café"},
		{"hz-gb-2312 keeps HZ escape decoding", encodedWord("hz-gb-2312", []byte("~{VPND~}")), "中文"},
		// -- Outlook labels Western European subjects windows-1252, usually Q-encoded --
		{"windows-1252", "=?Windows-1252?Q?Caf=E9_=93menu=94_=96_10_=80?=", "Café “menu” – 10 €"},
		{"iso-8859-1 label reads Windows-1252 punctuation", encodedWord("iso-8859-1", []byte{0x93, 'Q', 'u', 'o', 't', 'e', 'd', 0x94}), "“Quoted”"},
		{"latin1", encodedWord("latin1", []byte{0x85, 'f', 'r', 'i', 'a', 'n', 'd'}), "…friand"},
		{"iso-8859-2", encodedWord("iso-8859-2", []byte{'Z', 'a', 0xBF, 0xF3, 0xB3, 0xE6}), "Zażółć"},
		{"iso-8859-15", encodedWord("iso-8859-15", []byte{'1', '0', ' ', 0xA4}), "10 €"},
		{"koi8-r", encodedWord("koi8-r", []byte{0xF0, 0xD2, 0xC9, 0xD7, 0xC5, 0xD4}), "Привет"},
		{"windows-1251", encodedWord("windows-1251", []byte{0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2}), "Привет"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := decodeHeaderWord(tt.header); got != tt.want {
				t.Errorf("decodeHeaderWord(%q) = %q, want %q", tt.header, got, tt.want)
			}
		})
	}

	unsupported := encodedWord("x-unsupported-charset", []byte{0x01, 0x02})
	if got := decodeHeaderWord(unsupported); got != unsupported {
		t.Errorf("unsupported charset: decodeHeaderWord(%q) = %q, want value untouched", unsupported, got)
	}
}

// TestParseEML_GB2312EncodedSubject is the end-to-end regression for the
// charset fix: a subject labeled gb2312 carrying plain 8-bit bytes must
// arrive decoded, not as the raw "=?gb2312?B?...?=" blob.
func TestParseEML_GB2312EncodedSubject(t *testing.T) {
	raw := strings.Join([]string{
		"From: sender@example.com",
		"Subject: =?gb2312?B?" + base64.StdEncoding.EncodeToString([]byte{0xD6, 0xD0, 0xCE, 0xC4}) + "?=",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"body",
	}, "\r\n")

	content := mustParseEML(t, strings.NewReader(raw), []string{"subject"})
	if content["subject"] != "中文" {
		t.Errorf("subject = %q, want 中文", content["subject"])
	}
}

// eucKR encodes s in EUC-KR / code page 949, the way an older Korean mail
// client writes raw 8-bit header text.
func eucKR(t *testing.T, s string) string {
	t.Helper()
	b, err := korean.EUCKR.NewEncoder().Bytes([]byte(s))
	if err != nil {
		t.Fatalf("encode %q: %v", s, err)
	}
	return string(b)
}

// TestParseEML_RawEightBitHeadersUseMessageCharset covers headers written as
// raw 8-bit bytes in the message charset instead of as RFC 2047
// encoded-words. They used to reach the fields as invalid UTF-8.
func TestParseEML_RawEightBitHeadersUseMessageCharset(t *testing.T) {
	raw := strings.Join([]string{
		"From: " + eucKR(t, "홍길동") + " <hong@example.com>",
		"To: " + eucKR(t, "김똠방") + " <kim@example.com>",
		"Subject: " + eucKR(t, "회의 안내"),
		"X-Mailer: " + eucKR(t, "사내 메일"),
		"Content-Type: text/plain; charset=euc-kr",
		"",
		eucKR(t, "회의록 작성 안내드립니다."),
	}, "\r\n")

	content := mustParseEML(t, strings.NewReader(raw), []string{"from", "to", "subject", "body"})
	for field, want := range map[string]string{
		"from":    "홍길동 <hong@example.com>",
		"to":      "김똠방 <kim@example.com>",
		"subject": "회의 안내",
		"text":    "회의록 작성 안내드립니다.",
	} {
		if content[field] != want {
			t.Errorf("%s = %q, want %q", field, content[field], want)
		}
	}
	if meta, _ := content["metadata"].(map[string]any); meta["x-mailer"] != "사내 메일" {
		t.Errorf("metadata x-mailer = %q, want 사내 메일", meta["x-mailer"])
	}
}

// TestParseEML_RawEightBitHeadersKeepEncodedWords covers a raw 8-bit header
// that also holds an encoded-word, in a charset that is not ASCII-compatible:
// only the raw text is converted, so the encoded-word still decodes.
func TestParseEML_RawEightBitHeadersKeepEncodedWords(t *testing.T) {
	utf16le := func(s string) string {
		var b strings.Builder
		for _, r := range utf16.Encode([]rune(s)) {
			b.WriteByte(byte(r))
			b.WriteByte(byte(r >> 8))
		}
		return b.String()
	}
	raw := strings.Join([]string{
		"From: hong@example.com",
		"Subject: " + utf16le("안녕 ") + "=?utf-8?Q?Hi?=  =?utf-8?Q?There?=",
		"Content-Type: text/plain; charset=utf-16le",
		"",
		utf16le("본문"),
	}, "\r\n")

	content := mustParseEML(t, strings.NewReader(raw), []string{"subject"})
	if want := "안녕 HiThere"; content["subject"] != want {
		t.Errorf("subject = %q, want %q", content["subject"], want)
	}

	// A malformed encoded-word holding a raw 8-bit byte is converted with the
	// text around it, so the result is valid UTF-8.
	if got := decodeRawHeaderSpans("caf\xe9 =?utf-8?Q?\xe9?=", "windows-1252"); got != "café =?utf-8?Q?é?=" {
		t.Errorf("decodeRawHeaderSpans = %q, want %q", got, "café =?utf-8?Q?é?=")
	}

	// A header with only raw text is converted whole.
	if got := decodeRawHeaderSpans(eucKR(t, "회의 안내"), "euc-kr"); got != "회의 안내" {
		t.Errorf("decodeRawHeaderSpans = %q, want 회의 안내", got)
	}
}

// TestParseEML_RawEightBitHeadersUsePartCharset covers the usual HTML mail
// shape, where only the parts of a multipart/alternative declare a charset:
// the raw header is decoded with the first declared part charset, and the
// body parts are still read after the headers buffered the body.
func TestParseEML_RawEightBitHeadersUsePartCharset(t *testing.T) {
	raw := strings.Join([]string{
		"From: hong@example.com",
		"Subject: " + eucKR(t, "결재 요청") + " =?utf-8?B?" + base64.StdEncoding.EncodeToString([]byte("(긴급)")) + "?=",
		"MIME-Version: 1.0",
		`Content-Type: multipart/alternative; boundary="b1"`,
		"",
		"--b1",
		"Content-Type: text/plain; charset=ks_c_5601-1987",
		"",
		eucKR(t, "품의서를 확인해 주세요."),
		"--b1",
		"Content-Type: text/html; charset=ks_c_5601-1987",
		"",
		"<p>" + eucKR(t, "품의서를 확인해 주세요.") + "</p>",
		"--b1--",
		"",
	}, "\r\n")

	content := mustParseEML(t, strings.NewReader(raw), []string{"subject", "body"})
	if content["subject"] != "결재 요청 (긴급)" {
		t.Errorf("subject = %q, want 결재 요청 (긴급)", content["subject"])
	}
	if text, _ := content["text"].(string); !strings.Contains(text, "품의서를 확인해 주세요.") {
		t.Errorf("text = %q, want it to contain 품의서를 확인해 주세요.", text)
	}
}

// TestDeclaredMessageCharset pins where the header charset comes from.
func TestDeclaredMessageCharset(t *testing.T) {
	nested := strings.Join([]string{
		"--outer",
		`Content-Type: multipart/alternative; boundary="inner"`,
		"",
		"--inner",
		"Content-Type: text/plain; charset=big5",
		"",
		"x",
		"--inner--",
		"--outer",
		"Content-Type: text/plain; charset=gbk",
		"",
		"y",
		"--outer--",
		"",
	}, "\r\n")
	for _, tc := range []struct{ name, contentType, body, want string }{
		{"top-level charset", "text/plain; charset=euc-kr", "", "euc-kr"},
		{"first part in depth-first order", `multipart/mixed; boundary="outer"`, nested, "big5"},
		{"nothing declared", "text/plain", "", ""},
		{"no content type", "", "", ""},
	} {
		if got := declaredMessageCharset(tc.contentType, strings.NewReader(tc.body)); got != tc.want {
			t.Errorf("%s: declaredMessageCharset = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// countingReader counts the bytes read from it.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// TestDeclaredMessageCharset_ReadsOnlyWhatItNeeds pins that finding the
// header charset does not read the whole body: nothing when the Content-Type
// declares one, and nothing past the first part that declares one.
func TestDeclaredMessageCharset_ReadsOnlyWhatItNeeds(t *testing.T) {
	big := strings.Repeat("x", 4<<20)
	top := &countingReader{r: strings.NewReader(big)}
	if got := declaredMessageCharset("text/plain; charset=euc-kr", top); got != "euc-kr" || top.n != 0 {
		t.Errorf("top-level charset: got %q after reading %d bytes, want euc-kr after 0", got, top.n)
	}

	nested := strings.Join([]string{
		"--outer",
		`Content-Type: multipart/alternative; boundary="inner"`,
		"",
		"--inner",
		"Content-Type: text/plain; charset=ks_c_5601-1987",
		"",
		"x",
		"--inner",
		"Content-Type: application/octet-stream",
		"",
		big,
		"--inner--",
		"--outer--",
		"",
	}, "\r\n")
	part := &countingReader{r: strings.NewReader(nested)}
	if got := declaredMessageCharset(`multipart/mixed; boundary="outer"`, part); got != "ks_c_5601-1987" || part.n > 1<<20 {
		t.Errorf("part charset: got %q after reading %d bytes, want ks_c_5601-1987 after less than 1 MiB", got, part.n)
	}
}

// TestParseEML_RawEightBitHeadersKeepLargeBody checks that the body bytes read
// while looking for the header charset are handed back to the body parser:
// the text part after a large attachment-free part is still complete.
func TestParseEML_RawEightBitHeadersKeepLargeBody(t *testing.T) {
	long := strings.Repeat("가", 50000)
	raw := strings.Join([]string{
		"From: hong@example.com",
		"Subject: " + eucKR(t, "결재 요청"),
		"MIME-Version: 1.0",
		`Content-Type: multipart/alternative; boundary="b1"`,
		"",
		"--b1",
		"Content-Type: text/plain; charset=euc-kr",
		"",
		eucKR(t, long+" 끝"),
		"--b1--",
		"",
	}, "\r\n")

	content := mustParseEML(t, strings.NewReader(raw), []string{"subject", "body"})
	if content["subject"] != "결재 요청" {
		t.Errorf("subject = %q, want 결재 요청", content["subject"])
	}
	if text, _ := content["text"].(string); !strings.HasSuffix(strings.TrimSpace(text), long+" 끝") {
		t.Errorf("text has %d bytes, want the whole %d-byte part", len(text), len(long+" 끝"))
	}
}

// TestDecodeMailPayload_DeclaredCharsets verifies the body-side charset
// resolution: a gb2312-labeled body carries plain 8-bit bytes (routed to
// GBK like the header path, not HZGB2312), HZ-escaped content decodes only
// under its own "hz-gb-2312" label, and a declared charset beyond the
// fallback chain (big5) decodes via charsetEncoding instead of degrading to
// latin-1 mojibake.
func TestDecodeMailPayload_DeclaredCharsets(t *testing.T) {
	if got := decodeMailPayload([]byte{0xD6, 0xD0, 0xCE, 0xC4}, "gb2312"); got != "中文" {
		t.Errorf("gb2312 body = %q, want 中文", got)
	}
	if got := decodeMailPayload([]byte("~{VPND~}"), "hz-gb-2312"); got != "中文" {
		t.Errorf("hz-gb-2312 body = %q, want 中文", got)
	}
	if got := decodeMailPayload([]byte{0xA4, 0xA4, 0xA4, 0xE5}, "big5"); got != "中文" {
		t.Errorf("big5 body = %q, want 中文", got)
	}
	// "회의 안내" under cp949: without the label the short body falls through
	// to the GB18030 fallback and comes out as "雀狼 救郴".
	if got := decodeMailPayload([]byte{0xC8, 0xB8, 0xC0, 0xC7, ' ', 0xBE, 0xC8, 0xB3, 0xBB}, "cp949"); got != "회의 안내" {
		t.Errorf("cp949 body = %q, want 회의 안내", got)
	}
}

// TestReadMailBody_DeclaredBodyCharsets locks the body-path charset routing
// exercised end to end by readMailBody (readMailBody → decodeMailPayload →
// decodeWithCharset), beyond the direct decodeMailPayload unit above: a
// gb2312-declared body part decodes its plain 8-bit bytes, and HZ-escaped
// content decodes under its own "hz-gb-2312" label.
func TestReadMailBody_DeclaredBodyCharsets(t *testing.T) {
	tests := []struct {
		name    string
		charset string
		body    []byte
	}{
		{"gb2312 body decodes plain bytes", "gb2312", []byte{0xD6, 0xD0, 0xCE, 0xC4}},
		{"hz-gb-2312 body decodes HZ escapes", "hz-gb-2312", []byte("~{VPND~}")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, _ := readMailBody(strings.NewReader(string(tt.body)), "text/plain; charset="+tt.charset, "", false)
			if body.text != "中文" {
				t.Errorf("readMailBody(charset=%s) = %q, want 中文", tt.charset, body.text)
			}
		})
	}
}

// TestParseEML_SinglePartTransferEncoding verifies that a single-part body
// is decoded by its Content-Transfer-Encoding, as a multipart part already is.
func TestParseEML_SinglePartTransferEncoding(t *testing.T) {
	const plain = "Quarterly revenue was 12.5 million.\n"
	b64 := base64.StdEncoding.EncodeToString([]byte(plain))

	const html = "<p>Quarterly revenue</p>"
	htmlB64 := base64.StdEncoding.EncodeToString([]byte(html))

	tests := []struct {
		name     string
		headers  string
		body     string
		wantText string
		wantHTML string
	}{
		{
			name:     "base64 text/plain",
			headers:  "Content-Type: text/plain; charset=\"utf-8\"\r\nContent-Transfer-Encoding: base64",
			body:     b64,
			wantText: plain,
		},
		{
			name:     "quoted-printable text/plain",
			headers:  "Content-Type: text/plain; charset=\"utf-8\"\r\nContent-Transfer-Encoding: quoted-printable",
			body:     "Quarterly revenue was 12=2E5 million=2E",
			wantText: "Quarterly revenue was 12.5 million.",
		},
		{
			name:     "base64 text/html",
			headers:  "Content-Type: text/html; charset=\"utf-8\"\r\nContent-Transfer-Encoding: base64",
			body:     htmlB64,
			wantText: "Quarterly revenue",
			wantHTML: html,
		},
		{
			// Positive control: the multipart path already decodes the same
			// body, so the two paths must agree.
			name:     "base64 in multipart/alternative",
			headers:  "Content-Type: multipart/alternative; boundary=\"BB\"",
			body:     "--BB\r\nContent-Type: text/plain; charset=\"utf-8\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" + b64 + "\r\n--BB--",
			wantText: plain,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := "From: sender@example.com\r\nTo: recipient@example.com\r\n" +
				"Subject: Q3\r\n" + tt.headers + "\r\n\r\n" + tt.body + "\r\n"

			p := NewEmailParser()
			result := p.ParseWithResult(t.Context(), "test.eml", []byte(raw))
			if result.Err != nil {
				t.Fatalf("unexpected error: %v", result.Err)
			}
			item := result.JSON[0].ToMap()

			text, _ := item["text"].(string)
			if strings.TrimRight(text, "\r\n") != strings.TrimRight(tt.wantText, "\r\n") {
				t.Errorf("text = %q, want %q", text, tt.wantText)
			}
			gotHTML, _ := item["text_html"].(string)
			if strings.TrimRight(gotHTML, "\r\n") != strings.TrimRight(tt.wantHTML, "\r\n") {
				t.Errorf("text_html = %q, want %q", gotHTML, tt.wantHTML)
			}
		})
	}
}

// TestEmailParserJSONOmitsDuplicateHeaderText verifies the JSON output keeps
// the decoded body text without duplicating the flattened header text that the
// legacy single-string path used to carry. The body text lives in the body
// item's "text" field; the header fields (from/to/subject/...) are separate
// top-level keys, so the body text must not re-contain a "from:..." header
// line.
func TestEmailParserJSONOmitsDuplicateHeaderText(t *testing.T) {
	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{
		"fields": []string{"from", "to", "cc", "bcc", "date", "subject", "body", "attachments", "metadata"},
	})
	data, err := os.ReadFile("testdata/sample.msg")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	res := p.ParseWithResult(t.Context(), "sample.msg", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if !res.Produced() {
		t.Fatalf("produced = %t, want true", res.Produced())
	}
	if len(res.JSON) == 0 {
		t.Fatal("JSON: want non-empty items")
	}
	bodyText, _ := res.JSON[0].ToMap()["text"].(string)
	if strings.Contains(bodyText, "from:") || strings.Contains(bodyText, "subject:") {
		t.Errorf("JSON body text must not duplicate flattened header lines: %q", bodyText)
	}
}

// TestEmailParserTextOutputRemoved verifies the Email parser has no "text"
// output path. A setup requesting produced "text" must be ignored and the
// result must be JSON, identical to a default-config parse. This pins that the
// removed text path cannot silently reappear: the "text" produced value must
// not change the emitted JSON.
func TestEmailParserTextOutputRemoved(t *testing.T) {
	ctx := context.Background()
	raw := strings.Join([]string{
		"From: sender@test.com",
		"To: recipient@test.com",
		"Subject: Hello",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Hello, world!",
	}, "\r\n")

	fields := []string{"from", "to", "subject", "body"}

	withText := NewEmailParser()
	withText.ConfigureFromSetup(map[string]any{
		"produced": "text",
		"fields":   fields,
	})
	textResult := withText.ParseWithResult(ctx, "test.eml", []byte(raw))

	defaultCfg := NewEmailParser()
	defaultCfg.ConfigureFromSetup(map[string]any{
		"fields": fields,
	})
	defaultResult := defaultCfg.ParseWithResult(ctx, "test.eml", []byte(raw))

	for _, result := range []ParseResult{textResult, defaultResult} {
		if result.Err != nil {
			t.Fatalf("unexpected error: %v", result.Err)
		}
		if !result.Produced() {
			t.Fatalf("email must emit json, got produced=%t", result.Produced())
		}
		if len(result.JSON) == 0 {
			t.Fatalf("email json output must contain items, got empty")
		}
	}

	// The "text" produced config must be ignored: the JSON payload is
	// identical to the default-config parse.
	if len(textResult.JSON) != len(defaultResult.JSON) {
		t.Fatalf("email json item count changed by produced=text: %d vs %d",
			len(textResult.JSON), len(defaultResult.JSON))
	}
	for i := range textResult.JSON {
		a, b := textResult.JSON[i].ToMap(), defaultResult.JSON[i].ToMap()
		if a["text"] != b["text"] {
			t.Errorf("email item %d text differs under produced=text: %q vs %q", i, a["text"], b["text"])
		}
		if a["doc_type_kwd"] != b["doc_type_kwd"] {
			t.Errorf("email item %d doc_type_kwd differs under produced=text: %v vs %v", i, a["doc_type_kwd"], b["doc_type_kwd"])
		}
	}
}

func TestEmailParser_HTMLAttachmentTextWithoutMediaCache(t *testing.T) {
	const boundary = "embedded-html"
	attachment := `<p>before figure</p><img src="data:image/png;base64,aGVsbG8="><p>after figure</p>`
	raw := strings.Join([]string{
		"From: sender@test.com", "To: receiver@test.com", "Subject: HTML attachment",
		"Content-Type: multipart/mixed; boundary=" + boundary, "",
		"--" + boundary, "Content-Type: text/plain; charset=utf-8", "", "Outer body.",
		"--" + boundary, "Content-Type: text/html; charset=utf-8; name=\"embedded.html\"",
		"Content-Disposition: attachment; filename=\"embedded.html\"", "Content-Transfer-Encoding: base64", "",
		base64.StdEncoding.EncodeToString([]byte(attachment)), "--" + boundary + "--",
	}, "\r\n")
	p := NewEmailParser()
	p.ConfigureFromSetup(map[string]any{"fields": []string{"from", "body", "attachments"}})
	result := p.ParseWithResult(t.Context(), "message.eml", []byte(raw))
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	var texts []string
	for _, item := range result.JSON {
		if text, ok := item.ToMap()["text"].(string); ok {
			texts = append(texts, text)
		}
	}
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "before figure") || !strings.Contains(joined, "after figure") {
		t.Fatalf("attachment text missing: %q", joined)
	}
}
