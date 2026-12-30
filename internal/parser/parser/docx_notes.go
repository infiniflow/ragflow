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
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// docxNotes maps the reference to a footnote or endnote to its text. The two
// kinds are numbered apart, so the type of the reference is part of the key.
type docxNotes map[string]string

// docxSentence matches a line that ends like a sentence. The chunkers never
// take such a line for a title.
var docxSentence = regexp.MustCompile(`^.*[.。;；]$`)

// A note needs a space to the text before it and to a word after it.
var (
	docxTextEnd   = regexp.MustCompile(`\S$`)
	docxWordStart = regexp.MustCompile(`^[\pL\pN]`)
)

// docxNotesKey holds the notes of a title or label on its section until the
// table of contents is removed, which looks at the line after each title.
const docxNotesKey = "inline_notes"

// inlineNotes puts each footnote and endnote in brackets where the text first
// refers to it, so that chunking keeps a condition with its sentence.
func (ir *docxIRDocument) inlineNotes() {
	notes := docxNotes{}
	for _, sec := range ir.Sections {
		for _, el := range sec.Elements {
			// office_oxide also emits comments as endnotes, with their own marker.
			if el.Type == "footnote" || el.Type == "endnote" && !strings.HasPrefix(el.Marker, "Comment") {
				// On one line, so that no part of a note looks like a paragraph of the document.
				words := strings.Fields(extractTextFromBlockElements(el.contentBlocks()))
				notes[el.Type+"_ref"+string(el.ID)] = strings.Join(words, " ")
			}
		}
	}
	if len(notes) == 0 {
		return
	}
	for _, sec := range ir.Sections {
		notes.inline(sec.Elements, false)
	}
}

func (notes docxNotes) inline(elements []docxIRElement, inCell bool) {
	for i := range elements {
		el := &elements[i]
		switch el.Type {
		case "paragraph", "heading":
			notes.inlineParagraph(el, inCell)
		case "table":
			for _, row := range el.Rows {
				for _, cell := range row.Cells {
					notes.inline(cell.Content, true)
				}
			}
		case "list":
			notes.inlineList(el.Items, inCell)
		case "text_box":
			blocks := el.contentBlocks()
			notes.inline(blocks, inCell)
			el.Content, _ = json.Marshal(blocks)
		}
	}
}

func (notes docxNotes) inlineList(items []docxIRListItem, inCell bool) {
	for _, item := range items {
		notes.inline(item.Content, inCell)
		if item.Nested != nil {
			notes.inlineList(item.Nested.Items, inCell)
		}
	}
}

// inlineParagraph writes the notes into a sentence, a table cell or a caption.
// Any other line may be a title or a label, which must stay as short as it is:
// its notes follow below it.
func (notes docxNotes) inlineParagraph(el *docxIRElement, inCell bool) {
	runs := el.contentRuns()
	inText := inCell || el.keepsNotesInText(runs)
	var out []docxIRRun
	last := -1 // position of the latest note in out
	for _, run := range runs {
		n := len(out)
		ref := run.Type + string(run.NoteID)
		if text := notes[ref]; text != "" {
			delete(notes, ref)
			text = "(" + text + ")"
			if !inText {
				el.Notes = strings.TrimSpace(el.Notes + " " + text)
				continue
			}
			if n > 0 && docxTextEnd.MatchString(out[n-1].Text) {
				text = " " + text
			}
			out = append(out, docxIRRun{Type: "text", Text: text})
			last = n
			continue
		}
		if run.showsNothing() {
			continue
		}
		if last >= 0 && last == n-1 && docxWordStart.MatchString(run.Text) {
			out[last].Text += " "
		}
		out = append(out, run)
	}
	if last >= 0 {
		el.Content, _ = json.Marshal(out)
	}
}

func (e docxIRElement) keepsNotesInText(runs []docxIRRun) bool {
	line := strings.TrimSpace(joinDOCXIRRuns(runs))
	return line == "" || strings.EqualFold(strings.TrimSpace(e.Style), "Caption") ||
		e.Type == "paragraph" && docxSentence.MatchString(line)
}

// showsNothing is true for an empty run, such as a second reference to a note.
func (r docxIRRun) showsNothing() bool {
	return r.Text == "" && len(r.Content) == 0 && r.Type != "line_break" && r.Type != "image"
}

// placeDOCXNotes gives the notes held by a section a section of their own.
func placeDOCXNotes(sections []map[string]any) []map[string]any {
	for i := len(sections) - 1; i >= 0; i-- {
		if notes, ok := sections[i][docxNotesKey]; ok {
			delete(sections[i], docxNotesKey)
			sections = slices.Insert(sections, i+1, map[string]any{"text": notes, "doc_type_kwd": "text"})
		}
	}
	return sections
}
