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
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"strings"
)

type docxTOCEntryKey struct {
	anchor string
	text   string
}

// Office Oxide exposes paragraph styles and hyperlinks, but not the field that
// produced the visible text. Read only the main document part for custom TOC
// entries; an ordinary hyperlink to the same bookmark is not field evidence.
func readDOCXTOCFieldEntries(data []byte) map[docxTOCEntryKey]int {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil
	}
	for _, f := range z.File {
		if f.Name != "word/document.xml" {
			continue
		}
		// This is only corroborating metadata; keep custom paragraphs if an
		// unusually large document would need another full XML pass.
		if f.UncompressedSize64 > 64<<20 {
			return nil
		}
		r, err := f.Open()
		if err != nil {
			return nil
		}
		defer r.Close()
		return scanDOCXTOCFieldEntries(r)
	}
	return nil
}

func scanDOCXTOCFieldEntries(r io.Reader) map[docxTOCEntryKey]int {
	const word = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	const strictWord = "http://purl.oclc.org/ooxml/wordprocessingml/main"
	type field struct {
		instruction strings.Builder
		parentTOC   *field
		closed      bool
	}
	type candidate struct {
		key   docxTOCEntryKey
		field *field
	}
	dec := xml.NewDecoder(r)
	var fields []*field
	var candidates []candidate
	var activeTOC, paragraph *field
	var text strings.Builder
	var inBody, inParagraph, inRun, mixed bool
	var hyperlink, anchor string
	isTOC := func(instruction string) bool {
		for name := range strings.FieldsSeq(instruction) {
			return strings.EqualFold(name, "TOC")
		}
		return false
	}
	startTOC := func(f *field) {
		f.parentTOC = activeTOC
		activeTOC = f
	}
	closeField := func() {
		if len(fields) > 0 {
			f := fields[len(fields)-1]
			f.closed = true
			if activeTOC == f {
				activeTOC = f.parentTOC
			}
			fields = fields[:len(fields)-1]
		}
	}
	writeText := func(s string) {
		text.WriteString(s)
		if strings.TrimSpace(s) == "" {
			return
		}
		if anchor == "" && strings.HasPrefix(hyperlink, "_Toc") {
			anchor = "#" + hyperlink
		}
		if activeTOC == nil || (paragraph != nil && paragraph != activeTOC) {
			mixed = true
		}
		paragraph = activeTOC
	}

	for {
		token, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil
		}
		switch t := token.(type) {
		case xml.StartElement:
			if t.Name.Space != word && t.Name.Space != strictWord {
				continue
			}
			if t.Name.Local == "body" {
				inBody = true
			}
			if !inBody {
				continue
			}
			attr := func(local string) string {
				for _, a := range t.Attr {
					if a.Name.Space == t.Name.Space && a.Name.Local == local {
						return a.Value
					}
				}
				return ""
			}
			switch t.Name.Local {
			case "tbl", "txbxContent", "del":
				if dec.Skip() != nil {
					return nil
				}
			case "p":
				inParagraph, mixed = true, false
				paragraph, anchor = nil, ""
				text.Reset()
			case "r":
				inRun = true
			case "hyperlink":
				hyperlink = attr("anchor")
			case "fldSimple":
				f := &field{}
				fields = append(fields, f)
				if isTOC(attr("instr")) {
					startTOC(f)
				}
			case "fldChar":
				switch attr("fldCharType") {
				case "begin":
					fields = append(fields, &field{})
				case "separate":
					if len(fields) != 0 {
						f := fields[len(fields)-1]
						if activeTOC != f && isTOC(f.instruction.String()) {
							startTOC(f)
						}
					}
				case "end":
					closeField()
				}
			case "instrText":
				if len(fields) != 0 {
					var s string
					if dec.DecodeElement(&s, &t) != nil {
						return nil
					}
					f := fields[len(fields)-1]
					f.instruction.WriteString(s)
				}
			case "t":
				if inParagraph && inRun {
					var s string
					if dec.DecodeElement(&s, &t) != nil {
						return nil
					}
					writeText(s)
				}
			case "tab":
				if inParagraph && inRun {
					writeText("\t")
				}
			case "br", "cr":
				if inParagraph && inRun {
					writeText("\n")
				}
			}
		case xml.EndElement:
			if t.Name.Space != word && t.Name.Space != strictWord {
				continue
			}
			switch t.Name.Local {
			case "body":
				inBody = false
				fields, activeTOC = nil, nil
			case "p":
				if anchor != "" && docxTOCPageNumberPattern.MatchString(text.String()) {
					if mixed {
						paragraph = nil
					}
					candidates = append(candidates, candidate{
						key:   docxTOCEntryKey{anchor: anchor, text: strings.TrimSpace(text.String())},
						field: paragraph,
					})
				}
				inParagraph = false
			case "r":
				inRun = false
			case "hyperlink":
				hyperlink = ""
			case "fldSimple":
				closeField()
			}
		}
	}

	entries := make(map[docxTOCEntryKey]int)
	for _, c := range candidates {
		// A matching body paragraph makes the key ambiguous. An
		// unterminated field is not evidence about later paragraphs.
		if c.field == nil || !c.field.closed {
			entries[c.key] = -1
		} else if entries[c.key] >= 0 {
			entries[c.key]++
		}
	}
	return entries
}
