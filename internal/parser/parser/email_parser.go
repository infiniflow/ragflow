//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package parser

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"path/filepath"
	"ragflow/internal/license"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AkmalOt/gomsg"
	"go.uber.org/zap"
	"golang.org/x/net/html"
	htmlcharset "golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"

	"ragflow/internal/common"
	charsetlib "ragflow/internal/parser/charset"
	"ragflow/internal/utility"
)

// EmailParser parses .eml (RFC 5322 email) and .msg (Outlook OLE2) files
// into structured JSON output. Mirrors Python's _email() method in
// rag/flow/parser/parser.py, whose .msg branch uses extract_msg.
type EmailParser struct {
	fields []string
}

var defaultEmailFields = []string{"from", "to", "cc", "bcc", "date", "subject", "body", "attachments", "metadata"}

func NewEmailParser() *EmailParser {
	return &EmailParser{fields: append([]string(nil), defaultEmailFields...)}
}

func (p *EmailParser) ConfigureFromSetup(setup map[string]any) {
	if p == nil || setup == nil {
		return
	}
	if raw, ok := setup["fields"]; ok {
		switch list := raw.(type) {
		case []string:
			p.fields = list
		case []any:
			p.fields = make([]string, 0, len(list))
			for _, item := range list {
				if s, ok := item.(string); ok {
					p.fields = append(p.fields, s)
				}
			}
		}
	}
	if len(p.fields) == 0 {
		p.fields = append([]string(nil), defaultEmailFields...)
	}
}

func (p *EmailParser) ParseWithResult(ctx context.Context, filename string, data []byte) ParseResult {
	return p.parseEmail(ctx, filename, data, 0)
}

// parseEmail is ParseWithResult with a re-chunk depth so nested email
// attachments are parsed (and their body made retrievable) without unbounded
// recursion into attachments-of-attachments.
func (p *EmailParser) parseEmail(ctx context.Context, filename string, data []byte, depth int) ParseResult {
	ext := strings.ToLower(filepath.Ext(filename))

	var content map[string]any
	var bodyItems []map[string]any
	if ext == ".msg" {
		var (
			msg map[string]any
			err error
		)
		// gomsg.Decode parses untrusted OLE2/CFB input; guard against a
		// panic from a malformed .msg so one bad email can't take down the
		// ingestion worker.
		func() {
			defer func() {
				if r := recover(); r != nil {
					// Log so a genuine bug (e.g. a nil deref in parseMSG)
					// is not silently masked as a "decode panicked" error.
					err = fmt.Errorf("email: .msg decode panicked: %v", r)
					common.Error("email: .msg decode panicked, skipping", err, zap.String("file", filename))
				}
			}()
			msg, err = parseMSG(data, p.fields)
		}()
		if err != nil {
			return ParseResult{Err: fmt.Errorf("email: .msg: %w", err)}
		}
		content = msg
	} else {
		var err error
		content, err = parseEMLWithError(bytes.NewReader(data), p.fields)
		if err != nil {
			return ParseResult{Err: fmt.Errorf("email: .eml: %w", err)}
		}
		// An HTML-only email must supply searchable body items too, while a
		// plain/HTML alternative is indexed once.
		text, _ := content["text"].(string)
		htmlBody, _ := content["text_html"].(string)
		if strings.TrimSpace(text) == "" && strings.TrimSpace(htmlBody) != "" {
			// MIME decoding has already converted the body to UTF-8.
			doc, err := html.Parse(strings.NewReader(htmlBody))
			if err != nil {
				return ParseResult{Err: fmt.Errorf("email: HTML body: %w", err)}
			}
			var body []map[string]any
			walkHTMLBlocksWithState(doc, &body, &htmlWalkState{ctx: ctx, skipImages: true})
			if err := ctx.Err(); err != nil {
				return ParseResult{Err: fmt.Errorf("email: HTML body: %w", err)}
			}
			var parts []string
			for _, item := range MapsToItems(body) {
				switch item := item.(type) {
				case TextItem:
					if len(bodyItems) == 0 {
						parts = append(parts, item.Text)
					} else {
						bodyItems = append(bodyItems, item.ToMap())
					}
				case TableItem:
					bodyItems = append(bodyItems, item.ToMap())
				}
			}
			// Keep leading prose on the email item; retain tables and following
			// blocks in source order for the chunker's structured-table path.
			content["text"] = strings.Join(parts, "\n")
		}
	}

	// Re-parse attachments into the same searchable document. Malformed
	// attachments are skipped; license denial fails the parent operation.
	extraItems, err := p.rechunkEmailAttachments(ctx, content, depth)
	if err != nil {
		return ParseResult{Err: err}
	}

	// Attachments have been consumed by rechunkEmailAttachments, which
	// re-parses each one by extension into a searchable item. Keeping their
	// raw payloads in the parent item would only bloat the parser result.
	delete(content, "attachments")

	content["doc_type_kwd"] = "text"
	items := []map[string]any{content}
	items = append(items, bodyItems...)
	if headerText := searchableEmailHeaders(content); headerText != "" {
		items = append(items, NewTextJSONItem(headerText).ToMap())
	}
	items = append(items, extraItems...)
	return ParseResult{
		File: map[string]any{"name": filename},
		JSON: MapsToItems(items),
	}
}

// searchableEmailHeaders returns the user-facing headers as a separate JSON
// text item. The main email item keeps its structured fields and body; the
// chunker indexes only item text, so headers need their own text item.
func searchableEmailHeaders(content map[string]any) string {
	var sb strings.Builder
	for _, key := range []string{"from", "to", "cc", "bcc", "date", "subject"} {
		value, ok := content[key].(string)
		if !ok || value == "" {
			continue
		}
		sb.WriteString(key)
		sb.WriteString(":")
		sb.WriteString(value)
		sb.WriteString("\n")
	}
	return sb.String()
}

// -- field set helpers --

func targetFieldsSet(fields []string) map[string]bool {
	m := make(map[string]bool, len(fields))
	for _, f := range fields {
		m[strings.ToLower(strings.TrimSpace(f))] = true
	}
	return m
}

// -- header decoding (RFC 2047) --

// rfc2047Decoder decodes RFC 2047 encoded-words (e.g. "=?utf-8?B?...?=") in
// header values. utf-8 is handled natively by mime; the CharsetReader covers
// the non-UTF-8 charsets via charsetEncoding, and every other WHATWG label
// (windows-1250 to windows-1258, iso-8859-2 to iso-8859-16, koi8-r, ...) via
// htmlcharset.Lookup, as decodeWithCharset does for mail bodies. Three labels
// need more than that:
//   - every ISO-8859-1 alias (iso_8859-1, iso8859-1, l1, ...) is read as
//     windows-1252, like the label mime decodes itself (see latin1EncodedWordRe);
//   - a bare utf-16 starts with a byte order mark and is big-endian without one
//     (RFC 2781), where WHATWG reads it as little-endian and skips the mark;
//   - WHATWG maps iso-2022-kr, iso-2022-cn and the like to its replacement
//     decoder, which turns the whole word into U+FFFD, so those stay undecoded.
var rfc2047Decoder = &mime.WordDecoder{
	CharsetReader: func(charset string, input io.Reader) (io.Reader, error) {
		htmlEnc, htmlName := htmlcharset.Lookup(charset)
		if htmlName == "windows-1252" {
			return transform.NewReader(input, htmlEnc.NewDecoder()), nil
		}
		if strings.EqualFold(strings.TrimSpace(charset), "utf-16") {
			return transform.NewReader(input, unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewDecoder()), nil
		}
		if enc, ok := charsetlib.CharsetEncoding(charset); ok {
			return transform.NewReader(input, enc.NewDecoder()), nil
		}
		if htmlEnc != nil && htmlName != "replacement" {
			return transform.NewReader(input, htmlEnc.NewDecoder()), nil
		}
		return nil, fmt.Errorf("email: unsupported header charset %q", charset)
	},
}

// latin1EncodedWordRe matches the charset of an RFC 2047 encoded-word
// labelled ISO-8859-1, with an optional RFC 2231 language suffix. Go's mime
// package decodes iso-8859-1 itself, byte for byte, without asking the
// CharsetReader, so the curly quotes, dashes and euro sign that Outlook writes
// under that label came out as C1 control characters.
var latin1EncodedWordRe = regexp.MustCompile(`(?i)=\?(?:iso-8859-1|latin1)(\*[^?]*)?\?`)

// decodeHeaderWord decodes any RFC 2047 encoded-words in a header value,
// leaving undecodable values untouched. An ISO-8859-1 encoded-word is read as
// windows-1252, as WHATWG specifies for that label and as the HTML path
// already reads it; the two differ only in bytes 0x80-0x9F.
func decodeHeaderWord(val string) string {
	decoded, err := rfc2047Decoder.DecodeHeader(latin1EncodedWordRe.ReplaceAllString(val, "=?windows-1252$1?"))
	if err != nil {
		return val
	}
	return decoded
}

// encodedWordRe matches an RFC 2047 encoded-word. Its tokens are printable
// ASCII other than "?", so a malformed word holding raw 8-bit bytes is not
// matched and goes through charset conversion with the text around it.
var encodedWordRe = regexp.MustCompile(`=\?[\x21-\x3E\x40-\x7E]+\?[BbQq]\?[\x21-\x3E\x40-\x7E]*\?=`)

// decodeRawHeaderSpans converts the raw 8-bit text of a header value from
// charset to UTF-8 and leaves its encoded-words as they are, so that
// decodeHeaderWord can still find them. Converting the whole value would
// turn an ASCII encoded-word into other text when the charset is not
// ASCII-compatible, such as UTF-16. For the same reason, the ASCII linear
// whitespace between two encoded-words is kept as it is, so that
// decodeHeaderWord still joins the words (RFC 2047 section 6.2).
func decodeRawHeaderSpans(v, charset string) string {
	var out strings.Builder
	last := 0
	convert := func(span string) {
		if span == "" {
			return
		}
		decoded, _ := charsetlib.DecodeToUTF8([]byte(span), charset)
		out.Write(decoded)
	}
	for i, loc := range encodedWordRe.FindAllStringIndex(v, -1) {
		if gap := v[last:loc[0]]; i > 0 && strings.Trim(gap, " \t\r\n") == "" {
			out.WriteString(gap)
		} else {
			convert(gap)
		}
		out.WriteString(v[loc[0]:loc[1]])
		last = loc[1]
	}
	convert(v[last:])
	return out.String()
}

// -- .eml parsing (RFC 5322 with multipart support) --

func parseEMLWithError(r io.Reader, fields []string) (map[string]any, error) {
	target := targetFieldsSet(fields)
	content := map[string]any{}

	msg, err := mail.ReadMessage(r)
	if err != nil {
		return nil, err
	}

	// Headers. net/mail does not decode RFC 2047 encoded-words, so decode
	// each value explicitly; otherwise a non-ASCII subject/from arrives as
	// an unreadable "=?utf-8?B?...?=" blob that chunk delimiters then shred
	// at the "?" characters.
	//
	// Older mail clients (common in Korea, China and Japan) write non-ASCII
	// header text as raw 8-bit bytes in the message charset instead of as
	// encoded-words. Such a value is not valid UTF-8; it is converted with
	// the charset the message declares before encoded-words are decoded.
	// Reading that charset may need the multipart part headers. Only the
	// bytes read up to the first part that declares one are kept, and they
	// are put back in front of the rest of the body for readMailBody.
	var body io.Reader = msg.Body
	headerCharset, headerCharsetRead := "", false
	decodeHeaderValue := func(v string) string {
		if !utf8.ValidString(v) {
			if !headerCharsetRead {
				var consumed bytes.Buffer
				headerCharset = declaredMessageCharset(msg.Header.Get("Content-Type"), io.TeeReader(msg.Body, &consumed))
				body = io.MultiReader(&consumed, msg.Body)
				headerCharsetRead = true
			}
			v = decodeRawHeaderSpans(v, headerCharset)
		}
		return decodeHeaderWord(v)
	}
	meta := map[string]any{}
	for key, vals := range msg.Header {
		keyLower := strings.ToLower(key)
		decoded := make([]string, len(vals))
		for i, v := range vals {
			decoded[i] = decodeHeaderValue(v)
		}
		val := strings.Join(decoded, ", ")
		switch keyLower {
		case "from", "to", "cc", "bcc", "date", "subject":
			if target[keyLower] {
				content[keyLower] = val
			}
		default:
			meta[keyLower] = val
		}
	}
	// Always emit metadata to match the Python flow parser contract
	// (rag/flow/parser/parser.py:_email), which unconditionally builds a
	// metadata dict and collects every non-basic header into it regardless
	// of whether "metadata" is present in the configured fields.
	content["metadata"] = meta

	// Body and attachments — readMailBody walks all multipart parts
	// and collects text/html bodies alongside attachment parts whose
	// Content-Disposition starts with "attachment".
	needAttachments := target["attachments"]
	// Attachments are extracted independently of "body" (mirrors the Python
	// flow parser _email, whose attachment block is separate from the body
	// block). Walk the body whenever either is requested, then gate each key
	// by its own field so text/text_html stay absent when "body" is not in
	// fields while attachments are still extracted when "attachments" is.
	if target["body"] || needAttachments {
		contentType := msg.Header.Get("Content-Type")
		cte := msg.Header.Get("Content-Transfer-Encoding")
		bodyText, bodyHTML, attachments := readMailBody(body, contentType, cte, needAttachments)
		// Always emit text/text_html when "body" is requested, to match the
		// Python flow parser contract (rag/flow/parser/parser.py:_email),
		// which sets both unconditionally (empty string for a missing part)
		// rather than omitting the key.
		if target["body"] {
			content["text"] = bodyText
			content["text_html"] = bodyHTML
		}
		if needAttachments {
			content["attachments"] = attachments
		}
	}

	return content, nil
}

// declaredMessageCharset returns the charset a message declares for its text:
// the charset parameter of its Content-Type, or else that of the first part
// (searched depth first through nested multiparts) that declares one. It
// returns "" when nothing is declared. The body is read only when the
// Content-Type itself declares no charset, and only up to the part that
// does; nested multiparts are read through their part readers, not copied.
func declaredMessageCharset(contentType string, body io.Reader) string {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ""
	}
	if cs := params["charset"]; cs != "" {
		return cs
	}
	if !strings.HasPrefix(mediaType, "multipart/") || params["boundary"] == "" {
		return ""
	}
	mr := multipart.NewReader(body, params["boundary"])
	for {
		part, err := mr.NextPart()
		if err != nil {
			return ""
		}
		if cs := declaredMessageCharset(part.Header.Get("Content-Type"), part); cs != "" {
			return cs
		}
	}
}

// readMailBody reads the body of an email message, handling
// multipart/alternative, multipart/mixed, and single-part content
// types. Returns (textBody, htmlBody, attachments).
// When collectAttachments is true, non-text parts with Content-Disposition
// starting with "attachment" are collected.
func readMailBody(body io.Reader, contentType, cte string, collectAttachments bool) (string, string, []map[string]any) {
	var attachments []map[string]any

	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = "text/plain"
	}

	if !strings.HasPrefix(mediaType, "multipart/") {
		raw, _ := io.ReadAll(body)
		raw = decodeCTE(raw, cte)
		decoded := decodeMailPayload(raw, params["charset"])
		if mediaType == "text/html" {
			return "", decoded, attachments
		}
		return decoded, "", attachments
	}

	boundary := params["boundary"]
	if boundary == "" {
		raw, _ := io.ReadAll(body)
		return decodeMailPayload(decodeCTE(raw, cte), ""), "", attachments
	}

	mr := multipart.NewReader(body, boundary)
	var textParts, htmlParts []string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		partCT := part.Header.Get("Content-Type")
		partMedia, partParams, _ := mime.ParseMediaType(partCT)

		if strings.HasPrefix(partMedia, "multipart/") {
			// RFC 2045 6.4 forbids base64 and quoted-printable on a multipart
			// entity, so a nested container is never CTE-decoded.
			t, h, nestedAttachments := readMailBody(part, partCT, "", collectAttachments)
			if t != "" {
				textParts = append(textParts, t)
			}
			if h != "" {
				htmlParts = append(htmlParts, h)
			}
			attachments = append(attachments, nestedAttachments...)
			continue
		}

		// Check if this part is an attachment.
		if collectAttachments && isAttachmentPart(part) {
			raw, _ := io.ReadAll(part)
			raw = decodeCTE(raw, part.Header.Get("Content-Transfer-Encoding"))

			attachments = append(attachments, map[string]any{
				"filename": attachmentFilename(part),
				"payload":  decodeMailPayload(raw, partParams["charset"]),
				// raw preserves the byte-exact decoded-CTE bytes so the
				// re-chunk step re-parses the original attachment instead of
				// the charset-decoded string (which can differ when the
				// attachment declares a CJK charset). rechunkEmailAttachments
				// prefers "raw" and falls back to "payload".
				"raw": string(raw),
			})
			continue
		}

		// An untyped body part defaults to text/plain, except inside
		// multipart/digest where the default is message/rfc822 (RFC 2046 §5.1).
		if partCT == "" && mediaType != "multipart/digest" && !isAttachmentPart(part) {
			partMedia = "text/plain"
		}
		raw, _ := io.ReadAll(part)
		raw = decodeCTE(raw, part.Header.Get("Content-Transfer-Encoding"))
		decoded := decodeMailPayload(raw, partParams["charset"])

		switch partMedia {
		case "text/plain":
			textParts = append(textParts, decoded)
		case "text/html":
			htmlParts = append(htmlParts, decoded)
		}
	}
	return strings.Join(textParts, "\n"), strings.Join(htmlParts, "\n"), attachments
}

// isAttachmentPart checks whether a multipart part should be treated as
// an attachment (Content-Disposition starts with "attachment"). Mirrors
// Python's check in _email().
// decodeCTE decodes Content-Transfer-Encoding (base64, quoted-printable, etc.).
// Mirrors Python part.get_payload(decode=True).
func decodeCTE(raw []byte, cte string) []byte {
	switch strings.ToLower(strings.TrimSpace(cte)) {
	case "base64":
		// Real-world MIME base64 is often line-wrapped (~76 chars per line).
		// Remove all whitespace before decoding; base64.StdEncoding.DecodeString
		// strictly rejects interior whitespace.
		cleanRaw := bytes.ReplaceAll(raw, []byte("\n"), nil)
		cleanRaw = bytes.ReplaceAll(cleanRaw, []byte("\r"), nil)
		d, err := base64.StdEncoding.DecodeString(string(cleanRaw))
		if err != nil {
			return raw
		}
		return d
	case "quoted-printable":
		r := quotedprintable.NewReader(bytes.NewReader(raw))
		d, err := io.ReadAll(r)
		if err != nil {
			return raw
		}
		return d
	default:
		return raw
	}
}

func isAttachmentPart(part *multipart.Part) bool {
	disp := part.Header.Get("Content-Disposition")
	if disp == "" {
		return false
	}
	dispType, _, err := mime.ParseMediaType(disp)
	if err != nil {
		return false
	}
	return strings.EqualFold(dispType, "attachment")
}

// attachmentFilename extracts a filename from the part's
// Content-Disposition or Content-Type headers. Mail clients write a
// non-ASCII name as RFC 2047 encoded-words inside the parameter, as in
// filename="=?utf-8?B?...?=", and the mime package leaves them encoded. Such
// a name has no file extension, so rechunkEmailAttachments skipped the
// attachment; it is decoded here. The filename is decoded before
// filepath.Base drops any directory from it, as part.FileName does, because a
// base64 encoded-word can contain a "/".
func attachmentFilename(part *multipart.Part) string {
	if _, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition")); err == nil {
		if fn := params["filename"]; fn != "" {
			return filepath.Base(decodeHeaderWord(fn))
		}
	}
	ct := part.Header.Get("Content-Type")
	if ct != "" {
		_, params, _ := mime.ParseMediaType(ct)
		if name, ok := params["name"]; ok {
			return decodeHeaderWord(name)
		}
	}
	return "attachment.bin"
}

// decodeMailPayload attempts charset decoding using the unified DecodeToUTF8 helper.
func decodeMailPayload(payload []byte, charset string) string {
	if len(payload) == 0 {
		return ""
	}
	decoded, _ := charsetlib.DecodeToUTF8(payload, charset)
	return string(decoded)
}

// parseMSG parses an Outlook .msg (OLE2 compound document) file using the
// gomsg library, mirroring the Python flow parser's _email() .msg branch
// (rag/flow/parser/parser.py), which parses via extract_msg. The output map
// shares the same field shape as parseEML so the downstream json/text
// assembly in ParseWithResult is reused unchanged.
func parseMSG(data []byte, fields []string) (map[string]any, error) {
	target := targetFieldsSet(fields)

	msg, err := gomsg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	content := map[string]any{}

	if target["from"] {
		content["from"] = formatSender(msg)
	}
	if target["to"] {
		content["to"] = formatRecipient(msg.DisplayTo)
	}
	if target["cc"] {
		content["cc"] = formatRecipient(msg.DisplayCC)
	}
	if target["bcc"] {
		content["bcc"] = formatRecipient(msg.DisplayBCC)
	}
	if target["date"] {
		content["date"] = formatMsgDate(msg.Date)
	}
	if target["subject"] {
		content["subject"] = msg.Subject
	}

	// Always emit metadata to match the Python flow parser contract, which
	// unconditionally builds a {message_id, in_reply_to} metadata dict for
	// .msg files regardless of whether "metadata" is in the configured fields.
	// Empty values are emitted as nil (JSON null) to match extract_msg's None.
	content["metadata"] = map[string]any{
		"message_id":  orNil(msg.MessageID),
		"in_reply_to": orNil(msg.InReplyTo),
	}

	if target["body"] {
		// Mirror Python: prefer the plain body, fall back to the HTML body
		// when the plain body is empty. The .msg branch emits only "text"
		// (never "text_html"), matching the Python _email .msg contract exactly.
		text := msg.Body
		if strings.TrimSpace(text) == "" && len(msg.BodyHTML) > 0 {
			text = string(msg.BodyHTML)
		}
		content["text"] = text
	}

	if target["attachments"] {
		// Flatten attachments, recursing into embedded .msg files. gomsg
		// parses an embedded Message via Attachment.EmbeddedMessage even
		// though it exposes no raw bytes for it; the embedded message body
		// is surfaced as a retrievable text attachment (see msgAttachments).
		content["attachments"] = msgAttachments(msg)
	}

	return content, nil
}

// msgAttachments flattens a gomsg.Message's attachments into the
// {filename, payload} shape rechunkEmailAttachments consumes. Embedded .msg
// attachments expose no raw bytes via gomsg, but gomsg does parse the embedded
// Message; we surface its body as a retrievable text attachment (named .txt so
// the re-chunk step re-parses it as plain text) and recurse into its own
// attachments, so an embedded email is no longer silently dropped.
func msgAttachments(msg *gomsg.Message) []map[string]any {
	out := make([]map[string]any, 0, len(msg.Attachments))
	for _, a := range msg.Attachments {
		if a.IsEmbeddedMessage() {
			if em := a.EmbeddedMessage(); em != nil {
				body := em.Body
				if strings.TrimSpace(body) == "" {
					body = string(em.BodyHTML)
				}
				if body != "" {
					out = append(out, map[string]any{
						"filename": a.DisplayName() + ".txt",
						"payload":  body,
					})
				}
				out = append(out, msgAttachments(em)...)
				continue
			}
		}
		out = append(out, map[string]any{
			"filename": a.DisplayName(),
			"payload":  string(a.Data()),
		})
	}
	return out
}

// primarySenderEmail prefers the SMTP address, falling back to the raw email
// address when SMTP is unavailable (e.g. an EX address type).
func primarySenderEmail(msg *gomsg.Message) string {
	if msg.SenderSMTP != "" {
		return msg.SenderSMTP
	}
	return msg.SenderEmail
}

// formatSender renders the .msg sender the way extract_msg's "sender" string
// is displayed: "Display Name <email>" when a distinct display name is present,
// otherwise "<email>" (matching extract_msg's angular-bracket form for an
// address with no display name).
func formatSender(msg *gomsg.Message) string {
	email := primarySenderEmail(msg)
	if msg.SenderName != "" && msg.SenderName != email {
		return msg.SenderName + " <" + email + ">"
	}
	if email != "" {
		return "<" + email + ">"
	}
	return msg.SenderName
}

// formatRecipient renders a display recipient string the way extract_msg does:
// a bare single email address is wrapped in angle brackets, while a string
// that already contains an address form (display name, or multiple recipients)
// is returned unchanged.
func formatRecipient(display string) string {
	if display == "" {
		return ""
	}
	if strings.Contains(display, "<") {
		return display
	}
	if !strings.ContainsAny(display, ",;") && strings.Contains(display, "@") {
		return "<" + display + ">"
	}
	return display
}

// orNil maps an empty string to nil so it serializes as JSON null, matching
// extract_msg's None for absent properties.
func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// formatMsgDate renders an Outlook .msg date the way extract_msg does:
// strftime("%Y-%m-%d %H:%M:%S%z"), which emits the zone without a colon
// (e.g. "2018-03-24 00:06:29+0800"). Go's -0700 layout reproduces that
// (the -07:00 layout would wrongly insert a colon). A zero time (date
// missing from the .msg) maps to nil so it serializes as JSON null,
// matching extract_msg's None, instead of a bogus sentinel such as
// "0001-01-01 00:00:00+0000".
func formatMsgDate(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Format("2006-01-02 15:04:05-0700")
}

// recoverParse runs fn, converting a panic from an untrusted attachment
// parser (e.g. a corrupt PDF/DOCX hitting a native CGO backend) into a zero
// ParseResult with panicked=true, so the caller can skip that one attachment
// instead of failing the whole email. This mirrors the recover around the
// .msg parseMSG call in parseEmail.
func recoverParse(fn func() ParseResult) (res ParseResult, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
		}
	}()
	return fn(), false
}

// rechunkEmailAttachments re-parses each email attachment by its file
// extension and folds the extracted content back into the same document so
// attachment content becomes retrievable. This mirrors the user-oriented
// behaviour of Python's legacy rag/app/email.py, which re-chunks every
// attachment via naive_chunk and merges the resulting chunks into the same
// document.
//
// KNOWN LIMITATION: re-chunk uses the text-only, default-config parser
// returned by GetTextOnlyParser (and, for a nested email, only the
// top-level p.fields — no tenant/setup language, parse_method, or OCR/VLM
// model). The extracted attachment text may therefore differ from ingesting
// the same file as a standalone document through the pipeline's
// tenant/setup-configured parser. This is a deliberate, best-effort
// approximation for making attachment content retrievable (the same
// simplification Python's email.py naive_chunk makes), not a correctness
// bug; threading the full tenant/setup config into re-chunk is intentionally
// out of scope here.
//
// Attachments whose extension has no text-oriented parser (images, audio,
// video) are skipped: they carry no plain text in this pipeline and would
// require vision/speech models that are out of scope here. A single
// unparseable, empty, unsupported, or panicking attachment is skipped
// without failing the whole email. License denial is propagated so a parent
// operation cannot silently succeed after a denied attachment parse.
//
// The function returns non-empty text items and, for nested emails, structured
// table items in source order, without the attachment's document metadata.
//
// Re-chunking stops at one level of nesting: a nested email is parsed (so its
// body becomes retrievable) but its own attachments are not re-chunked, to
// avoid unbounded recursion through attachments-of-attachments.
const maxRechunkPayloadBytes = 32 << 20 // 32 MiB

func (p *EmailParser) rechunkEmailAttachments(ctx context.Context, content map[string]any, depth int) ([]map[string]any, error) {
	if depth > 0 {
		return nil, nil
	}
	// Honor task cancellation so a long attachment list does not keep
	// re-parsing after the ingestion task has been stopped/aborted.
	if ctx.Err() != nil {
		return nil, nil
	}

	raw, ok := content["attachments"].([]map[string]any)
	if !ok || len(raw) == 0 {
		return nil, nil
	}

	var extra []map[string]any
	for _, att := range raw {
		fn, _ := att["filename"].(string)
		payload, _ := att["payload"].(string)
		// Prefer the byte-exact raw bytes (when present) so a re-parsed
		// attachment is not silently corrupted by a prior charset decode.
		if rawPayload, ok := att["raw"].(string); ok && rawPayload != "" {
			payload = rawPayload
		}
		if fn == "" || payload == "" {
			// Empty payload (e.g. an embedded .msg with no exposed bytes) or
			// a missing filename — nothing to re-parse.
			continue
		}
		if len(payload) > maxRechunkPayloadBytes {
			// Too large to re-parse inline; re-chunking re-runs the heavy
			// parsers (PDF/OCR/...), which would otherwise dominate or stall
			// ingestion on a single huge attachment. The attachment remains
			// referenced in metadata.
			continue
		}
		ft := utility.GetFileType(fn)
		switch ft {
		case utility.FileTypeOTHER, utility.FileTypeVISUAL,
			utility.FileTypeAURAL, utility.FileTypeVIDEO, utility.FileTypeFOLDER:
			// No plain-text parser in this pipeline; skip rather than call
			// a vision/speech model that is out of scope.
			continue
		}
		var res ParseResult
		var panicked bool
		if ft == utility.FileTypeEMAIL {
			// Reuse the top-level field configuration (including "body") so a
			// nested .eml/.msg is parsed for its body instead of with a fresh,
			// unconfigured parser that would only emit metadata and index
			// garbage.
			ep := NewEmailParser()
			ep.ConfigureFromSetup(map[string]any{"fields": p.fields})
			res, panicked = recoverParse(func() ParseResult {
				return ep.parseEmail(ctx, fn, []byte(payload), depth+1)
			})
		} else {
			np, actual, err := GetTextOnlyParser(ft, []byte(payload))
			if errors.Is(err, license.ErrFeatureDisabled) {
				return nil, fmt.Errorf("email attachment %q: %w", fn, err)
			}
			if err != nil {
				continue
			}
			if actual != ft {
				common.Warn(fmt.Sprintf("email attachment %q: requested format %s; detected %s; continuing with the %s parser", fn, ft, actual, actual))
			}
			res, panicked = recoverParse(func() ParseResult {
				return np.ParseWithResult(ctx, fn, []byte(payload))
			})
		}
		if panicked {
			// An untrusted attachment parser (e.g. a corrupt PDF/DOCX hitting
			// a native CGO backend) panicked. Skip just this attachment so one
			// bad file can't fail the whole email — mirrors the .msg
			// parseMSG recover.
			common.Warn("email: attachment re-parse panicked, skipping", zap.String("file", fn))
		}
		if errors.Is(res.Err, license.ErrFeatureDisabled) {
			return nil, fmt.Errorf("email attachment %q: %w", fn, res.Err)
		}
		if panicked || res.Err != nil {
			continue
		}

		for _, it := range res.JSON {
			if table, ok := it.(TableItem); ok && ft == utility.FileTypeEMAIL {
				extra = append(extra, table.ToMap())
				continue
			}
			if t, ok := it.ToMap()["text"].(string); ok {
				if t = strings.TrimSpace(t); t != "" {
					extra = append(extra, NewTextJSONItem(t).ToMap())
				}
			}
		}
	}
	return extra, nil
}
