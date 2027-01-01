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

import (
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
)

// TestCharsetEncodingSharedLabelContract locks the single-label contract of
// CharsetEncoding: every fallback label the HTML parser may walk (and the
// mail chain ships) resolves through the shared resolver, detector/WHATWG
// spellings fold onto the same encoder, and labels outside the shared
// family (e.g. windows-1252, handled by the HTML prescan layer, or utf-8,
// handled natively by decodeWithCharset) stay out so the two parsers cannot
// drift apart again.
func TestCharsetEncodingSharedLabelContract(t *testing.T) {
	mailLabels := []string{"gb2312", "gbk", "gb18030", "hz-gb-2312", "big5", "shift_jis", "sjis", "euc-kr", "iso-8859-1", "latin1"}
	for _, label := range append(mailLabels, fallbackCharsetLabels...) {
		if _, ok := CharsetEncoding(label); !ok {
			t.Errorf("CharsetEncoding(%q) = (_, false); the shared resolver must cover every mail-chain and HTML-fallback label", label)
		}
	}

	aliases := map[string]string{
		"GB-18030":   "gb18030",
		"GB2312":     "gb2312",
		"Shift_JIS":  "shift_jis",
		"Shift-JIS":  "shift_jis",
		"CP932":      "shift_jis",
		"EUC-KR":     "euc-kr",
		"ISO-8859-1": "iso-8859-1",
		"ISO8859-1":  "iso-8859-1",
		"Latin1":     "latin1",
		" Big5 ":     "big5",
		// Code page 949 labels used by Python, Java and Korean mail systems.
		"CP949":         "euc-kr",
		"ms949":         "euc-kr",
		"UHC":           "euc-kr",
		"x-windows-949": "euc-kr",
	}
	for alias, label := range aliases {
		aliasEnc, aliasOK := CharsetEncoding(alias)
		labelEnc, labelOK := CharsetEncoding(label)
		if !aliasOK || !labelOK || aliasEnc != labelEnc {
			t.Errorf("CharsetEncoding(%q) = (%v, %v), CharsetEncoding(%q) = (%v, %v); alias spelling must fold onto the same encoder", alias, aliasEnc, aliasOK, label, labelEnc, labelOK)
		}
	}

	for _, label := range []string{"windows-1252", "utf-8", "utf-16", "euc-jp", ""} {
		if _, ok := CharsetEncoding(label); ok {
			t.Errorf("CharsetEncoding(%q) = (_, true); labels handled elsewhere (prescan / native utf-8) must not enter the shared resolver", label)
		}
	}
}

// TestDecodeFirstCharsetMatchAcceptance pins the shared walker's contract:
// the first candidate whose decode produces no replacement runes wins and
// reports its own label; when every candidate is rejected the walker
// reports failure so callers apply their own terminal fallback. (utf-8 is
// the deterministic rejecting candidate: the Big5 bytes are invalid UTF-8.)
func TestDecodeFirstCharsetMatchAcceptance(t *testing.T) {
	big5Bytes := []byte{0xA4, 0xA4, 0xA4, 0xE5} // "中文" in Big5

	decoded, label, ok := decodeFirstCharsetMatch(big5Bytes, []string{"utf-8", "big5"})
	if !ok || label != "big5" || decoded != "中文" {
		t.Errorf("decodeFirstCharsetMatch(big5) = (%q, %q, %v); want (中文, big5, true)", decoded, label, ok)
	}

	if _, _, ok := decodeFirstCharsetMatch(big5Bytes, []string{"utf-8"}); ok {
		t.Error("decodeFirstCharsetMatch over a rejecting candidate list must report failure")
	}
}

func TestDecodeToUTF8(t *testing.T) {
	// 1. Empty input passes through
	out, label := DecodeToUTF8(nil, "")
	if len(out) != 0 || label != "utf-8" {
		t.Errorf("empty input: got (%d, %q), want (0, utf-8)", len(out), label)
	}

	// 2. Already UTF-8 passes through without alteration
	utf8Str := "你好，世界！This is valid UTF-8 text."
	out, label = DecodeToUTF8([]byte(utf8Str), "")
	if string(out) != utf8Str || label != "utf-8" {
		t.Errorf("UTF-8 input: got %q (%q), want %q (utf-8)", string(out), label, utf8Str)
	}

	// 3. GBK / GB2312 text
	chinese := "自然语言处理与知识图谱构建"
	gbkBytes, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(chinese))
	if err != nil {
		t.Fatalf("GBK encode: %v", err)
	}
	out, label = DecodeToUTF8(gbkBytes, "text/plain")
	if string(out) != chinese {
		t.Errorf("GBK decode: got %q, want %q", string(out), chinese)
	}
	if label != "gb18030" && label != "gbk" && label != "gb2312" {
		t.Errorf("GBK label: got %q, want gb18030/gbk/gb2312", label)
	}

	// 4. Big5 text
	traditional := "繁體中文測試資料"
	big5Bytes, err := traditionalchinese.Big5.NewEncoder().Bytes([]byte(traditional))
	if err != nil {
		t.Fatalf("Big5 encode: %v", err)
	}
	out, label = DecodeToUTF8(big5Bytes, "")
	if string(out) != traditional {
		t.Errorf("Big5 decode: got %q, want %q", string(out), traditional)
	}

	// 5. Shift-JIS Japanese text
	japaneseText := "日本語テキストのテストです"
	sjisBytes, err := japanese.ShiftJIS.NewEncoder().Bytes([]byte(japaneseText))
	if err != nil {
		t.Fatalf("Shift-JIS encode: %v", err)
	}
	out, _ = DecodeToUTF8(sjisBytes, "")
	if string(out) != japaneseText {
		t.Errorf("Shift-JIS decode: got %q, want %q", string(out), japaneseText)
	}

	// 6. EUC-KR Korean text
	koreanText := "한국어 시험: 이 문서는 EUC-KR로 인코딩되어 있습니다. 서울특별시."
	euckrBytes, err := korean.EUCKR.NewEncoder().Bytes([]byte(koreanText))
	if err != nil {
		t.Fatalf("EUC-KR encode: %v", err)
	}
	out, _ = DecodeToUTF8(euckrBytes, "")
	if string(out) != koreanText {
		t.Errorf("EUC-KR decode: got %q, want %q", string(out), koreanText)
	}

	// 7. EUC-JP Japanese text: not in the fallback chain, so only the
	// detector can pick it; GB18030 would decode it as mojibake.
	eucjpText := "これは日本語のテキストです。東京都千代田区丸の内一丁目。"
	eucjpBytes, err := japanese.EUCJP.NewEncoder().Bytes([]byte(eucjpText))
	if err != nil {
		t.Fatalf("EUC-JP encode: %v", err)
	}
	out, _ = DecodeToUTF8(eucjpBytes, "")
	if string(out) != eucjpText {
		t.Errorf("EUC-JP decode: got %q, want %q", string(out), eucjpText)
	}

	// 8. XML declaration check
	xmlHeader := `<?xml version="1.0" encoding="GB2312"?><html><body><p>章节测试</p></body></html>`
	xmlGBK, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(xmlHeader))
	if err != nil {
		t.Fatalf("XML GBK encode: %v", err)
	}
	out, label = DecodeToUTF8(xmlGBK, "application/xhtml+xml")
	if !strings.Contains(string(out), "章节测试") {
		t.Errorf("XML declaration decode: missing expected text in %q", string(out))
	}
	if label != "gb2312" && label != "gb18030" && label != "gbk" {
		t.Errorf("XML declaration label: got %q", label)
	}
}

func TestDecodeToUTF8_DatasetLanguage(t *testing.T) {
	const longChinese = "这份会议记录是中文的，请确认。"
	tests := []struct {
		language, text, label string
		enc                   encoding.Encoding
	}{
		{"Korean", "회의록", "euc-kr", korean.EUCKR},
		{"Korean", "서울", "euc-kr", korean.EUCKR},
		{"Korean", "가격: 1,000원", "euc-kr", korean.EUCKR},
		{"Korean", "회의록: 2027 예산안 검토 완료", "euc-kr", korean.EUCKR},
		{"Korean", "사랑,사랑,사랑,사랑,사랑。\n", "euc-kr", korean.EUCKR},
		{"ko-KR", "가능", "euc-kr", korean.EUCKR},
		{"Korean", longChinese, "gb18030", simplifiedchinese.GBK},
		{"Japanese", "テスト", "shift_jis", japanese.ShiftJIS},
		{"ja", "これは日本語の文書です。文字コードを確認します。", "euc-jp", japanese.EUCJP},
		{"Japanese", longChinese, "gb18030", simplifiedchinese.GBK},
		{"Traditional Chinese", "會議", "big5", traditionalchinese.Big5},
		{"zh-TW", longChinese, "gb18030", simplifiedchinese.GBK},
		{"Chinese", "面积", "gb18030", simplifiedchinese.GBK},
		{"", "面积", "gb18030", simplifiedchinese.GBK},
	}
	for _, tt := range tests {
		t.Run(tt.language+"/"+tt.text, func(t *testing.T) {
			raw, err := tt.enc.NewEncoder().Bytes([]byte(tt.text))
			if err != nil {
				t.Fatal(err)
			}
			out, label := DecodeToUTF8(raw, "text/plain", tt.language)
			if string(out) != tt.text || label != tt.label {
				t.Errorf("DecodeToUTF8 = (%q, %q), want (%q, %q)", out, label, tt.text, tt.label)
			}
		})
	}
}

func TestDecodeToUTF8_DeclaredCharsetBeatsDatasetLanguage(t *testing.T) {
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("面积"))
	if err != nil {
		t.Fatal(err)
	}
	for hint, data := range map[string][]byte{
		"text/plain; charset=gbk": gbk,
		"text/html":               append([]byte(`<meta charset="gbk">`), gbk...),
		"text/plain":              []byte("面积"),
	} {
		if out, label := DecodeToUTF8(data, hint, "Korean"); !strings.HasSuffix(string(out), "面积") {
			t.Errorf("DecodeToUTF8(hint=%q) = (%q, %q), want 面积", hint, out, label)
		}
	}
}

func TestDecodeToUTF8_HZGB2312Hint(t *testing.T) {
	// HZ-GB-2312 escape sequences (~{...~}) are pure 7-bit ASCII, hence valid UTF-8.
	// An explicit hint must decode via HZ-GB-2312 rather than returning bytes untouched.
	hz := []byte("~{<4Ky~}")
	out, label := DecodeToUTF8(hz, "hz-gb-2312")
	if label != "hzgb2312" && label != "hz-gb-2312" {
		t.Errorf("got label %q, want hzgb2312 or hz-gb-2312", label)
	}
	if string(out) == string(hz) {
		t.Fatal("hint ignored; utf8 fast-path swallowed HZ escapes")
	}
	if !utf8.Valid(out) {
		t.Fatal("decoded HZ output must be valid UTF-8")
	}
}

func TestDecodeToUTF8_XMLStylesheetDoesNotSetEncoding(t *testing.T) {
	const src = `<?xml-stylesheet type="text/xsl" href="style.xsl?encoding=iso-8859-1"?><html><body>café</body></html>`
	out, label := DecodeToUTF8([]byte(src), "application/xhtml+xml")
	if string(out) != src || label != "utf-8" {
		t.Errorf("got (%q, %q), want the input unchanged as utf-8", out, label)
	}
}

func TestDecodeToUTF8_XMLEncoding_HZGB2312(t *testing.T) {
	// XML encoding declaration for HZ-GB-2312 must be evaluated before the UTF-8 fast path.
	xml := []byte("<?xml version=\"1.0\" encoding=\"HZ-GB-2312\"?><html><body>~{<4Ky~}</body></html>")
	out, label := DecodeToUTF8(xml, "application/xhtml+xml")
	if label != "hzgb2312" && label != "hz-gb-2312" {
		t.Errorf("got label %q, want hzgb2312", label)
	}
	if string(out) == string(xml) {
		t.Fatal("XML HZ-GB-2312 declaration ignored; utf8 fast-path swallowed HZ escapes")
	}
}

func TestDecodeToUTF8_HTMLMetaCharset_SevenBitEscapeEncodings(t *testing.T) {
	cases := []struct {
		name   string
		source string
		label  string
		enc    encoding.Encoding
	}{
		{
			name:   "iso-2022-jp meta charset",
			source: `<html><head><meta charset="iso-2022-jp"></head><body>日本語テキスト</body></html>`,
			label:  "iso2022jp",
			enc:    japanese.ISO2022JP,
		},
		{
			name:   "iso-2022-jp http-equiv",
			source: `<html><head><meta http-equiv="Content-Type" content="text/html; charset=ISO-2022-JP"></head><body>日本語テキスト</body></html>`,
			label:  "iso2022jp",
			enc:    japanese.ISO2022JP,
		},
		{
			name:   "iso-2022-jp unquoted uppercase",
			source: `<html><head><META CHARSET=ISO-2022-JP></head><body>日本語テキスト</body></html>`,
			label:  "iso2022jp",
			enc:    japanese.ISO2022JP,
		},
		{
			name:   "iso-2022-jp http-equiv content without semicolon",
			source: `<html><head><meta http-equiv="Content-Type" content="text/html charset=iso-2022-jp"></head><body>日本語テキスト</body></html>`,
			label:  "iso2022jp",
			enc:    japanese.ISO2022JP,
		},
		{
			name:   "csiso2022jp alias",
			source: `<html><head><meta charset="csiso2022jp"></head><body>日本語テキスト</body></html>`,
			label:  "iso2022jp",
			enc:    japanese.ISO2022JP,
		},
		{
			name:   "unknown meta skipped before iso-2022-jp",
			source: `<html><head><meta charset="bogus"><meta charset="iso-2022-jp"></head><body>日本語テキスト</body></html>`,
			label:  "iso2022jp",
			enc:    japanese.ISO2022JP,
		},
		{
			name:   "unknown http-equiv meta skipped before iso-2022-jp",
			source: `<html><head><meta http-equiv="Content-Type" content="text/html; charset=bogus"><meta charset="iso-2022-jp"></head><body>日本語テキスト</body></html>`,
			label:  "iso2022jp",
			enc:    japanese.ISO2022JP,
		},
		{
			name:   "hz-gb-2312 meta charset",
			source: `<html><head><meta charset="hz-gb-2312"></head><body>中文测试</body></html>`,
			label:  "hzgb2312",
			enc:    simplifiedchinese.HZGB2312,
		},
		{
			name:   "hz-gb-2312 single-quoted uppercase",
			source: `<html><head><meta charset='HZ-GB-2312'></head><body>中文测试</body></html>`,
			label:  "hzgb2312",
			enc:    simplifiedchinese.HZGB2312,
		},
		{
			name:   "hz-gb-2312 shifted run open at EOF",
			source: `<html><head><meta charset="hz-gb-2312"></head><body>中文测试`,
			label:  "hzgb2312",
			enc:    simplifiedchinese.HZGB2312,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := tc.enc.NewEncoder().Bytes([]byte(tc.source))
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			if !utf8.Valid(raw) {
				t.Fatalf("test fixture is not 7-bit ASCII: %q", raw)
			}
			out, label := DecodeToUTF8(raw, "text/html")
			if string(out) != tc.source {
				t.Errorf("got %q, want %q", out, tc.source)
			}
			if label != tc.label {
				t.Errorf("label = %q, want %q", label, tc.label)
			}
		})
	}
}

func TestDecodeToUTF8_SevenBitHTMLMetaScopedAndPrecedence(t *testing.T) {
	cases := []struct {
		name string
		src  string
		hint string
	}{
		{
			name: "markdown code fence HZ meta with tilde text",
			src:  "```html\n<meta charset=\"hz-gb-2312\">\n```\n~~strike~~ and a~~b\n",
			hint: "text/markdown",
		},
		{
			name: "markdown code fence ISO meta is ASCII-only",
			src:  "<p>hello</p>\n```html\n<meta charset=\"iso-2022-jp\">\n```\n",
			hint: "text/markdown",
		},
		{
			name: "non-HTML hint does not scan meta",
			src:  "<meta charset=\"hz-gb-2312\">\n~~~\ncode\n~~~\n",
			hint: "text/plain",
		},
		{
			name: "HTML comment meta is ignored",
			src:  "<!-- <meta charset=\"hz-gb-2312\"> --><p>~~x~~</p>",
			hint: "text/html",
		},
		{
			name: "HTML script string meta is ignored",
			src:  "<script>var s='<meta charset=\"hz-gb-2312\">';</script><p>~~x~~</p>",
			hint: "text/html",
		},
		{
			name: "HTML data-charset attribute is ignored",
			src:  "<meta data-charset=\"hz-gb-2312\"><p>~~x~~</p>",
			hint: "text/html",
		},
		{
			name: "first UTF-8 meta wins over later escape meta",
			src:  "<meta charset=\"utf-8\"><meta charset=\"hz-gb-2312\"><p>~~x~~</p>",
			hint: "text/html",
		},
		{
			name: "meta after first 1024 bytes is ignored",
			src:  strings.Repeat(" ", 1025) + "<meta charset=\"iso-2022-jp\"><p>\x1b$BF|K\\8l%F%-%9%H\x1b(B</p>",
			hint: "text/html",
		},
		{
			name: "meta http-equiv non-param charset ignored",
			src:  "<meta http-equiv=\"content-type\" content=\"text/html; xcharset=hz-gb-2312\"><p>~~x~~</p>",
			hint: "text/html",
		},
		{
			name: "explicit UTF-8 HTML hint blocks escape meta",
			src:  "<meta charset=\"iso-2022-jp\"><p>\x1b$BF|K\\8l%F%-%9%H\x1b(B</p>",
			hint: "text/html; charset=utf-8",
		},
		{
			name: "explicit UTF-8 HTML hint with whitespace blocks escape meta",
			src:  "<meta charset=\"iso-2022-jp\"><p>\x1b$BF|K\\8l%F%-%9%H\x1b(B</p>",
			hint: "text/html; charset = utf-8",
		},
		{
			name: "explicit UTF-8 HTML hint with single quotes blocks escape meta",
			src:  "<meta charset=\"iso-2022-jp\"><p>\x1b$BF|K\\8l%F%-%9%H\x1b(B</p>",
			hint: "text/html; charset='utf-8'",
		},
		{
			name: "XML declaration without encoding blocks escape meta",
			src:  "<?xml version=\"1.0\"?><meta charset=\"iso-2022-jp\"><p>\x1b$BF|K\\8l%F%-%9%H\x1b(B</p>",
			hint: "application/xhtml+xml",
		},
		{
			name: "XML declaration without encoding blocks HZ meta tildes",
			src:  "<?xml version=\"1.0\"?><meta charset=\"hz-gb-2312\"><p>~~x~~</p>",
			hint: "application/xhtml+xml",
		},
		{
			name: "XML declaration without encoding blocks HZ meta payload",
			src:  "<?xml version=\"1.0\"?><meta charset=\"hz-gb-2312\"><p>~{VPND2bJT~}</p>",
			hint: "application/xhtml+xml",
		},
		{
			name: "HZ meta without shift-in leaves ASCII tildes unchanged",
			src:  "<html><head><meta charset=\"hz-gb-2312\"></head><body>~~x~~</body></html>",
			hint: "text/html",
		},
		{
			name: "HZ meta with trailing shift-in leaves text unchanged",
			src:  "<meta charset=\"hz-gb-2312\">literal ~{",
			hint: "text/html",
		},
		{
			name: "HZ meta with control-only closed shifts leaves text unchanged",
			src:  "<meta charset=\"hz-gb-2312\">literal ~{~{~}",
			hint: "text/html",
		},
		{
			name: "HZ meta with control-only EOF shifts leaves text unchanged",
			src:  "<meta charset=\"hz-gb-2312\">literal ~{~{",
			hint: "text/html",
		},
		{
			name: "HZ meta with escaped tilde before brace leaves text unchanged",
			src:  "<meta charset=\"hz-gb-2312\">literal ~~{x",
			hint: "text/html",
		},
		{
			name: "HZ meta with continuation-only closed shifts leaves text unchanged",
			src:  "<meta charset=\"hz-gb-2312\">literal ~{~\n~}",
			hint: "text/html",
		},
		{
			name: "HZ meta with continuation-only EOF shifts leaves text unchanged",
			src:  "<meta charset=\"hz-gb-2312\">literal ~{~\n",
			hint: "text/html",
		},
		{
			name: "unknown meta skipped before UTF-8 precedence barrier",
			src:  "<meta charset=\"bogus\"><meta charset=\"utf-8\"><meta charset=\"iso-2022-jp\"><p>\x1b$BF|K\\8l%F%-%9%H\x1b(B</p>",
			hint: "text/html",
		},
		{
			name: "quoted unrelated content parameter is not a charset",
			src:  `<meta http-equiv="content-type" content='text/html; name="charset=hz-gb-2312; x"'><meta charset="utf-8"><p>~{VPND2bJT~}</p>`,
			hint: "text/html",
		},
		{
			name: "escaped quote in quoted content parameter is not a charset",
			src:  `<meta http-equiv="content-type" content='text/html; name="foo\"; charset=hz-gb-2312; x"'><meta charset="utf-8"><p>~{VPND2bJT~}</p>`,
			hint: "text/html",
		},
		{
			name: "declaration-free XHTML keeps UTF-8 over HZ meta",
			src:  `<meta charset="hz-gb-2312"><p>~{VPND2bJT~}</p>`,
			hint: "application/xhtml+xml",
		},
		{
			name: "declaration-free XHTML keeps UTF-8 over ISO-2022-JP meta",
			src:  "<meta charset=\"iso-2022-jp\"><p>\x1b$BF|K\\8l%F%-%9%H\x1b(B</p>",
			hint: "application/xhtml+xml",
		},
		{
			name: "XML declaration in text/html blocks escape meta",
			src:  "<?xml version=\"1.0\"?><meta charset=\"iso-2022-jp\"><p>\x1b$BF|K\\8l%F%-%9%H\x1b(B</p>",
			hint: "text/html",
		},
		{
			name: "XML UTF-8 declaration blocks escape meta",
			src:  "<?xml version=\"1.0\" encoding=\"UTF-8\"?><meta charset=\"iso-2022-jp\"><p>\x1b$BF|K\\8l%F%-%9%H\x1b(B</p>",
			hint: "application/xhtml+xml",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, label := DecodeToUTF8([]byte(tc.src), tc.hint)
			if string(out) != tc.src || label != "utf-8" {
				t.Errorf("got (%q, %q), want the input unchanged as utf-8", out, label)
			}
		})
	}
}

func TestHasHZShiftedText(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"lone shift-in", []byte("literal ~{"), false},
		{"empty shift", []byte("~{~}"), false},
		{"shift open at EOF", []byte("~{VPND2bJT"), true},
		{"closed shift", []byte("~{VPND2bJT~}"), true},
		{"empty shift before real shift", []byte("~{~}~{VPND2bJT"), true},
		{"control-only closed shifts", []byte("literal ~{~{~}"), false},
		{"control-only EOF shifts", []byte("literal ~{~{"), false},
		{"nested shift before payload", []byte("~{~{VPND2bJT"), true},
		{"escaped tilde before brace", []byte("literal ~~{x"), false},
		{"escaped tilde before real shift", []byte("literal ~~~{VPND2bJT"), true},
		{"closed continuation-only shift", []byte("literal ~{~\n~}"), false},
		{"EOF continuation-only shift", []byte("literal ~{~\n"), false},
		{"continuation before payload", []byte("literal ~{~\nVPND2bJT"), true},
		{"escaped tilde inside shift", []byte("literal ~{~~~}"), false},
		{"many shift-ins without payload", []byte(strings.Repeat("~{", 10000)), false},
	}
	for _, tc := range cases {
		if got := hasHZShiftedText(tc.data); got != tc.want {
			t.Errorf("%s: hasHZShiftedText = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestExtractCharsetHint(t *testing.T) {
	cases := []struct {
		hint string
		want string
	}{
		{"gbk", "gbk"},
		{"text/html", ""},
		{"text/html; charset=utf-8", "utf-8"},
		{"text/html; charset = utf-8", "utf-8"},
		{`text/html; charset = "UTF-8"`, "UTF-8"},
		{"text/html; charset='utf-8'", "utf-8"},
		{"text/html; charset = 'iso-2022-jp'", "iso-2022-jp"},
		{`text/html; name="charset=gbk"; charset=utf-8`, "utf-8"},
		{"text/plain; CHARSET=cp949; name=x", "cp949"},
		{"text/html; charset = iso-2022-jp", "iso-2022-jp"},
		{"text/html; charset=gbk; foo", "gbk"},
		{"text/plain; name=charset; charset=iso-2022-jp; foo", "iso-2022-jp"},
		{"text/plain; charset=; charset=gbk; foo", "gbk"},
		{`text/plain; charset=""; charset=gbk; foo`, "gbk"},
		{`text/plain; charset=" "; bad`, ""},
		{`text/plain; charset=" "; charset=iso-2022-jp; bad`, "iso-2022-jp"},
		{`text/html; title="x; charset=utf-8"; charset=iso-2022-jp; bad`, "iso-2022-jp"},
		{`text/html; title="x; charset=utf-8"; bad`, ""},
		{`text/html; title="x\"; charset=utf-8"; bad`, ""},
		{"text/plain; name=Ⱥ; charset", ""},
		{"text/plain; name=Ⱥ; charset=iso-2022-jp; foo", "iso-2022-jp"},
	}
	for _, tc := range cases {
		if got := extractCharsetHint(tc.hint); got != tc.want {
			t.Errorf("extractCharsetHint(%q) = %q, want %q", tc.hint, got, tc.want)
		}
	}
}

func TestDecodeToUTF8_SpacedNonUTf8HintStillDecodes(t *testing.T) {
	src := "日本語テキスト"
	raw, err := japanese.ISO2022JP.NewEncoder().Bytes([]byte(src))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	for _, hint := range []string{
		"text/plain; charset = iso-2022-jp",
		"text/plain; charset='iso-2022-jp'",
		"text/plain; name=charset; charset=iso-2022-jp; foo",
		"text/plain; name=Ⱥ; charset=iso-2022-jp; foo",
		`text/html; title="x; charset=utf-8"; charset=iso-2022-jp; bad`,
		`text/plain; charset=" "; charset=iso-2022-jp; bad`,
	} {
		out, label := DecodeToUTF8(raw, hint)
		if string(out) != src || label != "iso2022jp" {
			t.Errorf("hint %q: got (%q, %q), want source decoded as iso2022jp", hint, out, label)
		}
	}
}

func TestDecodeToUTF8_WhitespaceOnlyQuotedHintFallsBackToUTF8(t *testing.T) {
	input := []byte("plain ASCII")
	out, label := DecodeToUTF8(input, `text/plain; charset=" "; bad`)
	if string(out) != string(input) || label != "utf-8" {
		t.Errorf("got (%q, %q), want (%q, utf-8)", out, label, input)
	}
}

func TestDecodeToUTF8_MalformedHintWithQuotedCharsetDoesNotBlockMeta(t *testing.T) {
	isoSrc := `<meta charset="iso-2022-jp">日本語テキスト`
	isoRaw, err := japanese.ISO2022JP.NewEncoder().Bytes([]byte(isoSrc))
	if err != nil {
		t.Fatalf("encode ISO-2022-JP: %v", err)
	}
	hzSrc := `<meta charset="hz-gb-2312">中文测试`
	hzRaw, err := simplifiedchinese.HZGB2312.NewEncoder().Bytes([]byte(hzSrc))
	if err != nil {
		t.Fatalf("encode HZ-GB-2312: %v", err)
	}
	hint := `text/html; title="x; charset=utf-8"; bad`
	if out, label := DecodeToUTF8(isoRaw, hint); string(out) != isoSrc || label != "iso2022jp" {
		t.Errorf("ISO with malformed quoted hint: got (%q, %q), want (%q, iso2022jp)", out, label, isoSrc)
	}
	if out, label := DecodeToUTF8(hzRaw, hint); string(out) != hzSrc || label != "hzgb2312" {
		t.Errorf("HZ with malformed quoted hint: got (%q, %q), want (%q, hzgb2312)", out, label, hzSrc)
	}
}

func TestDecodeToUTF8_HZContinuationBeforePayload(t *testing.T) {
	raw := []byte("<meta charset=\"hz-gb-2312\">~{~\nVPND2bJT")
	want := "<meta charset=\"hz-gb-2312\">中文测试"
	out, label := DecodeToUTF8(raw, "text/html")
	if string(out) != want || label != "hzgb2312" {
		t.Errorf("got (%q, %q), want (%q, hzgb2312)", out, label, want)
	}
}

// An XML declaration is only an XML declaration at the very start of a
// document (XML 1.0 §2.8). A UTF-8 Markdown or text file that quotes one in a
// code sample keeps its UTF-8 text instead of being re-decoded under the
// quoted label.
func TestDecodeToUTF8_QuotedXMLDeclarationDoesNotOverrideUTF8(t *testing.T) {
	for _, heading := range []string{"# 配置示例 café", "# Résumé café"} {
		for _, enc := range []string{"ISO-8859-1", "latin1", "windows-1252", "GBK"} {
			src := heading + "\n\n```xml\n<?xml version=\"1.0\" encoding=\"" + enc + "\"?>\n<config/>\n```\n"
			for _, hint := range []string{"text/markdown", "text/plain", "text/csv", "application/json", ""} {
				out, label := DecodeToUTF8([]byte(src), hint)
				if string(out) != src || label != "utf-8" {
					t.Errorf("heading=%q encoding=%q hint=%q: got (%q, %q), want the input unchanged as utf-8", heading, enc, hint, out, label)
				}
			}
		}
	}
}

// A declaration that does open the document still decides its encoding, also
// after leading whitespace.
func TestDecodeToUTF8_LeadingXMLDeclarationStillDecides(t *testing.T) {
	const body = "<html><body><p>章节测试</p></body></html>"
	for _, prefix := range []string{"", "\n", " \r\n"} {
		raw, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(prefix + `<?xml version="1.0" encoding="GB2312"?>` + body))
		if err != nil {
			t.Fatalf("GBK encode: %v", err)
		}
		out, label := DecodeToUTF8(raw, "application/xhtml+xml")
		if !strings.HasSuffix(string(out), body) || label != "gb2312" {
			t.Errorf("prefix %q: got (%q, %q), want the GB2312 body decoded", prefix, out, label)
		}
	}
	latin1 := append([]byte(`<?xml version="1.0" encoding="ISO-8859-1"?><p>caf`), 0xe9, '<', '/', 'p', '>')
	if out, label := DecodeToUTF8(latin1, "application/xhtml+xml"); string(out) != `<?xml version="1.0" encoding="ISO-8859-1"?><p>café</p>` || label != "iso88591" {
		t.Errorf("ISO-8859-1 declaration: got (%q, %q)", out, label)
	}
}

func TestDecodeToUTF8_UnrecognizedHint_UTF8Payload(t *testing.T) {
	// Unrecognized charset labels (e.g. unknown-8bit from MIME) must not trigger
	// a bogus latin-1 decode or corrupt valid UTF-8 input.
	utf8Text := []byte("这是一段标准的UTF-8中文内容")
	out, label := DecodeToUTF8(utf8Text, "unknown-8bit")
	if label != "utf-8" {
		t.Errorf("got label %q, want utf-8", label)
	}
	if string(out) != string(utf8Text) {
		t.Errorf("unrecognized hint corrupted UTF-8 text; got %q, want %q", string(out), string(utf8Text))
	}
}

func TestDecodeToUTF8_BOMOverridesConflictingXMLDeclaration(t *testing.T) {
	// RFC 7303: UTF-8 BOM (\xef\xbb\xbf) takes precedence over a conflicting XML declaration (e.g. ISO-8859-1).
	conflictXML := append([]byte("\xef\xbb\xbf"), []byte(`<?xml version="1.0" encoding="ISO-8859-1"?><html><body>中文测试内容</body></html>`)...)
	out, label := DecodeToUTF8(conflictXML, "application/xhtml+xml")
	if label != "utf-8" {
		t.Errorf("got label %q, want utf-8", label)
	}
	if !strings.Contains(string(out), "中文测试内容") {
		t.Fatalf("UTF-8 BOM was overridden by XML ISO-8859-1; got: %s", string(out))
	}
}

func TestDecodeToUTF8_UTF16LEBOM(t *testing.T) {
	// UTF-16LE with BOM (\xff\xfe) must decode to valid UTF-8.
	src := "UTF-16LE 中文测试"
	utf16Bytes, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(src))
	if err != nil {
		t.Fatalf("UTF-16 encode: %v", err)
	}
	out, label := DecodeToUTF8(utf16Bytes, "text/plain")
	if label != "utf-16le" {
		t.Errorf("got label %q, want utf-16le", label)
	}
	if !strings.Contains(string(out), src) {
		t.Errorf("got %q, want containing %q", string(out), src)
	}
}

// A byte-order mark marks the encoding; it is not content. Python's
// decode_text drops it, so a leading U+FEFF must not reach the parsers.
func TestDecodeToUTF8_DropsByteOrderMark(t *testing.T) {
	src := "name,备注\n"
	utf16le, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(src))
	if err != nil {
		t.Fatalf("UTF-16LE encode: %v", err)
	}
	utf16be, err := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(src))
	if err != nil {
		t.Fatalf("UTF-16BE encode: %v", err)
	}
	cases := []struct {
		name  string
		data  []byte
		label string
	}{
		{"utf-8", append([]byte("\xef\xbb\xbf"), src...), "utf-8"},
		{"utf-16le", utf16le, "utf-16le"},
		{"utf-16be", utf16be, "utf-16be"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, label := DecodeToUTF8(tc.data, "text/plain")
			if string(out) != src {
				t.Errorf("got %q, want %q", out, src)
			}
			if label != tc.label {
				t.Errorf("got label %q, want %q", label, tc.label)
			}
		})
	}
}

func TestDecodeToUTF8_PreservesReplacementRuneWithBOM(t *testing.T) {
	const src = "name,notes\nWidget,previously decoded \ufffd; 検品済み\n"
	for _, tc := range []struct {
		label string
		order unicode.Endianness
	}{
		{"utf-16le", unicode.LittleEndian},
		{"utf-16be", unicode.BigEndian},
	} {
		t.Run(tc.label, func(t *testing.T) {
			data, err := unicode.UTF16(tc.order, unicode.UseBOM).NewEncoder().Bytes([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			out, label := DecodeToUTF8(data, "text/csv")
			if string(out) != src || label != tc.label {
				t.Fatalf("DecodeToUTF8 = (%q, %q), want (%q, %q)", out, label, src, tc.label)
			}
		})
	}
}

func TestDecodeToUTF8_KeepsNonLeadingZeroWidthNoBreakSpace(t *testing.T) {
	src := "a\ufeffb"
	out, _ := DecodeToUTF8([]byte(src), "text/plain")
	if string(out) != src {
		t.Errorf("got %q, want %q", out, src)
	}
}

func TestDecodeToUTF8_CP932Hint(t *testing.T) {
	// CP932 mail body with a Windows extension (0x8740 is ①).
	raw := []byte{0x89, 0xef, 0x8b, 0x63, 0x87, 0x40}
	got, label := DecodeToUTF8(raw, "cp932")
	if string(got) != "会議①" || label != "cp932" {
		t.Fatalf("got (%q, %q), want (会議①, cp932)", got, label)
	}
}

// TestDecodeToUTF8_CP949Hint covers a payload declared with a code page 949
// label. The label is not a WHATWG label, so before it was resolved the
// declared charset was skipped and the short Korean text fell through to the
// GB18030 fallback (returning Chinese characters). The text includes "똠",
// which exists only in code page 949, not in strict EUC-KR.
func TestDecodeToUTF8_CP949Hint(t *testing.T) {
	const want = "똠방각하 회의 안내"
	raw, err := korean.EUCKR.NewEncoder().Bytes([]byte(want))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	for _, hint := range []string{"cp949", "CP949", "ms949", "x-windows-949", "text/plain; charset=cp949"} {
		got, label := DecodeToUTF8(raw, hint)
		wantLabel := canonicalCharsetLabel(extractCharsetHint(hint))
		if string(got) != want || label != wantLabel {
			t.Errorf("DecodeToUTF8(hint=%q) = (%q, %q), want (%q, %q)", hint, got, label, want, wantLabel)
		}
	}
}

func TestDecodeWithCharset_ValidUTF8WithReplacementChar(t *testing.T) {
	// Valid UTF-8 containing a literal U+FFFD (0xEF 0xBF 0xBD) must be accepted
	// rather than rejected as invalid UTF-8 and sent into fallback decoders.
	const want = "price: \ufffd100"
	payload := []byte(want)

	for _, cs := range []string{"utf-8", "UTF-8", ""} {
		got, err := decodeWithCharset(payload, cs)
		if err != nil || got != want {
			t.Errorf("decodeWithCharset(%q, %q) = (%q, %v), want (%q, nil)", payload, cs, got, err, want)
		}
	}

	got, label, ok := decodeFirstCharsetMatch(payload, []string{"utf-8", "gb18030", "iso-8859-1"})
	if !ok || label != "utf-8" || got != want {
		t.Errorf("decodeFirstCharsetMatch = (%q, %q, %v), want (%q, %q, true)", got, label, ok, want, "utf-8")
	}

	// Genuinely invalid UTF-8 byte sequences must still be rejected.
	for _, invalid := range [][]byte{{0xff, 0xfe}, {0xe4, 0xb8}, {0xA4, 0xA4, 0xA4, 0xE5}} {
		if _, err := decodeWithCharset(invalid, "utf-8"); err == nil {
			t.Errorf("decodeWithCharset(%x, \"utf-8\") succeeded, want error", invalid)
		}
	}
}

// TestDecodeToUTF8_UndeclaredCharset covers files saved in a legacy code page
// without any declaration. chardet names the Cyrillic, Greek, Arabic and Hebrew
// charsets, but scores them below charsetDetectConfidence. The CJK and Latin files
// are those that such a guess would garble: the CJK decoders have to run before it,
// and Latin text has to keep its accents.
func TestDecodeToUTF8_UndeclaredCharset(t *testing.T) {
	cases := []struct {
		name  string
		hint  string
		enc   encoding.Encoding
		label string
		text  string
	}{
		{"russian csv", "text/plain", charmap.Windows1251, "windows-1251", "Наименование;Количество;Цена\r\nБолт М8;100;12,50\r\nГайка М8;250;4,20\r\nСаморез;1000;0,95\r\n"},
		{"russian short values", "text/plain", charmap.Windows1251, "windows-1251", "id;Оплачено\r\n1;Да\r\n2;Нет\r\n3;Да\r\n"},
		{"russian text", "text/plain", charmap.Windows1251, "windows-1251", "Гарантийный срок на оборудование составляет двенадцать месяцев со дня передачи товара покупателю."},
		{"russian koi8-r", "text/plain", charmap.KOI8R, "koi8-r", "Поставщик обязан устранить недостатки в течение десяти рабочих дней."},
		{"ukrainian text", "text/plain", charmap.Windows1251, "windows-1251", "Гарантійний строк на обладнання становить дванадцять місяців з дня передачі товару покупцеві."},
		{"greek text", "text/plain", charmap.Windows1253, "windows-1253", "Άρθρο 5. Η εγγύηση του εξοπλισμού είναι δώδεκα μήνες από την ημερομηνία παράδοσης."},
		{"greek text iso-8859-7", "text/plain", charmap.ISO8859_7, "iso-8859-7", "Άρθρο 5. Η εγγύηση του εξοπλισμού είναι δώδεκα μήνες από την ημερομηνία παράδοσης."},
		{"greek text with paragraph signs", "text/plain", charmap.Windows1253, "windows-1253", "¶Ο πωλητής εγγυάται το προϊόν (Άρθρο 5).\r\n¶Η εγγύηση δεν καλύπτει:\r\n¶α) ζημιές από νερό,\r\n¶β) ζημιές από φωτιά,\r\n¶βλάβες από πτώση\r\n¶και φθορά."},
		{"arabic text", "text/plain", charmap.Windows1256, "windows-1256", "مدة الضمان على المعدات اثنا عشر شهرا من تاريخ تسليم البضاعة إلى المشتري."},
		{"hebrew text", "text/plain", charmap.Windows1255, "windows-1255", "תקופת האחריות על הציוד היא שנים עשר חודשים מיום מסירת הטובין לקונה."},
		{"long ASCII table before the text", "text/plain", charmap.Windows1251, "windows-1251", strings.Repeat("1001;22;17;4;9\r\n", 100) + "Итого по складу;Количество принятых и отгруженных товаров\r\n"},
		{"gbk weekday column", "text/csv", simplifiedchinese.GBK, "gb18030", "id,day\r\n1,周三\r\n2,周四\r\n3,周五\r\n"},
		{"half-width katakana bank rows", "text/csv", japanese.ShiftJIS, "shift_jis", "2,0001,001,1,1234567,ﾔﾏﾀﾞ ﾀﾛｳ,10000\r\n2,0001,001,1,1234568,ﾏﾂﾓﾄ ﾊﾅｺ,10001\r\n2,0001,001,1,1234569,ﾐﾔﾓﾄ ﾌﾐｺ,10002\r\n"},
		{"french status column", "text/csv", charmap.ISO8859_1, "iso-8859-1", "id;état\r\n1;créé\r\n2;modifié\r\n3;créé\r\n"},
		{"icelandic message", "text/csv", charmap.ISO8859_1, "iso-8859-1", "Ert þú þá á leiðinni?"},
		{"spanish accents", "text/csv", charmap.ISO8859_1, "iso-8859-1", "id;texto\r\n1;áéíóú\r\n2;áéíóú\r\n"},
		{"spanish text", "text/csv", charmap.ISO8859_1, "iso-8859-1", "También se permiten vocales con acento (áéíóú y àèìòù) según el país."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := tc.enc.NewEncoder().Bytes([]byte(tc.text))
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			got, label := DecodeToUTF8(data, tc.hint)
			if string(got) != tc.text {
				t.Errorf("got %q (%s), want %q", got, label, tc.text)
			}
			if label != tc.label {
				t.Errorf("got label %q, want %q", label, tc.label)
			}
		})
	}
}
