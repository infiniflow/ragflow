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
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"

	"ragflow/internal/utility"
)

func TestGetParser_RoutesXML(t *testing.T) {
	p, ft, err := GetParser(utility.FileTypeXML, nil)
	if err != nil {
		t.Fatalf("GetParser(FileTypeXML): %v", err)
	}
	if ft != utility.FileTypeXML {
		t.Fatalf("effective type = %q, want %q", ft, utility.FileTypeXML)
	}
	if _, ok := p.(*XMLParser); !ok {
		t.Fatalf("GetParser returned %T, want *XMLParser", p)
	}
}

func TestXMLParser_RepeatingChildren(t *testing.T) {
	data := []byte(`<?xml version="1.0"?>
<catalog>
  <book id="1">
    <title>Go in Action</title>
    <author>William Kennedy</author>
    <year>2015</year>
  </book>
  <book id="2">
    <title>The Go Programming Language</title>
    <author>Alan Donovan</author>
    <year>2015</year>
  </book>
</catalog>
`)
	res := NewXMLParser().ParseWithResult(t.Context(), "catalog.xml", data)
	assertItemTexts(t, res,
		"id: 1\ntitle: Go in Action\nauthor: William Kennedy\nyear: 2015",
		"id: 2\ntitle: The Go Programming Language\nauthor: Alan Donovan\nyear: 2015",
	)
}

func TestXMLParser_RSSNestedWrappers(t *testing.T) {
	data := []byte(`<rss version="2.0">
  <channel>
    <title>Example Feed</title>
    <link>https://example.com/</link>
    <item>
      <title>First post</title>
      <link>https://example.com/1</link>
      <description>Hello world</description>
    </item>
    <item>
      <title>Second post</title>
      <link>https://example.com/2</link>
    </item>
  </channel>
</rss>
`)
	res := NewXMLParser().ParseWithResult(t.Context(), "feed.rss.xml", data)
	assertItemTexts(t, res,
		"version: 2.0\ntitle: Example Feed\nlink: https://example.com/",
		"version: 2.0\ntitle: First post\nlink: https://example.com/1\ndescription: Hello world",
		"version: 2.0\ntitle: Second post\nlink: https://example.com/2",
	)
}

func TestXMLParser_AtomNestedWrappers(t *testing.T) {
	data := []byte(`<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Example Feed</title>
  <entry>
    <title>Atom-Powered Robots Run Amok</title>
    <id>urn:uuid:1225c695-cfb8-4ebb-aaaa-80da344efa6a</id>
  </entry>
  <entry>
    <title>Second entry</title>
    <id>urn:uuid:2225c695-cfb8-4ebb-aaaa-80da344efa6a</id>
  </entry>
</feed>
`)
	res := NewXMLParser().ParseWithResult(t.Context(), "atom.xml", data)
	assertItemTexts(t, res,
		"title: Example Feed",
		"title: Atom-Powered Robots Run Amok\nid: urn:uuid:1225c695-cfb8-4ebb-aaaa-80da344efa6a",
		"title: Second entry\nid: urn:uuid:2225c695-cfb8-4ebb-aaaa-80da344efa6a",
	)
}

func TestXMLParser_SingleDocumentFlatten(t *testing.T) {
	data := []byte(`<person id="p1">
  <name>Alice</name>
  <contact>
    <email>alice@example.com</email>
    <phone>555-0100</phone>
  </contact>
</person>
`)
	res := NewXMLParser().ParseWithResult(t.Context(), "person.xml", data)
	assertItemTexts(t, res,
		"id: p1\nname: Alice\ncontact.email: alice@example.com\ncontact.phone: 555-0100",
	)
}

func TestXMLParser_SingleRepeatingChildIsDocument(t *testing.T) {
	data := []byte(`<catalog>
  <book id="1">
    <title>Solo</title>
  </book>
</catalog>
`)
	res := NewXMLParser().ParseWithResult(t.Context(), "solo.xml", data)
	assertItemTexts(t, res, "id: 1\ntitle: Solo")
}

func TestXMLParser_NamespacesUseLocalNames(t *testing.T) {
	data := []byte(`<c:catalog xmlns:c="http://example.com/cat" xmlns:dc="http://purl.org/dc/elements/1.1/">
  <c:book dc:id="1">
    <c:title>Go</c:title>
    <dc:creator>Kennedy</dc:creator>
  </c:book>
  <c:book dc:id="2">
    <c:title>Rust</c:title>
    <dc:creator>Klabnik</dc:creator>
  </c:book>
</c:catalog>
`)
	res := NewXMLParser().ParseWithResult(t.Context(), "ns.xml", data)
	assertItemTexts(t, res,
		"id: 1\ntitle: Go\ncreator: Kennedy",
		"id: 2\ntitle: Rust\ncreator: Klabnik",
	)
}

func TestXMLParser_DefaultNamespace(t *testing.T) {
	data := []byte(`<catalog xmlns="http://example.com/cat">
  <book id="1"><title>Go</title></book>
  <book id="2"><title>Rust</title></book>
</catalog>
`)
	res := NewXMLParser().ParseWithResult(t.Context(), "xmlns.xml", data)
	assertItemTexts(t, res, "id: 1\ntitle: Go", "id: 2\ntitle: Rust")
}

func TestXMLParser_QualifiedXMLNSAttrIsData(t *testing.T) {
	res := NewXMLParser().ParseWithResult(t.Context(), "attr.xml",
		[]byte(`<root xmlns="urn:default" xmlns:p="urn:data" p:xmlns="KEEP"><v>x</v></root>`))
	assertItemTexts(t, res, "xmlns: KEEP\nv: x")

	res = NewXMLParser().ParseWithResult(t.Context(), "inherited.xml",
		[]byte(`<root xmlns="urn:default" xmlns:p="urn:data" p:xmlns="KEEP"><r><v>x</v></r><r><v>y</v></r></root>`))
	assertItemTexts(t, res, "xmlns: KEEP\nv: x", "xmlns: KEEP\nv: y")
}

func TestXMLParser_DecodesCharset(t *testing.T) {
	src := `<?xml version="1.0" encoding="GB2312"?><root><msg>中文问题</msg></root>`
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(src))
	if err != nil {
		t.Fatalf("GBK encode: %v", err)
	}
	latinSrc := `<?xml version="1.0" encoding="ISO-8859-1"?><root><city>München</city></root>`
	latin1, err := charmap.ISO8859_1.NewEncoder().Bytes([]byte(latinSrc))
	if err != nil {
		t.Fatalf("ISO-8859-1 encode: %v", err)
	}
	utf16le, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(
		`<?xml version="1.0" encoding="UTF-16"?><root><msg>中文问题</msg></root>`,
	))
	if err != nil {
		t.Fatalf("UTF-16LE encode: %v", err)
	}

	cases := []struct {
		name, encoding, want string
		data                 []byte
	}{
		{"gbk", "gb2312", "msg: 中文问题", gbk},
		{"iso-8859-1", "iso88591", "city: München", latin1},
		{"utf-16le", "utf-16le", "msg: 中文问题", utf16le},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := NewXMLParser().ParseWithResult(t.Context(), "doc.xml", tc.data)
			assertItemTexts(t, res, tc.want)
			if res.File["encoding"] != tc.encoding {
				t.Errorf("encoding = %v, want %q", res.File["encoding"], tc.encoding)
			}
		})
	}
}

func TestXMLParser_UTF8BOM(t *testing.T) {
	data := []byte("\xef\xbb\xbf<root><item>a</item><item>b</item></root>")
	res := NewXMLParser().ParseWithResult(t.Context(), "bom.xml", data)
	assertItemTexts(t, res, "a", "b")
}

func TestXMLParser_EmptyAndWhitespace(t *testing.T) {
	p := NewXMLParser()
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"empty bytes", nil, ""},
		{"whitespace only", []byte("  \n\t  "), ""},
		{"empty root", []byte(`<root/>`), ""},
		{"whitespace root", []byte(`<root>   </root>`), ""},
		{"comment only", []byte(`<!-- nothing here -->`), ""},
		{"empty repeating siblings", []byte(`<root><item> </item><item>  </item></root>`), ""},
		{"skips empty sibling", []byte(`<root><item> </item><item>kept</item><item>  </item></root>`), "kept"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := p.ParseWithResult(t.Context(), "empty.xml", tc.data)
			assertItemTexts(t, res, tc.want)
		})
	}
}

func TestXMLParser_SkipsEmptyElementsInRecord(t *testing.T) {
	data := []byte(`<book id="1"><title>Go</title><note>  </note><blurb/></book>`)
	res := NewXMLParser().ParseWithResult(t.Context(), "book.xml", data)
	assertItemTexts(t, res, "id: 1\ntitle: Go")
}

func TestXMLParser_MalformedFallsBackToRawText(t *testing.T) {
	p := NewXMLParser()
	cases := []struct {
		name, data string
	}{
		{"unclosed", `<catalog><book>`},
		{"truncated", `<root><item>a</item>`},
		{"not xml", `just plain text`},
		{"mismatched tags", `<a></b>`},
		{"unquoted attr", `<root id=1></root>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := p.ParseWithResult(t.Context(), "bad.xml", []byte(tc.data))
			if res.Err != nil {
				t.Fatalf("malformed XML should not fail parse: %v", res.Err)
			}
			assertItemTexts(t, res, strings.TrimSpace(tc.data))
		})
	}
}

func TestXMLParser_CDATAAndEntities(t *testing.T) {
	data := []byte(`<root>
  <item><title><![CDATA[Go & Rust]]></title></item>
  <item><title>A &lt; B &amp; C</title></item>
</root>`)
	res := NewXMLParser().ParseWithResult(t.Context(), "cdata.xml", data)
	assertItemTexts(t, res, "title: Go & Rust", "title: A < B & C")
}

func TestXMLParser_PreservesChildOrderAndRepeatedFields(t *testing.T) {
	data := []byte(`<book>
  <title>Go</title>
  <author>Ann</author>
  <author id="2">Bob</author>
  <year>2015</year>
</book>`)
	res := NewXMLParser().ParseWithResult(t.Context(), "book.xml", data)
	assertItemTexts(t, res, "title: Go\nauthor: Ann\nauthor.id: 2\nauthor: Bob\nyear: 2015")
}

func TestXMLParser_FileMetadata(t *testing.T) {
	data := []byte(`<root><n>v</n></root>`)
	res := NewXMLParser().ParseWithResult(t.Context(), "meta.xml", data)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if res.File["name"] != "meta.xml" {
		t.Errorf("name = %v, want meta.xml", res.File["name"])
	}
	if res.File["size"] != len(data) {
		t.Errorf("size = %v, want %d", res.File["size"], len(data))
	}
	if res.File["encoding"] != "utf-8" {
		t.Errorf("encoding = %v, want utf-8", res.File["encoding"])
	}
}

func TestXMLParser_String(t *testing.T) {
	if got := NewXMLParser().String(); got != "XMLParser" {
		t.Errorf("String() = %q, want XMLParser", got)
	}
}

func TestXMLParser_TextOutsideRootFallsBackToRawText(t *testing.T) {
	p := NewXMLParser()
	cases := []struct {
		name, data string
	}{
		{"trailing", `<root><value>kept</value></root>TRAILING LOST`},
		{"leading", `LEADING TEXT<root><value>kept</value></root>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := p.ParseWithResult(t.Context(), "outside.xml", []byte(tc.data))
			assertItemTexts(t, res, strings.TrimSpace(tc.data))
		})
	}
}

func TestXMLParser_WhitespaceOutsideRootStillParses(t *testing.T) {
	p := NewXMLParser()
	cases := []struct {
		name, data, want string
	}{
		{"leading space", "  \n<root><v>ok</v></root>", "v: ok"},
		{"trailing space", "<root><v>ok</v></root>\n  ", "v: ok"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := p.ParseWithResult(t.Context(), "space.xml", []byte(tc.data))
			assertItemTexts(t, res, tc.want)
		})
	}
}

func TestXMLParser_MixedContentDocumentOrder(t *testing.T) {
	data := []byte(`<root><p>Use <b>two</b> tablets daily.</p></root>`)
	res := NewXMLParser().ParseWithResult(t.Context(), "mixed.xml", data)
	assertItemTexts(t, res, "Use\nb: two\ntablets daily.")
}

func TestXMLParser_UnwrapPreservesAttributes(t *testing.T) {
	data := []byte(`<person id="p1"><contact><email>a@example.com</email></contact></person>`)
	res := NewXMLParser().ParseWithResult(t.Context(), "person.xml", data)
	assertItemTexts(t, res, "id: p1\nemail: a@example.com")
}

func TestXMLParser_MultipleRepeatingGroups(t *testing.T) {
	data := []byte(`<root>
  <book><title>A</title></book>
  <book><title>B</title></book>
  <movie><title>C</title></movie>
  <movie><title>D</title></movie>
</root>`)
	res := NewXMLParser().ParseWithResult(t.Context(), "catalog.xml", data)
	assertItemTexts(t, res, "title: A", "title: B", "title: C", "title: D")
}

func TestXMLParser_MultipleRepeatingGroupsDocumentOrder(t *testing.T) {
	data := []byte(`<root>
  <book><title>A</title></book>
  <movie><title>C</title></movie>
  <book><title>B</title></book>
  <movie><title>D</title></movie>
</root>`)
	res := NewXMLParser().ParseWithResult(t.Context(), "catalog.xml", data)
	assertItemTexts(t, res, "title: A", "title: C", "title: B", "title: D")
}

func TestXMLParser_SiblingsBetweenRecordsAreKept(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want []string
	}{
		{"before", `<root><note>KEEP</note><row><v>A</v></row><row><v>B</v></row></root>`, []string{"note: KEEP", "v: A", "v: B"}},
		{"between and after", `<root><row><v>A</v></row><x>1</x><y>2</y><row><v>B</v></row><z>3</z></root>`, []string{"v: A", "x: 1\ny: 2", "v: B", "z: 3"}},
		{"bare text", `<root>intro<row><v>A</v></row><row><v>B</v></row></root>`, []string{"intro", "v: A", "v: B"}},
		{"repeated leaves", `<root><tag>a</tag><tag>b</tag><row><v>A</v></row><row><v>B</v></row></root>`, []string{"tag: a\ntag: b", "v: A", "v: B"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertItemTexts(t, NewXMLParser().ParseWithResult(t.Context(), "rows.xml", []byte(tc.data)), tc.want...)
		})
	}
}

func TestXMLParser_ContainerAttributesReachEveryRecord(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want []string
	}{
		{"root", `<list id="7"><row><v>A</v></row><row><v>B</v></row></list>`, []string{"id: 7\nv: A", "id: 7\nv: B"}},
		{"outermost first", `<a x="1"><b y="2"><row z="3"><v>A</v></row><row z="4"><v>B</v></row></b></a>`, []string{"x: 1\ny: 2\nz: 3\nv: A", "x: 1\ny: 2\nz: 4\nv: B"}},
		{"empty record adds nothing", `<list id="7"><row/><row><v>B</v></row><row><v>C</v></row></list>`, []string{"id: 7\nv: B", "id: 7\nv: C"}},
		{"only attributes", `<list id="7"><row/><row/></list>`, []string{"id: 7"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertItemTexts(t, NewXMLParser().ParseWithResult(t.Context(), "list.xml", []byte(tc.data)), tc.want...)
		})
	}
}

func TestXMLParser_CommentsDoNotSplitText(t *testing.T) {
	data := `<root><p>` + strings.Repeat("ab<!---->", 1000) + `<b>x</b>tail</p></root>`
	res := NewXMLParser().ParseWithResult(t.Context(), "comments.xml", []byte(data))
	assertItemTexts(t, res, strings.Repeat("ab", 1000)+"\nb: x\ntail")
}

func TestXMLParser_RepeatedLeafSiblingsStayOneRecord(t *testing.T) {
	const n = 4000
	var b strings.Builder
	b.Grow(64 + n*20)
	b.WriteString(`<book><title>Go</title>`)
	for i := 0; i < n; i++ {
		b.WriteString(`<author>A</author>`)
	}
	b.WriteString(`</book>`)
	res := NewXMLParser().ParseWithResult(t.Context(), "authors.xml", []byte(b.String()))
	got := itemTexts(t, res)
	if len(got) != 1 {
		t.Fatalf("got %d items, want 1", len(got))
	}
	if !strings.HasPrefix(got[0], "title: Go\n") {
		t.Fatalf("item prefix = %q, want title: Go", got[0][:min(40, len(got[0]))])
	}
	if strings.Count(got[0], "author: A") != n {
		t.Fatalf("author lines = %d, want %d", strings.Count(got[0], "author: A"), n)
	}
}

func TestXMLParser_ExcessiveNestingFallsBackToRawText(t *testing.T) {
	depth := maxXMLDepth + 1
	data := []byte(strings.Repeat("<n>", depth) + "x" + strings.Repeat("</n>", depth))
	res := NewXMLParser().ParseWithResult(t.Context(), "deep.xml", data)
	assertItemTexts(t, res, string(data))
}

func TestXMLParser_FlatOutputLimitFallsBackToRawText(t *testing.T) {
	orig := maxXMLFlatBytes
	maxXMLFlatBytes = 32
	t.Cleanup(func() { maxXMLFlatBytes = orig })

	over := []byte(`<root><a>hello world this flattened line is too long</a></root>`)
	res := NewXMLParser().ParseWithResult(t.Context(), "over.xml", over)
	assertItemTexts(t, res, string(over))

	under := []byte(`<root><a>ok</a></root>`)
	res = NewXMLParser().ParseWithResult(t.Context(), "under.xml", under)
	assertItemTexts(t, res, "a: ok")
}

func TestXMLParser_HeldKeyPrefixesCountTowardFlatLimit(t *testing.T) {
	orig := maxXMLFlatBytes
	maxXMLFlatBytes = 64
	t.Cleanup(func() { maxXMLFlatBytes = orig })

	// The empty siblings emit nothing, so only the nested keys grow.
	over := "<root><b>ok</b>" + strings.Repeat("<longername><b/>", 5) + strings.Repeat("</longername>", 5) + "</root>"
	res := NewXMLParser().ParseWithResult(t.Context(), "over.xml", []byte(over))
	assertItemTexts(t, res, over)

	// Sibling keys are released before the next one is held.
	var under strings.Builder
	under.WriteString("<root><b>ok</b>")
	for _, c := range "acdefghijk" {
		under.WriteString("<longername" + string(c) + "/>")
	}
	under.WriteString("</root>")
	res = NewXMLParser().ParseWithResult(t.Context(), "under.xml", []byte(under.String()))
	assertItemTexts(t, res, "b: ok")
}

func TestXMLParser_EmptyRecordsDoNotFormatInheritedAttrs(t *testing.T) {
	const (
		attrs   = 1000
		records = 1000
	)
	var doc strings.Builder
	want := make([]string, 0, attrs)
	doc.WriteString("<root")
	for i := 0; i < attrs; i++ {
		name := "a" + strconv.Itoa(i)
		want = append(want, name+": x")
		doc.WriteString(" " + name + `="x"`)
	}
	doc.WriteString(">" + strings.Repeat("<r/>", records) + "</root>")
	data := []byte(doc.String())

	root, err := parseXMLTree(data)
	if err != nil {
		t.Fatalf("parseXMLTree: %v", err)
	}
	recs, inherited := xmlRecords(root)
	if len(recs) != records || len(inherited) != attrs {
		t.Fatalf("xmlRecords = (%d records, %d inherited), want (%d, %d)", len(recs), len(inherited), records, attrs)
	}

	n := 0
	allocs := testing.AllocsPerRun(10, func() {
		n = 0
		for _, rec := range recs {
			text, err := flattenXMLElem(inherited, rec, &n)
			if text != "" || err != nil {
				t.Fatalf("empty record = %q, %v", text, err)
			}
		}
	})
	if allocs >= attrs {
		t.Errorf("%d empty records made %v allocations for %d inherited attributes", records, allocs, attrs)
	}
	if n != 0 {
		t.Errorf("empty records counted %d bytes toward the limit", n)
	}

	res := NewXMLParser().ParseWithResult(t.Context(), "empty.xml", data)
	assertItemTexts(t, res, strings.Join(want, "\n"))
}

func TestXMLParser_InheritedAttrsCountTowardFlatLimit(t *testing.T) {
	orig := maxXMLFlatBytes
	t.Cleanup(func() { maxXMLFlatBytes = orig })

	// Each record flattens to "id: 1\nb: ok", 11 bytes.
	data := `<root id="1"><r><b>ok</b></r><r/><r><b>ok</b></r></root>`
	maxXMLFlatBytes = 22
	res := NewXMLParser().ParseWithResult(t.Context(), "under.xml", []byte(data))
	assertItemTexts(t, res, "id: 1\nb: ok", "id: 1\nb: ok")

	maxXMLFlatBytes = 21
	res = NewXMLParser().ParseWithResult(t.Context(), "over.xml", []byte(data))
	assertItemTexts(t, res, data)
}

func TestXMLRecordsCollectsOnlyEmittingAttrs(t *testing.T) {
	const records = 100
	var doc strings.Builder
	doc.WriteString("<root")
	for i := 0; i < 1000; i++ {
		doc.WriteString(" empty" + strconv.Itoa(i) + `="" blank` + strconv.Itoa(i) + `="  "`)
	}
	doc.WriteString(` xmlns:p="urn:test"><list source="feed">`)
	doc.WriteString(strings.Repeat("<r>value</r>", records))
	doc.WriteString("</list></root>")

	root, err := parseXMLTree([]byte(doc.String()))
	if err != nil {
		t.Fatal(err)
	}
	recs, inherited := xmlRecords(root)
	if len(recs) != records || len(inherited) != 1 {
		t.Fatalf("xmlRecords = (%d records, %d inherited), want (%d, 1)", len(recs), len(inherited), records)
	}
	if attr := inherited[0]; attr.Name.Local != "source" || attr.Value != "feed" {
		t.Fatalf("unexpected inherited attribute %v", attr)
	}
}
