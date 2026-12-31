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

// Package parser: this file holds the pure-Go office_oxide IR data
// model and JSON helpers shared by the DOCX and presentation parsers.
// It is intentionally cgo-free so that postprocessing
// (docx_postprocess.go), per-slide section building (pptx_ir.go), and
// unit tests run without the office_oxide native library. The cgo
// boundary lives in docx_parser.go / pptx_parser.go
// (officeOxide.OpenFromBytes).

package parser

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"ragflow/internal/entity"
	"ragflow/internal/parser/tableutil"
)

// --- office_oxide IR types (local copy, independent of deepdoc) ---

type docxIRDocument struct {
	Sections []docxIRSection `json:"sections"`
}

type docxIRSection struct {
	Title           string             `json:"title"`
	Elements        []docxIRElement    `json:"elements"`
	Header          docxIRHeaderFooter `json:"header"`
	Footer          docxIRHeaderFooter `json:"footer"`
	FirstPageHeader docxIRHeaderFooter `json:"first_page_header"`
	FirstPageFooter docxIRHeaderFooter `json:"first_page_footer"`
	EvenPageHeader  docxIRHeaderFooter `json:"even_page_header"`
	EvenPageFooter  docxIRHeaderFooter `json:"even_page_footer"`
}

type docxIRHeaderFooter struct {
	Content []docxIRElement `json:"content"`
}

type docxIRElement struct {
	Type    string           `json:"type"`    // "paragraph", "heading", "table", "image", "list", "text_box", ...
	Level   int              `json:"level"`   // heading level (1-6) or list nesting level
	Style   string           `json:"style"`   // Word style name (e.g. "Normal", "Heading 1")
	Caption string           `json:"-"`       // table title, set by nameTables
	Content json.RawMessage  `json:"content"` // rich text runs or block-level content; decoded per type
	Text    string           `json:"text"`    // payload of a bare "text" block; not part of the current IR schema
	Data    []byte           `json:"data"`    // raw image bytes (for "image" type)
	Rows    []docxIRRow      `json:"rows"`    // table rows
	Ordered bool             `json:"ordered"` // true=numbered list, false=bullet list (for "list" type)
	Items   []docxIRListItem `json:"items"`   // list items (for "list" type)
	ID      json.RawMessage  `json:"id"`      // number of a "footnote" or "endnote"
	Marker  string           `json:"marker"`  // mark of a note, or "Comment (author)"

	// Notes follow the text of a title or label. Set by inlineNotes.
	Notes string `json:"inline_notes"`
}

// contentRuns decodes Content as flat text runs (paragraph/heading type).
func (e docxIRElement) contentRuns() []docxIRRun {
	var runs []docxIRRun
	if len(e.Content) > 0 {
		_ = json.Unmarshal(e.Content, &runs)
	}
	return runs
}

// contentBlocks decodes Content as block-level elements (text_box type,
// list-item content, or table-cell content). Blocks may be plain paragraphs
// or compound elements (table, list, nested text_box); callers flatten each
// block via docxElementText so non-paragraph blocks are not silently
// dropped.
func (e docxIRElement) contentBlocks() []docxIRElement {
	var blocks []docxIRElement
	if len(e.Content) > 0 {
		_ = json.Unmarshal(e.Content, &blocks)
	}
	return blocks
}

// docxIRListItem represents one item in an ordered/unordered list.
type docxIRListItem struct {
	Content []docxIRElement `json:"content"`          // block-level content (typically a single Paragraph; may also hold table/list/text_box)
	Nested  *docxIRList     `json:"nested,omitempty"` // optional nested sub-list; null/absent when none
}

// docxIRList mirrors office_oxide's ir::List. Only Items is needed for
// text extraction; the remaining List fields (ordered, start_number,
// style, level) are not consumed here, so they are not modeled.
type docxIRList struct {
	Items []docxIRListItem `json:"items"`
}

type docxIRRun struct {
	Type      string          `json:"type"` // "text", "line_break", "image", "footnote_ref", "endnote_ref"
	Text      string          `json:"text"`
	Hyperlink string          `json:"hyperlink"`
	Data      []byte          `json:"data"`    // raw image bytes for inline image runs
	Content   []docxIRElement `json:"content"` // nested elements (used in table cells)
	NoteID    json.RawMessage `json:"note_id"` // number of the note a reference points to
}

type docxIRRow struct {
	IsHeader bool         `json:"is_header"` // repeated table header row
	Cells    []docxIRCell `json:"cells"`
}

type docxIRCell struct {
	Content []docxIRElement `json:"content"` // block-level content (typically paragraphs; may also hold list/table)
	ColSpan int             `json:"col_span"`
	RowSpan int             `json:"row_span"`
}

// joinDOCXIRRuns concatenates inline runs into plain text. Hard line
// breaks become newlines so multi-line text keeps its line structure;
// non-text payloads (e.g. inline images) contribute no characters.
func joinDOCXIRRuns(runs []docxIRRun) string {
	var b strings.Builder
	for _, r := range runs {
		switch r.Type {
		case "text":
			b.WriteString(r.Text)
		case "line_break":
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// extractTextFromListItem extracts the plain text content from a list item.
// Each block in the item is flattened via docxElementText so non-paragraph
// blocks (e.g. a table nested in a list item) are not silently dropped.
// Nested sub-lists (multi-level bullets/numbered items) are decoded and
// recursed so their text is not silently dropped.
// Mirrors office_oxide ir::ListItem { content, nested }.
func extractTextFromListItem(item docxIRListItem) string {
	var parts []string
	for _, el := range item.Content {
		if t := strings.TrimSpace(docxElementText(el, "\n")); t != "" {
			parts = append(parts, t)
		}
	}
	if item.Nested != nil {
		for _, sub := range item.Nested.Items {
			if t := extractTextFromListItem(sub); t != "" {
				parts = append(parts, t)
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// extractTextFromBlockElements extracts text from a slice of block-level
// elements (e.g. the content of a text_box). Each block is flattened via
// docxElementText so non-paragraph blocks (e.g. a table wrapped in a
// text_box, as office_oxide emits for grouped slide shapes) are not
// silently dropped.
func extractTextFromBlockElements(blocks []docxIRElement) string {
	var parts []string
	for _, el := range blocks {
		if t := strings.TrimSpace(docxElementText(el, "\n")); t != "" {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// officeIRTableData projects native Office rows directly onto the table contract.
// The row/column spans office_oxide recovers for merged cells are preserved so
// BuildTableData can rebuild the same grid; header flags mark repeated header
// rows, falling back to BuildTableData's default when the format does not carry
// them.
func officeIRTableData(el docxIRElement, caption string) *entity.TableData {
	rows := make([][]tableutil.CellInput, 0, len(el.Rows))
	headerFlags := make([]bool, 0, len(el.Rows))
	for _, row := range el.Rows {
		cells := make([]tableutil.CellInput, 0, len(row.Cells))
		for _, cell := range row.Cells {
			cells = append(cells, tableutil.CellInput{
				Text:    extractTextFromBlockElements(cell.Content),
				ColSpan: cell.ColSpan,
				RowSpan: cell.RowSpan,
			})
		}
		rows = append(rows, cells)
		headerFlags = append(headerFlags, row.IsHeader)
	}
	caption = strings.TrimSpace(caption)
	td, err := tableutil.BuildTableData(rows, headerFlags, caption)
	if err != nil {
		return tableutil.BuildUnexpandedTableData(rows, headerFlags, caption)
	}
	return td
}

type docxTableImage struct {
	context string
	data    []byte
	row     int
	column  int
}

// A section heading in a form often occupies one merged cell immediately above
// the fields it labels. Body rows with paragraphs, pictures or prose do not qualify.
func docxFormHeading(row docxIRRow) string {
	if len(row.Cells) != 1 {
		return ""
	}
	cell := row.Cells[0]
	if cell.ColSpan <= 1 || len(cell.Content) != 1 {
		return ""
	}
	block := cell.Content[0]
	// Word represents an automatically numbered heading as a one-item list.
	if block.Type == "list" && block.Ordered && len(block.Items) == 1 && len(block.Items[0].Content) == 1 && block.Items[0].Nested == nil {
		block = block.Items[0].Content[0]
	} else if !row.IsHeader && block.Type != "heading" {
		return ""
	}
	text := docxPlainParagraphText(block)
	if utf8.RuneCountInString(text) > 80 || strings.ContainsAny(text, "。；;！？!?\n") {
		return ""
	}
	return text
}

func docxPlainParagraphText(block docxIRElement) string {
	if block.Type != "paragraph" && block.Type != "heading" {
		return ""
	}
	runs := block.contentRuns()
	for _, r := range runs {
		if (r.Type != "text" && r.Type != "line_break") || len(r.Content) > 0 {
			return ""
		}
	}
	return strings.TrimSpace(joinDOCXIRRuns(runs))
}

func forEachDOCXTableImage(el docxIRElement, visit func(docxTableImage) bool) bool {
	for rowIndex, row := range el.Rows {
		for columnIndex, cell := range row.Cells {
			var previous string
			if !walkDOCXImages(cell.Content, &previous, func(data []byte, local string) bool {
				if rowIndex > 0 && (local == "" || strings.HasSuffix(local, ":") || strings.HasSuffix(local, "：")) {
					if heading := docxFormHeading(el.Rows[rowIndex-1]); heading != "" {
						local = strings.TrimSpace(heading + "\n" + local)
					}
				}
				return visit(docxTableImage{data: data, row: rowIndex + 1, column: columnIndex + 1, context: local})
			}) {
				return false
			}
		}
	}
	return true
}

// Numbered figures and rows of panel labels are common in Word documents
// whose authors left the caption paragraph in the Normal style.
var docxFigureLabel = regexp.MustCompile(`(?i)^(?:图\s*[0-9一二三四五六七八九十]+|fig(?:ure)?\.?\s*[0-9]+)(?:[.：:、\s-]|$)`)

// docxTableLabel matches "Table 1", "Tabelle 2", "Tab. 3", "TABLE IV" or "表1".
var docxTableLabel = regexp.MustCompile(`(?i)^(?:表|tab\pL*\.?)\s*(?:[0-9一二三四五六七八九十]|[ivx]+\b)`)

const docxPanelLabel = `第[一二三四五六七八九十百零〇两0-9]+\p{Han}`

var docxPanelLabels = regexp.MustCompile(`^` + docxPanelLabel + `(?:\s+` + docxPanelLabel + `)+$`)

// A caption immediately after a figure group applies to every picture in it.
func docxGroupCaption(elements []docxIRElement, start int, runs []docxIRRun, noPreviousText bool) (int, string) {
	end := start + 1
	picturesOnly := docxFigureGroupBlock(elements[start].Type, runs)
	if picturesOnly {
		for end < len(elements) {
			next := elements[end]
			if next.Type != "image" && (next.Type != "paragraph" || !docxFigureGroupBlock(next.Type, next.contentRuns())) {
				break
			}
			end++
		}
	}
	if end == len(elements) || elements[end].Type != "paragraph" {
		return end, ""
	}
	el := elements[end]
	text := strings.Join(strings.Fields(docxPlainParagraphText(el)), " ")
	if strings.EqualFold(el.Style, "Caption") || docxFigureLabel.MatchString(text) || docxPanelLabels.MatchString(text) {
		return end, text
	}
	// A final short line can caption an otherwise unlabelled group.
	if picturesOnly && noPreviousText && end+1 == len(elements) && utf8.RuneCountInString(text) <= 80 && !strings.HasSuffix(text, "：") && !strings.HasSuffix(text, ":") {
		return end, text
	}
	return end, ""
}

// Successive image blocks and whitespace-only paragraphs form a figure group.
func docxFigureGroupBlock(kind string, runs []docxIRRun) bool {
	if kind == "image" {
		return true
	}
	if kind != "paragraph" {
		return false
	}
	for _, r := range runs {
		if len(r.Content) > 0 || strings.TrimSpace(r.Text) != "" {
			return false
		}
		switch r.Type {
		case "text", "line_break", "image":
		default:
			return false
		}
	}
	return true
}

// walkDOCXImages keeps the nearest paragraph within a cell. A caption beneath
// a group describes the group, even when it contains fewer labels than photos.
func walkDOCXImages(elements []docxIRElement, previous *string, visit func([]byte, string) bool) bool {
	// Once an image is found, look ahead once for the caption shared by its group.
	groupEnd := -1
	var caption string
	for i, el := range elements {
		if i == groupEnd && caption != "" {
			*previous = ""
			continue
		}
		switch el.Type {
		case "image", "paragraph", "heading":
			runs := el.contentRuns()
			emit := func(data []byte, local string) bool {
				if i >= groupEnd {
					groupEnd, caption = docxGroupCaption(elements, i, runs, *previous == "")
				}
				if caption != "" {
					local = strings.TrimSpace(caption + "\n" + local)
				}
				return visit(data, local)
			}
			if el.Type == "image" {
				if len(el.Data) > 0 && !emit(el.Data, *previous) {
					return false
				}
			} else if !walkDOCXParagraphImages(runs, previous, emit) {
				return false
			}
		case "table":
			if !forEachDOCXTableImage(el, func(img docxTableImage) bool { return visit(img.data, img.context) }) {
				return false
			}
			*previous = ""
		case "list":
			for _, item := range el.Items {
				if !walkDOCXImages(item.Content, previous, visit) {
					return false
				}
				if item.Nested != nil && !walkDOCXImages([]docxIRElement{{Type: "list", Items: item.Nested.Items}}, previous, visit) {
					return false
				}
			}
		case "text_box":
			if !walkDOCXImages(el.contentBlocks(), previous, visit) {
				return false
			}
		}
	}
	return true
}

// Text between two inline image groups introduces the following group. A
// trailing text run, on the other hand, describes the last group in this paragraph.
func walkDOCXParagraphImages(runs []docxIRRun, previous *string, visit func([]byte, string) bool) bool {
	isMedia := func(r docxIRRun) bool { return r.Type == "image" || len(r.Content) > 0 }
	for len(runs) > 0 {
		first := slices.IndexFunc(runs, isMedia)
		if first < 0 {
			if text := strings.TrimSpace(joinDOCXIRRuns(runs)); text != "" {
				*previous = text
			}
			break
		}
		prefix := strings.TrimSpace(joinDOCXIRRuns(runs[:first]))
		if prefix != "" {
			*previous = prefix
		}
		end := first + 1
		for end < len(runs) && (isMedia(runs[end]) || strings.TrimSpace(runs[end].Text) == "") {
			end++
		}
		local := *previous
		trailingText := end < len(runs) && !slices.ContainsFunc(runs[end:], isMedia)
		if trailingText {
			// When a paragraph starts with a picture, its own trailing caption
			// takes precedence over a previous paragraph belonging to another sample.
			local = strings.TrimSpace(prefix + " " + strings.TrimSpace(joinDOCXIRRuns(runs[end:])))
		}
		for _, run := range runs[first:end] {
			if run.Type == "image" && len(run.Data) > 0 && !visit(run.Data, local) {
				return false
			}
			if len(run.Content) > 0 && !walkDOCXImages(run.Content, previous, visit) {
				return false
			}
		}
		if trailingText {
			*previous = local
			break
		}
		runs = runs[end:]
	}
	return true
}

func forEachDOCXIRImage(elements []docxIRElement, visit func([]byte) bool) bool {
	var previous string
	return walkDOCXImages(elements, &previous, func(data []byte, _ string) bool { return visit(data) })
}

// docxElementText returns the plain-text rendering of any supported
// IR element type. Used by buildPPTXJSONSections to flatten one slide
// section. A bare "text" block is not part of the current IR schema, but is
// passed through so its payload is never silently dropped. Returns ""
// for image and unknown types.
//
// For table elements, cellSep joins the cells within a single row. Pass
// "\n" to put each cell on its own line (the pptx/docx flatten behavior,
// equivalent to the previous flat-all-cells rendering), or " | " to keep a
// row's cells on one line (the legacy .doc viewport).
func docxElementText(el docxIRElement, cellSep string) string {
	switch el.Type {
	case "paragraph", "heading":
		return joinDOCXIRRuns(el.contentRuns())
	case "text":
		return el.Text
	case "table":
		var rows []string
		for _, row := range el.Rows {
			var cells []string
			for _, cell := range row.Cells {
				if t := extractTextFromBlockElements(cell.Content); t != "" {
					cells = append(cells, t)
				}
			}
			rows = append(rows, strings.Join(cells, cellSep))
		}
		return strings.Join(rows, "\n")
	case "list":
		var lines []string
		for _, item := range el.Items {
			if t := extractTextFromListItem(item); t != "" {
				lines = append(lines, t)
			}
		}
		return strings.Join(lines, "\n")
	case "text_box":
		return extractTextFromBlockElements(el.contentBlocks())
	default:
		return ""
	}
}

// docxHeading is one entry of the heading outline stack.
type docxHeading struct {
	level int
	text  string
}

// pushDOCXHeading folds a heading into the outline stack: a heading at
// level L supersedes every entry at level >= L (sibling and deeper
// headings end), then becomes the innermost entry. Empty headings are
// ignored so they never truncate the outline.
func pushDOCXHeading(stack []docxHeading, level int, text string) []docxHeading {
	text = strings.TrimSpace(text)
	if text == "" {
		return stack
	}
	for len(stack) > 0 && stack[len(stack)-1].level >= level {
		stack = stack[:len(stack)-1]
	}
	return append(stack, docxHeading{level: level, text: text})
}

// docxHeadingLocationCaption renders the heading outline as a
// "Table Location: {hierarchy}" table caption. It returns "" when the
// table sits under no heading.
func docxHeadingLocationCaption(headings []docxHeading) string {
	if len(headings) == 0 {
		return ""
	}
	titles := make([]string, len(headings))
	for i, h := range headings {
		titles[i] = h.text
	}
	return "Table Location: " + strings.Join(titles, " > ")
}

// buildDOCXJSONSections renders the body of a Word document as structured items.
func buildDOCXJSONSections(irJSON string, sink *officeMediaSink) []map[string]any {
	return buildDOCXJSONSectionsCore(irJSON, sink, docxSectionOptions{})
}

// nameTables moves the last Caption-styled paragraph above a table that no
// picture has to the table, as its title. All other captions stay text.
func (ir docxIRDocument) nameTables() {
	var body []*docxIRElement
	for _, section := range ir.Sections {
		for i := range section.Elements {
			body = append(body, &section.Elements[i])
		}
	}
	var title *docxIRElement
	for i, el := range body {
		if len(el.Rows) > 0 && title != nil {
			el.Caption = strings.TrimSpace(docxElementText(*title, " "))
			*title = docxIRElement{}
			title = nil
		}
		if docxCaptionWithoutPicture(body, i) {
			title = el
		}
	}
}

// docxCaptionWithoutPicture reports whether body[i] is a caption that no picture
// has. A picture's caption starts with "Figure 1" or stands next to it. Right
// below a picture, "Table 1" still belongs to a table further down.
func docxCaptionWithoutPicture(body []*docxIRElement, i int) bool {
	if !strings.EqualFold(strings.TrimSpace(body[i].Style), "Caption") || body[i].hasPicture() {
		return false
	}
	text := strings.Join(strings.Fields(docxElementText(*body[i], " ")), " ")
	if text == "" || docxFigureLabel.MatchString(text) || docxNextToPicture(body, i, 1) {
		return false
	}
	return docxTableLabel.MatchString(text) || !docxNextToPicture(body, i, -1)
}

// docxNextToPicture looks at the element above (-1) or below (1) body[i], past
// blank paragraphs.
func docxNextToPicture(body []*docxIRElement, i, step int) bool {
	for i += step; i >= 0 && i < len(body); i += step {
		if body[i].Type != "table" && body[i].hasPicture() {
			return true
		}
		if body[i].Type != "paragraph" || strings.TrimSpace(docxElementText(*body[i], "")) != "" {
			return false
		}
	}
	return false
}

func (e docxIRElement) hasPicture() bool {
	return !forEachDOCXIRImage([]docxIRElement{e}, func([]byte) bool { return false })
}

type docxSectionOptions struct {
	includeHeaderFooter bool
	removeTOC           bool
	docxData            []byte
}

func docxHeadingLevel(level int) int {
	if level <= 0 {
		return 1
	}
	return level
}

// buildDOCXJSONSectionsCore converts Office IR elements to structured items.
// The heading hierarchy supplies body table captions, with an explicit
// Caption-styled paragraph taking precedence. A nil sink skips embedded images.
func buildDOCXJSONSectionsCore(irJSON string, sink *officeMediaSink, options docxSectionOptions) []map[string]any {
	var ir docxIRDocument
	if err := json.Unmarshal([]byte(irJSON), &ir); err != nil {
		return nil
	}
	ir.inlineNotes()
	var tocFieldEntries map[docxTOCEntryKey]int
	if options.removeTOC {
		tocFieldEntries = ir.unambiguousTOCFieldEntries(options.docxData)
	}
	removeGeneratedTOC := options.removeTOC && ir.hasTOCEntries(tocFieldEntries)
	useTOCFallback := options.removeTOC && !removeGeneratedTOC
	var outlines []docxOutline
	if useTOCFallback {
		outlines = ir.outlines()
	}
	ir.nameTables()
	var sections []map[string]any
	tableSequence := 0
	var headings []docxHeading
	var emitElements func([]docxIRElement, bool)
	emitElements = func(elements []docxIRElement, topLevel bool) {
		if !topLevel {
			parentHeadings := headings
			headings = append([]docxHeading(nil), headings...)
			defer func() { headings = parentHeadings }()
		}
		for ei := 0; ei < len(elements); ei++ {
			if sink != nil && sink.err != nil {
				return
			}
			el := elements[ei]
			if removeGeneratedTOC && topLevel && el.Type == "paragraph" &&
				(docxTOCTitleStylePattern.MatchString(strings.TrimSpace(el.Style)) || el.isTOCEntry(tocFieldEntries)) {
				continue
			}
			switch el.Type {
			case "paragraph", "heading":
				if el.Type == "heading" {
					headings = pushDOCXHeading(headings, docxHeadingLevel(el.Level), docxElementText(el, "\n"))
				}
				sections = appendDOCXParagraphSections(sections, el, el.Type == "heading", sink)

			case "image":
				sections = appendDOCXImageSection(sections, el.Data, sink, nil)

			case "table":
				tableSequence++
				if len(el.Rows) == 0 {
					continue
				}
				// The table's own caption overrides the heading location.
				caption := el.Caption
				if caption == "" {
					caption = docxHeadingLocationCaption(headings)
				}
				sections = appendOfficeTableSections(sections, el, caption, fmt.Sprintf("docx-table-%d", tableSequence), sink)

			case "list":
				for _, item := range el.Items {
					emitElements(item.Content, false)
					if item.Nested != nil {
						emitElements([]docxIRElement{{Type: "list", Items: item.Nested.Items}}, false)
					}
				}
			case "text_box":
				emitElements(el.contentBlocks(), false)
			}
		}
	}
	bodyStart := 0
	filterBodyTOC := func(end int) {
		body := sections[bodyStart:end]
		eng := isEnglishItems(body)
		body, consumed := removeTOCWordOutline(body, outlines)
		if consumed {
			outlines = nil
		}
		body = removeContentsTable(body, eng)
		sections = slices.Delete(sections, bodyStart+len(body), end)
	}
	emitHeaderFooter := func(parts ...docxIRHeaderFooter) {
		bodyEnd := len(sections)
		bodyHeadings := headings
		headings = nil
		for _, part := range parts {
			emitElements(part.Content, false)
		}
		headings = bodyHeadings
		// Filter the preceding body range only when a header or footer
		// emitted items. The parts stay in their original section order.
		if useTOCFallback && bodyEnd != len(sections) {
			filterBodyTOC(bodyEnd)
			bodyStart = len(sections)
		}
	}
	for _, sec := range ir.Sections {
		if options.includeHeaderFooter {
			emitHeaderFooter(sec.FirstPageHeader, sec.Header, sec.EvenPageHeader)
		}
		emitElements(sec.Elements, true)
		if options.includeHeaderFooter {
			emitHeaderFooter(sec.FirstPageFooter, sec.Footer, sec.EvenPageFooter)
		}
	}

	if useTOCFallback && bodyStart < len(sections) {
		filterBodyTOC(len(sections))
	}

	return placeDOCXNotes(sections)
}

// appendOfficeTableSections emits a table and its embedded images together.
// Images skipped by the media sink are not emitted; the table and its text
// remain so a cache-limit omission never loses surrounding content.
func appendOfficeTableSections(sections []map[string]any, el docxIRElement, caption, tableID string, sink *officeMediaSink) []map[string]any {
	table := NewTableDataJSONItem(officeIRTableData(el, caption), "", nil).ToMap()

	sections = append(sections, table)
	if sink == nil {
		return sections
	}
	var mediaOrder int
	forEachDOCXTableImage(el, func(img docxTableImage) bool {
		// Image identity uses the position in the table, including skipped images.
		mediaOrder++
		ref, ok := sink.put(img.data, "")
		if !ok {
			return sink.err == nil
		}
		table["source_table_id"] = tableID
		metadata := map[string]any{
			"parent_table_id": tableID,
			"row_index":       img.row,
			"column_index":    img.column,
			"media_order":     mediaOrder,
		}
		if sink.cellContext {
			metadata[entity.DOCXCellContextKey] = img.context
		}
		sections = appendDOCXImagePayload(sections, ref, metadata)
		return true
	})
	return sections
}

// appendDOCXParagraphSections emits text and inline-image runs in their IR
// order. A paragraph is not necessarily a single text unit: office_oxide can
// place an image between two text runs, and dropping that run would make the
// downstream DOCX chunker lose both media order and adjacency context.
func appendDOCXParagraphSections(sections []map[string]any, el docxIRElement, heading bool, sink *officeMediaSink) []map[string]any {
	var text strings.Builder
	flushText := func() {
		value := strings.TrimSpace(text.String())
		text.Reset()
		if value == "" {
			return
		}
		item := map[string]any{
			"text":         value,
			"doc_type_kwd": "text",
		}
		if heading {
			item["layout"] = "heading"
			item["heading_level"] = docxHeadingLevel(el.Level)
		}
		sections = append(sections, item)
	}
	appendImage := func(data []byte) {
		sections = appendDOCXImageSection(sections, data, sink, nil)
	}
	for _, run := range el.contentRuns() {
		if sink != nil && sink.err != nil {
			return sections
		}
		switch run.Type {
		case "text":
			text.WriteString(run.Text)
		case "line_break":
			text.WriteByte('\n')
		case "image":
			flushText()
			appendImage(run.Data)
		}
		if !forEachDOCXIRImage(run.Content, func(data []byte) bool { flushText(); appendImage(data); return sink == nil || sink.err == nil }) {
			return sections
		}
	}
	flushText()
	if n := len(sections); n > 0 && el.Notes != "" {
		sections[n-1][docxNotesKey] = el.Notes
	}
	return sections
}

func appendDOCXImageSection(sections []map[string]any, data []byte, sink *officeMediaSink, metadata map[string]any) []map[string]any {
	ref, ok := sink.put(data, "")
	if !ok {
		return sections
	}
	return appendDOCXImagePayload(sections, ref, metadata)
}

func appendDOCXImagePayload(sections []map[string]any, ref *entity.MediaRef, metadata map[string]any) []map[string]any {
	item := map[string]any{
		"text":         "",
		"doc_type_kwd": "image",
		"media_ref":    ref,
	}
	for key, value := range metadata {
		item[key] = value
	}
	return append(sections, item)
}
