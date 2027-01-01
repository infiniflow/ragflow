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

package charset

// Shared charset-label resolution and decode-acceptance helpers. Both
// email_parser.go (RFC 2047 headers, mail bodies) and html_parser.go
// (decodeHTMLToUTF8) build on these, so a label resolves to the same
// decoder everywhere and the "first candidate that decodes without
// replacement runes" walk exists exactly once.

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"mime"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/saintfish/chardet"
	"golang.org/x/net/html"
	htmlcharset "golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/transform"
)

// canonicalCharsetLabel canonicalizes a charset label for comparison and
// lookup: ASCII lower-casing with surrounding whitespace plus '-' and '_'
// removed, so detector outputs and WHATWG spellings such as "GB-18030",
// "Shift_JIS" or "EUC-KR" fold onto one canonical form.
func canonicalCharsetLabel(label string) string {
	return strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(strings.TrimSpace(label)))
}

// CharsetEncoding maps a charset label to its decoder, covering the
// charsets common in real-world mail and legacy HTML beyond utf-8: the
// Chinese families (gb2312/gbk/gb18030, big5), shift_jis, euc-kr, and
// latin-1. It is the single label resolver shared by the RFC 2047 header
// decoder, decodeMailPayload (mail bodies), and decodeHTMLToUTF8 (HTML
// bytes) so every caller resolves a charset label identically.
//
// The "gb2312" label maps to GBK, not HZGB2312: mail labeled gb2312 carries
// plain 8-bit GB2312 bytes, while HZGB2312 only decodes the 7-bit HZ escape
// form used under the distinct "hz-gb-2312" label.
//
// Korean code page 949 (Unified Hangul Code) is labeled "cp949", "ms949",
// "uhc" or "x-windows-949" by Python, Java and many Korean mail systems.
// None of these is a WHATWG label, so htmlcharset.Lookup does not know them;
// they map to korean.EUCKR, which decodes the full code page 949 (EUC-KR plus
// the 8,822 extra Hangul syllables such as "똠" and "뷁").
func CharsetEncoding(charset string) (encoding.Encoding, bool) {
	switch canonicalCharsetLabel(charset) {
	case "gb2312", "gbk":
		return simplifiedchinese.GBK, true
	case "gb18030":
		return simplifiedchinese.GB18030, true
	case "hzgb2312":
		return simplifiedchinese.HZGB2312, true
	case "big5":
		return traditionalchinese.Big5, true
	case "shiftjis", "sjis", "cp932":
		return japanese.ShiftJIS, true
	case "euckr", "cp949", "ms949", "uhc", "xwindows949":
		return korean.EUCKR, true
	case "iso88591", "latin1":
		return charmap.ISO8859_1, true
	}
	return nil, false
}

// decodeWithCharset decodes payload under one charset label, validating UTF-8
// byte sequences directly for utf-8 and rejecting non-UTF-8 decodes that
// produce replacement runes (U+FFFD). An empty label is treated as utf-8.
func decodeWithCharset(payload []byte, charset string) (string, error) {
	switch canonicalCharsetLabel(charset) {
	case "utf8", "":
		if utf8.Valid(payload) {
			return string(payload), nil
		}
		return "", fmt.Errorf("invalid utf-8")
	}
	if enc, ok := CharsetEncoding(charset); ok {
		return decodeTransform(payload, enc.NewDecoder())
	}
	if enc, _ := htmlcharset.Lookup(charset); enc != nil {
		return decodeTransform(payload, enc.NewDecoder())
	}
	return "", fmt.Errorf("unsupported charset: %s", charset)
}

// isRecognizedCharset reports whether charset maps to a known decoder
// either via our shared CharsetEncoding resolver or htmlcharset.Lookup.
func isRecognizedCharset(charset string) bool {
	switch canonicalCharsetLabel(charset) {
	case "utf8", "":
		return true
	}
	if _, ok := CharsetEncoding(charset); ok {
		return true
	}
	if enc, _ := htmlcharset.Lookup(charset); enc != nil {
		return true
	}
	return false
}

// decodeTransform decodes payload through decoder, rejecting results that
// contain replacement runes.
func decodeTransform(payload []byte, decoder *encoding.Decoder) (string, error) {
	reader := transform.NewReader(bytes.NewReader(payload), decoder)
	decoded, err := io.ReadAll(reader)
	if err != nil {
		return "", err
	}
	if !strings.ContainsRune(string(decoded), '\ufffd') {
		return string(decoded), nil
	}
	return "", fmt.Errorf("decode produced replacement characters")
}

// decodeFirstCharsetMatch walks the candidate labels in order and returns
// the first decode that succeeds without replacement runes, along with the
// label that produced it. It is the shared fallback-chain walker behind
// both decodeMailPayload and decodeHTMLToUTF8.
func decodeFirstCharsetMatch(data []byte, labels []string) (string, string, bool) {
	for _, label := range labels {
		if decoded, err := decodeWithCharset(data, label); err == nil {
			return decoded, label, true
		}
	}
	return "", "", false
}

// fallbackCharsetLabels is the ordered brute-force decode loop for bytes
// that are neither valid UTF-8 nor carrying a BOM / explicit charset declaration.
// GB18030 (the GBK superset) leads for CJK documents, followed by Big5, Shift-JIS,
// EUC-KR, and terminal ISO-8859-1.
var fallbackCharsetLabels = []string{"gb18030", "big5", "shift_jis", "euc-kr", "iso-8859-1"}

// charsetDetectConfidence is the minimum statistical-detection confidence
// (on chardet's 0-100 scale) allowed to override the fallback chain order.
const charsetDetectConfidence = 90

// charsetForLanguage returns the legacy encoding to prefer for a dataset
// language, given as a RAGFlow display name ("Korean") or a language tag ("ko-KR").
func charsetForLanguage(language string) string {
	switch strings.ReplaceAll(strings.ToLower(strings.TrimSpace(language)), "_", "-") {
	case "korean", "ko", "ko-kr":
		return "euc-kr"
	case "japanese", "ja", "ja-jp":
		return "shift_jis"
	case "traditional chinese", "zh-hant", "zh-tw", "zh-hk":
		return "big5"
	}
	return ""
}

func detectCharsets(data []byte) []chardet.Result {
	sample := data
	if len(sample) > 1024 {
		sample = sample[:1024]
	}
	results, err := chardet.NewTextDetector().DetectAll(sample)
	if err != nil {
		return nil
	}
	return results
}

// overridesLanguageCharset reports whether the detector is confident in another
// CJK encoding and ranks it above preferred. Detections outside the CJK family
// do not count: chardet reads short Korean text as KOI8-R at 98.
func overridesLanguageCharset(results []chardet.Result, preferred string) bool {
	best, preferredConfidence := 0, 0
	for _, res := range results {
		switch label := canonicalCharsetLabel(res.Charset); label {
		case canonicalCharsetLabel(preferred):
			preferredConfidence = res.Confidence
		case "gb18030", "gb2312", "gbk", "big5", "shiftjis", "eucjp", "euckr":
			best = max(best, res.Confidence)
		}
	}
	return best >= charsetDetectConfidence && best > preferredConfidence
}

func detectedCharset(results []chardet.Result) string {
	if len(results) == 0 {
		return ""
	}
	res := results[0]
	if res.Charset == "" || res.Confidence < charsetDetectConfidence {
		return ""
	}
	detected := canonicalCharsetLabel(res.Charset)
	// The detector reports the GBK family as GB2312 / GBK; GB18030 is the
	// superset we ship, so both map onto the gb18030 candidate.
	if detected == "gb2312" || detected == "gbk" {
		detected = "gb18030"
	}
	for _, label := range fallbackCharsetLabels {
		if canonicalCharsetLabel(label) == detected {
			return label
		}
	}
	// A confident detection outside the chain (e.g. EUC-JP) still wins: GB18030
	// would otherwise accept those bytes and return mojibake.
	if isRecognizedCharset(res.Charset) {
		return strings.ToLower(res.Charset)
	}
	return ""
}

// nonLatinCharsets maps chardet's names for the Cyrillic, Greek, Arabic and
// Hebrew charsets to decoder labels. chardet gives the ISO name to every Greek
// or Hebrew file without bytes 0x80-0x9F, so that name stands for the Windows
// code page too. Both have the same letters, except for the Greek "Ά" (see
// isISOGreek), and Windows has "₪" where ISO-8859-8 has "¤".
var nonLatinCharsets = map[string]string{
	"windows-1251": "windows-1251",
	"KOI8-R":       "koi8-r",
	"ISO-8859-5":   "iso-8859-5",
	"ISO-8859-6":   "iso-8859-6",
	"windows-1256": "windows-1256",
	"ISO-8859-7":   "windows-1253",
	"windows-1253": "windows-1253",
	"ISO-8859-8":   "windows-1255",
	"ISO-8859-8-I": "windows-1255",
	"windows-1255": "windows-1255",
}

// looksLatin reports whether text, decoded as ISO-8859-1, is spelled like a
// Latin language: accented letters share words with ASCII ones, as in "créé".
// Cyrillic, Greek, Arabic and Hebrew words have no ASCII letters and come out
// like "Ïðèâåò". Latin languages have such words too, but hardly any longer
// than two letters ("þá"), so only longer words count. A single one is not
// enough: it can be "áéíóú".
func looksLatin(text string) bool {
	mixed, accented, last := 0, 0, ""
	for word := range strings.FieldsFuncSeq(text, func(r rune) bool { return !unicode.IsLetter(r) }) {
		hasASCII := strings.ContainsFunc(word, func(r rune) bool { return r < utf8.RuneSelf })
		hasAccented := strings.ContainsFunc(word, func(r rune) bool { return r >= utf8.RuneSelf })
		switch {
		case hasASCII && hasAccented:
			mixed++
		case hasAccented && utf8.RuneCountInString(word) > 2 && word != last:
			accented++
			last = word
		}
	}
	return accented <= max(mixed, 1)
}

// greekAlphaWord matches words such as "Άρθρο". A Greek word has one accent, so
// "Άμήλα", which is "¶μήλα" read as ISO-8859-7, does not match, and neither does
// a list item such as "¶α)".
var greekAlphaWord = regexp.MustCompile(`Ά[α-ω]{2,}(?:\P{L}|$)`)

// isISOGreek reports whether Greek data is ISO-8859-7 rather than Windows-1253.
// Both have the same letters except "Ά", which the wrong one reads as "¶" or "’",
// so the right one gives more words that start with "Ά".
func isISOGreek(data []byte) bool {
	iso, _ := decodeWithCharset(data, "iso-8859-7")
	windows, _ := decodeWithCharset(data, "windows-1253")
	return len(greekAlphaWord.FindAllString(iso, -1)) > len(greekAlphaWord.FindAllString(windows, -1))
}

// detectNonLatinCharsets lists the nonLatinCharsets chardet finds in data, best
// first. Their confidence is not compared with charsetDetectConfidence: most
// Cyrillic and Greek files score far below it.
func detectNonLatinCharsets(data []byte) []string {
	// Skip leading ASCII: it could fill the sample and tells nothing.
	sample := bytes.TrimLeftFunc(data, func(r rune) bool { return r < utf8.RuneSelf })
	results, err := chardet.NewTextDetector().DetectAll(sample[:min(len(sample), 1024)])
	if err != nil {
		return nil
	}
	// chardet returns equal scores in random order, so put windows-125x first.
	slices.SortFunc(results, func(a, b chardet.Result) int {
		return cmp.Or(cmp.Compare(b.Confidence, a.Confidence), strings.Compare(b.Charset, a.Charset))
	})
	var labels []string
	for _, res := range results {
		if label, ok := nonLatinCharsets[res.Charset]; ok {
			if res.Charset == "ISO-8859-7" && isISOGreek(data) {
				labels = append(labels, "iso-8859-7")
			}
			labels = append(labels, label)
		}
	}
	return labels
}

// decodeNonLatinFallback checks the result of the fallback chain. iso-8859-1
// accepts any bytes, so another alphabet ends up there too. If decoded is not
// spelled like a Latin language, the first of the nonLatinCharsets that fits data
// replaces it. Any other result is returned unchanged.
func decodeNonLatinFallback(data []byte, decoded, label string) (string, string) {
	if label != "iso-8859-1" || looksLatin(decoded) {
		return decoded, label
	}
	if text, detected, ok := decodeFirstCharsetMatch(data, detectNonLatinCharsets(data)); ok {
		return text, detected
	}
	return decoded, label
}

var (
	htmlMetaCharsetRe = regexp.MustCompile(`(?i)<meta[^>]*charset\s*=\s*["']?\s*([a-z0-9._+\-]+)`)
	// An XML declaration exists only at the start of a document (XML 1.0
	// §2.8); one quoted later, e.g. in a code sample, declares nothing.
	xmlEncodingRe    = regexp.MustCompile(`(?i)\A[ \t\r\n]*<\?xml[ \t\r\n][^>]*encoding\s*=\s*["']?\s*([a-z0-9._+\-]+)`)
	xmlDeclarationRe = regexp.MustCompile(`(?i)\A[ \t\r\n]*<\?xml(?:[ \t\r\n]|\?)`)
)

func hasXMLDeclaration(data []byte) bool {
	sample := data
	if len(sample) > 1024 {
		sample = sample[:1024]
	}
	return xmlDeclarationRe.Match(sample)
}

func declaresWindows1252(data []byte) bool {
	if len(data) > 1024 {
		data = data[:1024]
	}
	for _, m := range htmlMetaCharsetRe.FindAllSubmatch(data, -1) {
		if _, name := htmlcharset.Lookup(string(m[1])); name == "windows-1252" {
			return true
		}
	}
	for _, m := range xmlEncodingRe.FindAllSubmatch(data, -1) {
		if _, name := htmlcharset.Lookup(string(m[1])); name == "windows-1252" {
			return true
		}
	}
	return false
}

func declaredXMLEncoding(data []byte) string {
	sample := data
	if len(sample) > 1024 {
		sample = sample[:1024]
	}
	m := xmlEncodingRe.FindSubmatch(sample)
	if len(m) > 1 {
		return string(m[1])
	}
	return ""
}

func isHTMLContentType(hint string) bool {
	media := strings.ToLower(strings.TrimSpace(hint))
	if i := strings.IndexByte(media, ';'); i >= 0 {
		media = strings.TrimSpace(media[:i])
	}
	return media == "text/html"
}

func sevenBitEscapeLabel(label string) (decodeLabel, resultLabel string, ok bool) {
	if canonicalCharsetLabel(label) == "hzgb2312" {
		return label, "hzgb2312", true
	}
	if _, name := htmlcharset.Lookup(label); name == "iso-2022-jp" {
		return label, "iso2022jp", true
	}
	return "", "", false
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 0x20
		}
	}
	return string(b)
}

func charsetFromMetaContent(content string) string {
	for i := 0; i < len(content); i++ {
		if c := content[i]; c == '"' || c == '\'' {
			i = skipQuotedSpan(content, i) - 1
			continue
		}
		if i+len("charset") > len(content) || !strings.EqualFold(content[i:i+len("charset")], "charset") {
			continue
		}
		if i > 0 && !strings.ContainsRune("; \t\n\f\r", rune(content[i-1])) {
			continue
		}
		rest := strings.TrimLeft(content[i+len("charset"):], " \t\n\f\r")
		if !strings.HasPrefix(rest, "=") {
			continue
		}
		rest = strings.TrimLeft(rest[1:], " \t\n\f\r")
		val, ok, unterminated := parseMetaCharsetValue(rest)
		if unterminated {
			return ""
		}
		if ok {
			return val
		}
	}
	return ""
}

func skipQuotedSpan(s string, i int) int {
	quote := s[i]
	for i++; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == quote {
			return i + 1
		}
	}
	return len(s)
}

func parseMetaCharsetValue(rest string) (value string, ok bool, unterminated bool) {
	if rest == "" {
		return "", false, false
	}
	if q := rest[0]; q == '"' || q == '\'' {
		rest = rest[1:]
		end := -1
		for j := 0; j < len(rest); j++ {
			if rest[j] == '\\' && j+1 < len(rest) {
				j++
				continue
			}
			if rest[j] == q {
				end = j
				break
			}
		}
		if end < 0 {
			return "", false, true
		}
		val := strings.TrimSpace(rest[:end])
		if val == "" {
			return "", false, false
		}
		return val, true, false
	}
	if cut := strings.IndexAny(rest, "; \t\n\f\r"); cut >= 0 {
		if cut == 0 {
			return "", false, false
		}
		return rest[:cut], true, false
	}
	return rest, true, false
}

// firstHTMLMetaCharset returns the charset declared by the first valid HTML
// <meta> charset declaration with a recognized label, or "" when none is
// present. It tokenizes actual markup so comments, scripts, and attributes
// other than charset/content-type do not count, unknown labels are skipped,
// and an earlier recognized declaration (including utf-8) wins over later ones.
func firstHTMLMetaCharset(data []byte) string {
	sample := data
	if len(sample) > 1024 {
		sample = sample[:1024]
	}
	z := html.NewTokenizer(bytes.NewReader(sample))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken, html.SelfClosingTagToken:
			tagName, hasAttr := z.TagName()
			if !bytes.EqualFold(tagName, []byte("meta")) {
				continue
			}
			charset, content, hasPragma := metaTagCharsetAttrs(z, hasAttr)
			if charset != "" && isRecognizedCharset(charset) {
				return charset
			}
			if hasPragma {
				if label := charsetFromMetaContent(content); label != "" && isRecognizedCharset(label) {
					return label
				}
			}
		}
	}
}

func metaTagCharsetAttrs(z *html.Tokenizer, hasAttr bool) (charset, content string, hasPragma bool) {
	seen := make(map[string]bool)
	for hasAttr {
		var key, val []byte
		key, val, hasAttr = z.TagAttr()
		ks := asciiLower(string(key))
		if seen[ks] {
			continue
		}
		seen[ks] = true
		switch ks {
		case "charset":
			if v := strings.TrimSpace(string(val)); v != "" {
				charset = v
			}
		case "http-equiv":
			if strings.EqualFold(strings.TrimSpace(string(val)), "content-type") {
				hasPragma = true
			}
		case "content":
			content = string(val)
		}
	}
	return charset, content, hasPragma
}

// extractCharsetHint extracts any explicit charset label from hint,
// whether hint is a bare charset ("gb2312") or a media type parameter ("text/plain; charset=gb2312").
func extractCharsetHint(hint string) string {
	hint = strings.TrimSpace(hint)
	if hint == "" {
		return ""
	}
	if !strings.Contains(hint, "/") {
		return hint
	}
	if _, params, err := mime.ParseMediaType(hint); err == nil {
		return strings.TrimSpace(strings.Trim(strings.TrimSpace(params["charset"]), `"'`))
	}
	// Fallback for media types Go's MIME parser rejects (for example a
	// malformed trailing parameter): scan parameters while skipping quoted spans.
	return charsetFromMetaContent(hint)
}

// hasHZShiftedText reports whether data contains an HZ-GB-2312 shifted run
// with payload bytes beyond HZ controls, either closed by ~} or left open at
// EOF (the x/text encoder emits the EOF-open form). Escaped tildes (~~), line
// continuations (~\n), and shift controls alone are not encoded text.
func hasHZShiftedText(data []byte) bool {
	inShift := false
	for i := 0; i < len(data); {
		if data[i] == '~' {
			if i+1 >= len(data) {
				return false
			}
			switch data[i+1] {
			case '~', '\n':
				i += 2
				continue
			case '{':
				inShift = true
				i += 2
				continue
			case '}':
				inShift = false
				i += 2
				continue
			default:
				return false
			}
		}
		if inShift {
			return true
		}
		i++
	}
	return false
}

// utf8BOM is the byte-order mark as it appears once the payload is UTF-8.
var utf8BOM = []byte("\ufeff")

// DecodeToUTF8 converts arbitrary data bytes into UTF-8.
// If data is already valid UTF-8, it returns data untouched with encoding "utf-8",
// except text/html documents whose first recognized meta charset declares a
// 7-bit escape encoding (ISO-2022-JP or HZ-GB-2312): their escape bytes are
// valid UTF-8 but are decoded to UTF-8 before the fast path. application/xhtml+xml
// follows XML rules (BOM, XML declaration, UTF-8 default) and never uses the
// 7-bit HTML meta branch. For invalid UTF-8, a BOM and an explicit charset (hint
// or charset parameter) take precedence; otherwise the DetermineEncoding fallback
// can still honor an HTML meta charset, as it did before this change.
// A leading byte-order mark is dropped on every path so it never leaks into
// the first heading, CSV header, or JSON token.
// hint can be:
//   - An explicit charset label (e.g. "gbk", "gb2312", "big5", from MIME headers)
//   - A MIME Content-Type (e.g. "text/html", "application/xhtml+xml", "text/csv", "text/plain")
//   - Empty string ""
//
// language is the optional dataset language. It only decides between legacy
// encodings when data declares none and is not valid UTF-8.
//
// It returns the decoded UTF-8 bytes and the canonical encoding label used.
func DecodeToUTF8(data []byte, hint string, language ...string) ([]byte, string) {
	decoded, label := decodeToUTF8(data, hint, strings.Join(language, ""))
	return bytes.TrimPrefix(decoded, utf8BOM), label
}

func decodeExplicitHint(data []byte, hintCharset string) ([]byte, string, bool) {
	if hintCharset == "" || canonicalCharsetLabel(hintCharset) == "utf8" || !isRecognizedCharset(hintCharset) {
		return nil, "", false
	}
	decoded, err := decodeWithCharset(data, hintCharset)
	if err != nil {
		return nil, "", false
	}
	return []byte(decoded), canonicalCharsetLabel(hintCharset), true
}

func decodeHTMLSevenBitMeta(data []byte, hint, hintCharset string) ([]byte, string, bool) {
	if hintCharset != "" || hasXMLDeclaration(data) || !isHTMLContentType(hint) {
		return nil, "", false
	}
	htmlEnc := firstHTMLMetaCharset(data)
	if htmlEnc == "" {
		return nil, "", false
	}
	decodeLabel, resultLabel, ok := sevenBitEscapeLabel(htmlEnc)
	if !ok {
		return nil, "", false
	}
	if resultLabel == "hzgb2312" && !hasHZShiftedText(data) {
		return nil, "", false
	}
	decoded, err := decodeWithCharset(data, decodeLabel)
	if err != nil {
		return nil, "", false
	}
	return []byte(decoded), resultLabel, true
}

func decodeToUTF8(data []byte, hint, language string) ([]byte, string) {
	if len(data) == 0 {
		return data, "utf-8"
	}

	// 1. Explicit charset declaration from hint (e.g. email MIME headers).
	// If the caller explicitly declared a non-UTF8 charset, prioritize trying it first.
	// This correctly handles 7-bit ASCII escape encodings like HZ-GB-2312, where bytes are
	// valid ASCII (thus valid UTF-8) but represent encoded Chinese escape sequences.
	// We verify the charset is recognized so unrecognized labels (e.g. "unknown-8bit")
	// do not corrupt UTF-8 text or bypass validation.
	hintCharset := extractCharsetHint(hint)
	if decoded, label, ok := decodeExplicitHint(data, hintCharset); ok {
		return decoded, label
	}

	// 2. BOM prescan (Byte Order Mark).
	// RFC 7303 §3.2 and XML specs define BOM as the authoritative physical encoding signature
	// that overrides conflicting in-band text declarations (e.g. UTF-8 BOM with <?xml encoding="ISO-8859-1"?>).
	// When contentType is "", DetermineEncoding reports certain=true strictly when a physical BOM is present.
	if enc, name, certain := htmlcharset.DetermineEncoding(data, ""); certain && enc != nil {
		// When a BOM identifies the encoding, preserve any U+FFFD in the decoded text.
		if decoded, err := enc.NewDecoder().Bytes(data); err == nil {
			return decoded, name
		}
	}

	// 3. XML declaration check (e.g. <?xml version="1.0" encoding="GB2312"?> in EPUB XHTML).
	// Evaluated before the UTF-8 fast-path so that 7-bit ASCII-compatible escape encodings
	// like HZ-GB-2312 declared in XML are decoded rather than treated as valid ASCII UTF-8.
	if decoded, label, ok := decodeExplicitHint(data, declaredXMLEncoding(data)); ok {
		return decoded, label
	}

	// 3b. HTML meta charset for 7-bit escape encodings (ISO-2022-JP, HZ-GB-2312).
	// Their bytes are valid UTF-8, so honor the first HTML meta declaration before
	// the fast path, but only for text/html documents with no explicit hint and
	// no XML declaration at all. XHTML keeps XML's UTF-8 default, so EPUB
	// chapters are not reinterpreted by an HTML meta tag.
	if decoded, label, ok := decodeHTMLSevenBitMeta(data, hint, hintCharset); ok {
		return decoded, label
	}

	// 4. Fast-path: already valid UTF-8.
	if utf8.Valid(data) {
		return data, "utf-8"
	}

	// 5. Document prescan via DetermineEncoding (handles HTML meta charset, and Content-Type)
	contentType := ""
	if strings.Contains(hint, "/") {
		contentType = hint
	}
	if enc, name, _ := htmlcharset.DetermineEncoding(data, contentType); enc != nil &&
		(name != "windows-1252" || declaresWindows1252(data)) {
		if decoded, err := decodeTransform(data, enc.NewDecoder()); err == nil {
			return []byte(decoded), name
		}
	}

	return decodeLegacyCharset(data, language)
}

func decodeLegacyCharset(data []byte, language string) ([]byte, string) {
	detected := detectCharsets(data)
	preferred := charsetForLanguage(language)
	if preferred != "" && !overridesLanguageCharset(detected, preferred) {
		if decoded, err := decodeWithCharset(data, preferred); err == nil {
			return []byte(decoded), preferred
		}
	}

	if label := detectedCharset(detected); label != "" {
		if decoded, err := decodeWithCharset(data, label); err == nil {
			return []byte(decoded), label
		}
	}

	if decoded, label, ok := decodeFirstCharsetMatch(data, fallbackCharsetLabels); ok {
		decoded, label = decodeNonLatinFallback(data, decoded, label)
		return []byte(decoded), label
	}
	return data, ""
}
