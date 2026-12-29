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
	"io"
	"strings"

	"ragflow/internal/parser/charset"
)

const xmlnsURI = "http://www.w3.org/2000/xmlns/"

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

	records := xmlRecords(root)
	items := make([]DocItem, 0, len(records))
	for _, rec := range records {
		text := flattenXMLElem(rec)
		if text == "" {
			continue
		}
		items = append(items, NewTextJSONItem(text))
	}
	if len(items) == 0 {
		items = []DocItem{NewTextJSONItem("")}
	}
	return ParseResult{File: file, JSON: items}
}

type xmlElem struct {
	name     string
	attrs    []xml.Attr
	text     strings.Builder
	children []*xmlElem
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
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, el)
			}
			stack = append(stack, el)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, xml.UnmarshalError("xml: unexpected end element")
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text.Write(t)
			}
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
	if attr.Name.Local == "xmlns" {
		return true
	}
	return attr.Name.Space == "xmlns" || attr.Name.Space == xmlnsURI
}

// xmlRecords unwraps a chain of unique wrapper elements. When a node has two
// or more children that share a local name, those children become one item
// each. Otherwise the (unwrapped) document is one item.
//
// A unique child that is only a named leaf is not a wrapper: flattening the
// parent keeps that name as a `name: value` line.
func xmlRecords(root *xmlElem) []*xmlElem {
	node := root
	for {
		if recs := repeatingXMLChildren(node); len(recs) >= 2 {
			return recs
		}
		if len(node.children) != 1 || strings.TrimSpace(node.text.String()) != "" {
			return []*xmlElem{node}
		}
		child := node.children[0]
		if len(child.children) == 0 {
			return []*xmlElem{node}
		}
		node = child
	}
}

func repeatingXMLChildren(node *xmlElem) []*xmlElem {
	counts := make(map[string]int, len(node.children))
	for _, child := range node.children {
		counts[child.name]++
	}
	pureList := len(counts) == 1
	var repeating string
	for _, child := range node.children {
		if counts[child.name] < 2 {
			continue
		}
		// A pure list of the same local name is a record list even when the
		// children are leaves (`<book>Go</book><book>Rust</book>`). Mixed
		// siblings only split when the repeating children themselves have
		// nested elements (rss item, atom entry). Repeated leaves next to
		// other fields (`<author>` twice on a book) stay on one item.
		if pureList || xmlChildrenHaveElements(node, child.name) {
			repeating = child.name
			break
		}
	}
	if repeating == "" {
		return nil
	}
	out := make([]*xmlElem, 0, counts[repeating])
	for _, child := range node.children {
		if child.name == repeating {
			out = append(out, child)
		}
	}
	return out
}

func xmlChildrenHaveElements(node *xmlElem, name string) bool {
	for _, child := range node.children {
		if child.name == name && len(child.children) > 0 {
			return true
		}
	}
	return false
}

func flattenXMLElem(el *xmlElem) string {
	var lines []string
	writeXMLFlat("", el, &lines)
	return strings.Join(lines, "\n")
}

func writeXMLFlat(prefix string, el *xmlElem, lines *[]string) {
	for _, attr := range el.attrs {
		if isXMLNSAttr(attr) {
			continue
		}
		key := xmlFlatKey(prefix, attr.Name.Local)
		val := strings.TrimSpace(attr.Value)
		if key == "" || val == "" {
			continue
		}
		*lines = append(*lines, key+": "+val)
	}
	text := strings.TrimSpace(el.text.String())
	if len(el.children) == 0 {
		if text == "" {
			return
		}
		if prefix == "" {
			*lines = append(*lines, text)
			return
		}
		*lines = append(*lines, prefix+": "+text)
		return
	}
	if text != "" {
		if prefix == "" {
			*lines = append(*lines, text)
		} else {
			*lines = append(*lines, prefix+": "+text)
		}
	}
	for _, child := range el.children {
		writeXMLFlat(xmlFlatKey(prefix, child.name), child, lines)
	}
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
