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

// XMLParser turns XML documents into structured text items.

package parser

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"ragflow/internal/parser/charset"
)

const xmlnsURI = "http://www.w3.org/2000/xmlns/"

// maxXMLDepth bounds element nesting during decode. encoding/xml keeps a
// stack entry per open element, and flattening prefixes each leaf with the
// path, so unbounded depth can explode output size.
var maxXMLDepth = 1024

// maxXMLFlatBytes bounds the total flattened text emitted for one document,
// plus the key prefixes held for the open elements while flattening. Exceeding
// it falls back to raw text rather than silently truncating.
var maxXMLFlatBytes = 32 << 20

var (
	errXMLTooDeep      = errors.New("xml: element nesting too deep")
	errXMLFlatTooLarge = errors.New("xml: flattened output too large")
	errXMLOutsideRoot  = xml.UnmarshalError("xml: text outside root element")
)

// XMLParser reads XML files and emits one text item per repeating child
// element, or a single flattened item when the document has no list.
type XMLParser struct {
	charsetLanguage
}

func NewXMLParser() *XMLParser {
	return &XMLParser{}
}

func (p *XMLParser) String() string {
	return "XMLParser"
}

// ParseWithResult decodes XML and emits flattened name: value text items.
// Malformed input is indexed as a single raw-text item so ingestion still
// proceeds. Empty and whitespace-only documents emit one empty text item.
func (p *XMLParser) ParseWithResult(ctx context.Context, filename string, data []byte) ParseResult {
	decoded, encName := charset.DecodeToUTF8(data, "application/xml", p.language)
	file := map[string]any{
		"name":     filename,
		"size":     len(data),
		"encoding": encName,
	}
	if strings.TrimSpace(string(decoded)) == "" {
		return ParseResult{
			File: file,
			JSON: []DocItem{NewTextJSONItem("")},
		}
	}

	root, err := parseXMLTree(decoded)
	if err != nil {
		return ParseResult{
			File: file,
			JSON: []DocItem{NewTextJSONItem(strings.TrimSpace(string(decoded)))},
		}
	}
	if root == nil {
		trimmed := strings.TrimSpace(string(decoded))
		if trimmed == "" || strings.HasPrefix(trimmed, "<") {
			trimmed = ""
		}
		return ParseResult{
			File: file,
			JSON: []DocItem{NewTextJSONItem(trimmed)},
		}
	}

	records, inherited := xmlRecords(root)
	items := make([]DocItem, 0, len(records))
	n := 0
	for _, rec := range records {
		text, err := flattenXMLElem(inherited, rec, &n)
		if err != nil {
			return ParseResult{
				File: file,
				JSON: []DocItem{NewTextJSONItem(strings.TrimSpace(string(decoded)))},
			}
		}
		if text == "" {
			continue
		}
		items = append(items, NewTextJSONItem(text))
	}
	if len(items) == 0 {
		attrs, err := flattenXMLElem(nil, &xmlElem{attrs: inherited}, &n)
		if err != nil {
			attrs = strings.TrimSpace(string(decoded))
		}
		items = []DocItem{NewTextJSONItem(attrs)}
	}
	return ParseResult{File: file, JSON: items}
}

// xmlContent is one child of an element: either character data or a nested
// element, stored in document order.
type xmlContent struct {
	text []byte
	elem *xmlElem
}

type xmlElem struct {
	name    string
	attrs   []xml.Attr
	content []xmlContent
}

// appendText extends the current text run. Comments split one run into many
// tokens, so the run grows in place instead of being copied for each token.
func (el *xmlElem) appendText(text []byte) {
	if len(text) == 0 {
		return
	}
	n := len(el.content)
	if n > 0 && el.content[n-1].elem == nil {
		el.content[n-1].text = append(el.content[n-1].text, text...)
		return
	}
	el.content = append(el.content, xmlContent{text: bytes.Clone(text)})
}

func (el *xmlElem) appendElem(child *xmlElem) {
	el.content = append(el.content, xmlContent{elem: child})
}

func parseXMLTree(data []byte) (*xmlElem, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	// DecodeToUTF8 already produced UTF-8. Honor a leftover encoding=
	// declaration as a no-op so encoding/xml does not reject or re-decode it.
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) {
		return r, nil
	}

	var root *xmlElem
	var stack []*xmlElem
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			el := &xmlElem{
				name:  t.Name.Local,
				attrs: copyXMLAttrs(t.Attr),
			}
			if len(stack) == 0 {
				if root != nil {
					return nil, xml.UnmarshalError("xml: multiple root elements")
				}
				root = el
			} else {
				stack[len(stack)-1].appendElem(el)
			}
			stack = append(stack, el)
			if len(stack) > maxXMLDepth {
				return nil, errXMLTooDeep
			}
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, xml.UnmarshalError("xml: unexpected end element")
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 {
				if len(bytes.TrimSpace(t)) != 0 {
					return nil, errXMLOutsideRoot
				}
				break
			}
			stack[len(stack)-1].appendText(t)
		}
	}
	if len(stack) != 0 {
		return nil, xml.UnmarshalError("xml: unclosed element")
	}
	return root, nil
}

func copyXMLAttrs(attrs []xml.Attr) []xml.Attr {
	if len(attrs) == 0 {
		return nil
	}
	out := make([]xml.Attr, len(attrs))
	for i, attr := range attrs {
		out[i] = xml.Attr{
			Name:  xml.Name{Space: attr.Name.Space, Local: attr.Name.Local},
			Value: attr.Value,
		}
	}
	return out
}

func isXMLNSAttr(attr xml.Attr) bool {
	if attr.Name.Space == "" && attr.Name.Local == "xmlns" {
		return true
	}
	return attr.Name.Space == "xmlns" || attr.Name.Space == xmlnsURI
}

func xmlHasElemChildren(el *xmlElem) bool {
	for i := range el.content {
		if el.content[i].elem != nil {
			return true
		}
	}
	return false
}

func xmlHasNonSpaceText(el *xmlElem) bool {
	for i := range el.content {
		if el.content[i].elem == nil && len(bytes.TrimSpace(el.content[i].text)) != 0 {
			return true
		}
	}
	return false
}

func xmlSoleElemChild(el *xmlElem) *xmlElem {
	var sole *xmlElem
	for i := range el.content {
		child := el.content[i].elem
		if child == nil {
			continue
		}
		if sole != nil {
			return nil
		}
		sole = child
	}
	return sole
}

func appendXMLDataAttrs(dst, attrs []xml.Attr) []xml.Attr {
	for _, attr := range attrs {
		if isXMLNSAttr(attr) {
			continue
		}
		attr.Name.Local = strings.TrimSpace(attr.Name.Local)
		attr.Value = strings.TrimSpace(attr.Value)
		if attr.Name.Local != "" && attr.Value != "" {
			dst = append(dst, attr)
		}
	}
	return dst
}

// xmlRecords unwraps a chain of unique wrapper elements. When a node has two
// or more children that share a local name, those children become one item
// each. Multiple such groups are all kept, in document order, and whatever
// stands between the records becomes items of its own. Otherwise the
// (unwrapped) document is one item.
//
// A unique child that is only a named leaf is not a wrapper: flattening the
// parent keeps that name as a `name: value` line. The second result holds the
// emitting attributes of the unwrapped elements, outermost first, which
// belong to every item so identifying fields are not lost.
func xmlRecords(root *xmlElem) ([]*xmlElem, []xml.Attr) {
	var inherited []xml.Attr
	node := root
	for {
		if recs := splitXMLRecords(node); recs != nil {
			return recs, appendXMLDataAttrs(inherited, node.attrs)
		}
		child := xmlSoleElemChild(node)
		if child == nil || xmlHasNonSpaceText(node) || !xmlHasElemChildren(child) {
			return []*xmlElem{node}, inherited
		}
		inherited = appendXMLDataAttrs(inherited, node.attrs)
		node = child
	}
}

// splitXMLRecords returns nil when node is not a list of records.
func splitXMLRecords(node *xmlElem) []*xmlElem {
	counts := make(map[string]int)
	hasNested := make(map[string]bool)
	for i := range node.content {
		child := node.content[i].elem
		if child == nil {
			continue
		}
		counts[child.name]++
		if xmlHasElemChildren(child) {
			hasNested[child.name] = true
		}
	}
	pureList := len(counts) == 1
	selected := make(map[string]bool)
	for name, n := range counts {
		if n < 2 {
			continue
		}
		// A pure list of the same local name is a record list even when the
		// children are leaves (`<book>Go</book><book>Rust</book>`). Mixed
		// siblings only split when the repeating children themselves have
		// nested elements (rss item, atom entry). Repeated leaves next to
		// other fields (`<author>` twice on a book) stay on one item.
		if pureList || hasNested[name] {
			selected[name] = true
		}
	}
	if len(selected) == 0 {
		return nil
	}
	var out []*xmlElem
	var rest *xmlElem
	for _, c := range node.content {
		if c.elem != nil && selected[c.elem.name] {
			out = append(out, c.elem)
			rest = nil
			continue
		}
		if c.elem == nil && len(bytes.TrimSpace(c.text)) == 0 {
			continue
		}
		if rest == nil {
			rest = &xmlElem{name: node.name}
			out = append(out, rest)
		}
		rest.content = append(rest.content, c)
	}
	return out
}

type xmlFlatAcc struct {
	lines []string
	n     int
	held  int // bytes of key prefixes held by the current recursion path
}

func (a *xmlFlatAcc) add(line string) error {
	extra := len(line)
	if len(a.lines) > 0 {
		extra++
	}
	if a.n+a.held+extra > maxXMLFlatBytes {
		return errXMLFlatTooLarge
	}
	a.n += extra
	a.lines = append(a.lines, line)
	return nil
}

// hold counts a nested key while its element is being flattened. Every key on
// the path stays live, so long names can exhaust memory without any output.
func (a *xmlFlatAcc) hold(key string) error {
	if a.n+a.held+len(key) > maxXMLFlatBytes {
		return errXMLFlatTooLarge
	}
	a.held += len(key)
	return nil
}

func (a *xmlFlatAcc) release(key string) {
	a.held -= len(key)
}

// flattenXMLElem puts the inherited attributes before the element's own lines.
// An element with no lines of its own flattens to nothing, and the inherited
// attributes are not formatted for it: a list can hold many empty records.
func flattenXMLElem(inherited []xml.Attr, el *xmlElem, n *int) (string, error) {
	own := xmlFlatAcc{n: *n}
	if err := writeXMLFlat("", el, &own); err != nil {
		return "", err
	}
	if len(own.lines) == 0 {
		return "", nil
	}
	if len(inherited) == 0 {
		*n = own.n
		return strings.Join(own.lines, "\n"), nil
	}
	acc := xmlFlatAcc{n: own.n}
	for _, attr := range inherited {
		if err := acc.add(attr.Name.Local + ": " + attr.Value); err != nil {
			return "", err
		}
	}
	if acc.n+1 > maxXMLFlatBytes {
		return "", errXMLFlatTooLarge
	}
	acc.n++
	acc.lines = append(acc.lines, own.lines...)
	*n = acc.n
	return strings.Join(acc.lines, "\n"), nil
}

func writeXMLAttrs(prefix string, attrs []xml.Attr, acc *xmlFlatAcc) error {
	for _, attr := range attrs {
		if isXMLNSAttr(attr) {
			continue
		}
		key := xmlFlatKey(prefix, attr.Name.Local)
		val := strings.TrimSpace(attr.Value)
		if key == "" || val == "" {
			continue
		}
		if err := acc.add(key + ": " + val); err != nil {
			return err
		}
	}
	return nil
}

func writeXMLFlat(prefix string, el *xmlElem, acc *xmlFlatAcc) error {
	if err := writeXMLAttrs(prefix, el.attrs, acc); err != nil {
		return err
	}
	if !xmlHasElemChildren(el) {
		text := strings.TrimSpace(xmlDirectText(el))
		if text == "" {
			return nil
		}
		if prefix == "" {
			return acc.add(text)
		}
		return acc.add(prefix + ": " + text)
	}
	for i := range el.content {
		c := &el.content[i]
		if c.elem != nil {
			key := xmlFlatKey(prefix, c.elem.name)
			if err := acc.hold(key); err != nil {
				return err
			}
			if err := writeXMLFlat(key, c.elem, acc); err != nil {
				return err
			}
			acc.release(key)
			continue
		}
		text := string(bytes.TrimSpace(c.text))
		if text == "" {
			continue
		}
		if prefix == "" {
			if err := acc.add(text); err != nil {
				return err
			}
			continue
		}
		if err := acc.add(prefix + ": " + text); err != nil {
			return err
		}
	}
	return nil
}

func xmlDirectText(el *xmlElem) string {
	var b strings.Builder
	for i := range el.content {
		if el.content[i].elem == nil {
			b.Write(el.content[i].text)
		}
	}
	return b.String()
}

func xmlFlatKey(prefix, name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return prefix
	}
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}
