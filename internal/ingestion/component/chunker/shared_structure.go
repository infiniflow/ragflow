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

package chunker

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/tableutil"
	"ragflow/internal/tokenizer"
)

var contextSentencePattern = regexp.MustCompile(`([。!?？；！\n]|\. )`)

// A folded whitespace fragment may not be contiguous with the child's source
// when a custom delimiter was dropped. Keep the original byte range separately.
type childPart struct {
	text       string
	start, end int
}

type childSplit struct {
	parts             []childPart
	dropped           bool
	preservePositions bool
}

// Each chunker decides whether to split a parent and which source ranges to keep.
func splitChildren(chunks []schema.ChunkDoc, sources [][]pdfSourceSpan, split func(schema.ChunkDoc) (childSplit, bool)) []schema.ChunkDoc {
	out := make([]schema.ChunkDoc, 0, len(chunks))
	for i, parent := range chunks {
		children, ok := split(parent)
		if !ok {
			out = append(out, parent)
			continue
		}
		var spans []pdfSourceSpan
		if i < len(sources) {
			spans = sources[i]
		}
		out = children.appendTo(out, parent, spans)
	}
	return out
}

func (s childSplit) appendTo(out []schema.ChunkDoc, parent schema.ChunkDoc, sources []pdfSourceSpan) []schema.ChunkDoc {
	if len(s.parts) == 0 {
		return appendStandaloneFigures(out, parent.Figures)
	}
	// Identity uses the original parent. Offsets use its visible text.
	raw := parent.Text
	parent.Mom = strings.TrimPrefix(raw, "\n")
	trimmed := len(raw) - len(parent.Mom)
	parent.Figures = shiftFigures(parent.Figures, -trimmed)
	var visible string
	if sources != nil {
		visible = visibleSourceText(raw)
	}
	slicePositions := !s.preservePositions &&
		(len(parent.PDFPositions) > 0 || len(parent.Positions) > 0)
	var pdfSliced, posSliced []json.RawMessage
	// Walk disjoint ranges once. Gaps include delimiters skipped by the split.
	var rawEnd, visibleEnd, pdfEnd int
	for i, part := range s.parts {
		child := cloneChunkDoc(parent)
		setChunkText(&child, part.text)
		gap, selected := raw[rawEnd:part.start], raw[part.start:part.end]
		rawEnd = part.end
		if s.dropped || sources != nil {
			gap, selected = removeTag(gap), removeTag(selected)
		}
		if s.dropped {
			visibleEnd += len(gap) + len(selected)
			offset := visibleEnd - len(strings.TrimLeftFunc(selected, unicode.IsSpace)) - trimmed
			child.SetField(schema.ParentOffsetKey, offset)
		}

		positioned := false
		if sources != nil {
			// PDF coordinates use normalized line endings.
			start := pdfEnd + len(normalizeGeneralNewlines(gap))
			selected = normalizeGeneralNewlines(selected)
			pdfEnd = start + len(selected)
			if pdfEnd <= len(visible) && visible[start:pdfEnd] == selected {
				spans := slicePDFSourceSpans(sources, visible, start, pdfEnd)
				if pdf, pos := pdfSourcePositions(spans); len(pdf) > 0 || len(pos) > 0 {
					child.PDFPositions, child.Positions = pdf, pos
					positioned = true
				}
			}
		}
		if !positioned && slicePositions {
			if pdfSliced == nil {
				counts := make([]int, len(s.parts))
				for k, p := range s.parts {
					counts[k] = visibleLength(p.text)
				}
				pdfSliced, posSliced = slicePositionsByCounts(parent.PDFPositions, parent.Positions, counts)
			}
			child.PDFPositions, child.Positions = pdfSliced[i], posSliced[i]
		}
		out = append(out, child)
	}
	return out
}

func inferGeneralFileType(upstream schema.ChunkerFromUpstream) string {
	name := strings.TrimSpace(upstream.Name)
	if name == "" && upstream.File != nil {
		name = strings.TrimSpace(upstream.File.Name)
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	return ext
}

// sortPDFUnits orders contiguous positioned runs by physical reading order,
// treating unpositioned or PreserveOrder items as barriers.
func sortPDFUnits(units []schema.ChunkDoc) []schema.ChunkDoc {
	ordered, _ := sortPDFUnitsWithSources(units, nil)
	return ordered
}

func sortPDFUnitsWithSources(units []schema.ChunkDoc, sources [][]pdfSourceSpan) ([]schema.ChunkDoc, [][]pdfSourceSpan) {
	order := pdfReadingOrder(units)
	result := make([]schema.ChunkDoc, len(order))
	var orderedSources [][]pdfSourceSpan
	for i, index := range order {
		result[i] = cloneChunkDoc(units[index])
		if sources != nil {
			orderedSources = append(orderedSources, sources[index])
		}
	}
	return result, orderedSources
}

func pdfReadingOrder(units []schema.ChunkDoc) []int {
	order := make([]int, len(units))
	rows := make([][]float64, len(units))
	start := 0
	for i := 0; i <= len(units); i++ {
		if i < len(units) {
			order[i] = i
			u := units[i]
			if row, ok := firstPositionRow(lineRecord{pdfPositions: u.PDFPositions, positions: u.Positions}); ok && !u.PreserveOrder {
				rows[i] = row
				continue
			}
		}
		if i-start > 1 {
			run := order[start:i]
			sort.SliceStable(run, func(a, b int) bool { return pdfPosRowLess(rows[run[a]], rows[run[b]]) })
		}
		start = i + 1
	}
	return order
}

func hasPDFPositions(units []schema.ChunkDoc) bool {
	for _, unit := range units {
		if _, ok := firstPositionRow(lineRecord{pdfPositions: unit.PDFPositions, positions: unit.Positions}); ok {
			return true
		}
	}
	return false
}

func hasUnpositionedPDFMedia(units []schema.ChunkDoc) bool {
	for _, unit := range units {
		if itemDocType(unit) == "text" {
			continue
		}
		if _, ok := firstPositionRow(lineRecord{pdfPositions: unit.PDFPositions, positions: unit.Positions}); !ok {
			return true
		}
	}
	return false
}

func attachPDFOutline(chunks []schema.ChunkDoc, file *schema.ChunkerFileMeta) {
	if len(chunks) == 0 || file == nil || len(file.Extra) == 0 {
		return
	}
	raw, ok := file.Extra["outline"]
	if !ok || len(raw) == 0 {
		return
	}
	var input []map[string]any
	if err := json.Unmarshal(raw, &input); err != nil || len(input) == 0 {
		return
	}
	outline := make([]any, 0, len(input))
	for _, entry := range input {
		title, _ := entry["title"].(string)
		if title == "" {
			continue
		}
		depth := entry["level"]
		if depth == nil {
			depth = entry["depth"]
		}
		outline = append(outline, map[string]any{"title": title, "depth": depth})
	}
	if len(outline) == 0 {
		return
	}
	chunks[0].SetField("__outline__", outline)
}

type mediaContextJoinMode uint8

const (
	mediaJoinAlwaysNewline mediaContextJoinMode = iota
	mediaJoinCustomDelim
	mediaJoinLossless
)

type mediaContextPart struct {
	text  string
	table bool
}

func attachSharedMediaContext(units []schema.ChunkDoc, tableTokens, imageTokens int, primaryPattern *regexp.Regexp, mode mediaContextJoinMode) {
	if tableTokens <= 0 && imageTokens <= 0 {
		return
	}
	pattern := contextSentencePattern
	if primaryPattern != nil {
		pattern = regexp.MustCompile("(?:" + primaryPattern.String() + ")|(?:" + pattern.String() + ")")
	}
	for i := range units {
		docType := itemDocType(units[i])
		if docType != "table" && docType != "image" {
			continue
		}
		budget := imageTokens
		if docType == "table" {
			budget = tableTokens
		}
		if budget <= 0 {
			continue
		}
		if _, localImage := units[i].Fields[entity.DOCXCellContextKey]; docType == "image" && localImage {
			local, _ := units[i].StringField(entity.DOCXCellContextKey)
			units[i].ContextAbove, units[i].ContextBelow = "", ""
			if local != "" {
				if snippet := tokenizer.TrimContentToTokenLimit(local, budget); snippet != "" {
					units[i].ContextAbove = snippet + "\n"
				}
			}
			continue
		}
		units[i].ContextAbove = collectMediaContext(units, i, budget, true, pattern, mode)
		units[i].ContextBelow = collectMediaContext(units, i, budget, false, pattern, mode)
	}
}

func attachGeneralMediaContext(units []schema.ChunkDoc, tableTokens, imageTokens int, primaryPattern *regexp.Regexp) {
	attachSharedMediaContext(units, tableTokens, imageTokens, primaryPattern, mediaJoinAlwaysNewline)
}

func collectGeneralMediaContext(units []schema.ChunkDoc, index, budget int, above bool, pattern *regexp.Regexp) string {
	return collectMediaContext(units, index, budget, above, pattern, mediaJoinAlwaysNewline)
}

func collectMediaContext(units []schema.ChunkDoc, index, budget int, above bool, pattern *regexp.Regexp, mode mediaContextJoinMode) string {
	var parts []mediaContextPart
	remaining := budget
	step := -1
	if !above {
		step = 1
	}
	for cursor := index + step; cursor >= 0 && cursor < len(units) && remaining > 0; cursor += step {
		if generalMediaContextCrossesSpreadsheetBoundary(units[index], units[cursor]) {
			break
		}
		text, ok := generalContextSourceText(units[cursor])
		if !ok || strings.TrimSpace(text) == "" {
			continue
		}
		text = normalizeGeneralNewlines(text)
		isTable := itemDocType(units[cursor]) == "table"
		tokens := 0
		if mode != mediaJoinAlwaysNewline && !isTable {
			tokens = intValue(units[cursor].TKNums)
		}
		if tokens <= 0 {
			tokens = tokenizeStr(text)
		}
		if tokens >= remaining {
			piece := mediaContextPart{text: takeContextSentences(text, remaining, above, pattern), table: isTable}
			if above {
				parts = append([]mediaContextPart{piece}, parts...)
			} else {
				parts = append(parts, piece)
			}
			break
		}
		part := mediaContextPart{text: text, table: isTable}
		if above {
			parts = append([]mediaContextPart{part}, parts...)
		} else {
			parts = append(parts, part)
		}
		remaining -= tokens
	}
	return joinMediaContextParts(parts, mode)
}

func joinMediaContextParts(parts []mediaContextPart, mode mediaContextJoinMode) string {
	if len(parts) == 0 {
		return ""
	}
	if len(parts) == 1 {
		return parts[0].text
	}
	var b strings.Builder
	b.WriteString(parts[0].text)
	for i := 1; i < len(parts); i++ {
		prev, cur := parts[i-1], parts[i]
		if mode == mediaJoinAlwaysNewline {
			b.WriteByte('\n')
		} else if (mode == mediaJoinCustomDelim || prev.table || cur.table) &&
			prev.text != "" && cur.text != "" &&
			strings.TrimRightFunc(prev.text, unicode.IsSpace) == prev.text &&
			strings.TrimLeftFunc(cur.text, unicode.IsSpace) == cur.text {
			b.WriteByte('\n')
		}
		b.WriteString(cur.text)
	}
	return b.String()
}

// generalContextSourceText returns text body or spreadsheet data-row cells for
// media context; non-spreadsheet tables contribute nothing.
func generalContextSourceText(doc schema.ChunkDoc) (string, bool) {
	switch itemDocType(doc) {
	case "text":
		return doc.Text, true
	case "table":
		if !hasSpreadsheetIdentity(doc) {
			return "", false
		}
		td := tableDataOf(doc)
		if td == nil {
			return "", false
		}
		rows, headerCount := tableutil.ResolveRows(td, tableutil.RowsData), td.HeaderRows
		if len(rows) <= headerCount {
			return "", false
		}
		lines := make([]string, 0, len(rows)-headerCount)
		for _, row := range rows[headerCount:] {
			cells := make([]string, 0, len(row))
			for _, cell := range row {
				if cell != "" {
					cells = append(cells, cell)
				}
			}
			if len(cells) > 0 {
				lines = append(lines, strings.Join(cells, " "))
			}
		}
		return strings.Join(lines, "\n"), true
	default:
		return "", false
	}
}

func generalMediaContextCrossesSpreadsheetBoundary(media, candidate schema.ChunkDoc) bool {
	if !hasSpreadsheetIdentity(media) && !hasSpreadsheetIdentity(candidate) {
		return false
	}
	return !sameSpreadsheetTable(media, candidate)
}

func hasSpreadsheetIdentity(doc schema.ChunkDoc) bool {
	return doc.Sheet != "" || doc.SheetIndex != nil
}

func sameSpreadsheetTable(first, second schema.ChunkDoc) bool {
	if first.SheetIndex != nil || second.SheetIndex != nil {
		return first.SheetIndex != nil && second.SheetIndex != nil && *first.SheetIndex == *second.SheetIndex
	}
	if firstSheet, firstOK := spreadsheetPositionSheet(first); firstOK {
		secondSheet, secondOK := spreadsheetPositionSheet(second)
		return secondOK && firstSheet == secondSheet
	}
	if first.Sheet != "" || second.Sheet != "" {
		return first.Sheet != "" && second.Sheet != "" && first.Sheet == second.Sheet
	}
	return false
}

func spreadsheetPositionSheet(doc schema.ChunkDoc) (float64, bool) {
	row, ok := firstPositionRow(lineRecord{positions: doc.Positions})
	if !ok {
		return 0, false
	}
	return row[0], true
}

// spreadsheetPreviewPositions chooses the first data row as the scroll target
// after row-aligned slicing is complete. Header-only chunks keep their order.
func spreadsheetPreviewPositions(matrix [][]float64, headerRows int) json.RawMessage {
	if headerRows > 0 && headerRows < len(matrix) {
		first := matrix[headerRows]
		copy(matrix[1:headerRows+1], matrix[:headerRows])
		matrix[0] = first
	}
	encoded, _ := json.Marshal(matrix)
	return encoded
}

// takeContextSentences returns whole sentences from one end of text until the
// token budget is reached (always keeping at least one complete sentence).
func takeContextSentences(text string, budget int, fromEnd bool, pattern *regexp.Regexp) string {
	sentences := splitByDelim(text, pattern, true)
	if fromEnd {
		start := len(text)
		for i := len(sentences) - 1; i >= 0; i-- {
			start -= len(sentences[i])
			if tokenizeStr(text[start:]) >= budget {
				break
			}
		}
		return text[start:]
	}

	end := 0
	for _, sentence := range sentences {
		end += len(sentence)
		if tokenizeStr(text[:end]) >= budget {
			break
		}
	}
	return text[:end]
}

func normalizeGeneralNewlines(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

// Distinct metadata belongs to separate chunks. A unit without extra can
// inherit the other unit's object when their text is joined.
func chunkExtraConflicts(a, b schema.ChunkDoc) bool {
	return len(a.Extra) > 0 && len(b.Extra) > 0 && !reflect.DeepEqual(a.Extra, b.Extra)
}

func inheritChunkExtra(dst *schema.ChunkDoc, src schema.ChunkDoc) {
	if len(dst.Extra) == 0 && len(src.Extra) > 0 {
		dst.Extra = common.DeepCopyMap(src.Extra)
	}
}

func mergeGeneralMetadata(dst *schema.ChunkDoc, src schema.ChunkDoc) {
	inheritChunkExtra(dst, src)
	if dst.Image == "" {
		dst.Image = src.Image
	}
	if dst.ImgID == "" {
		dst.ImgID = src.ImgID
	}
	if dst.MediaRef == nil {
		dst.MediaRef = src.MediaRef
	}
	if dst.Layout == "" {
		dst.Layout = src.Layout
	}
	if dst.LayoutType == "" {
		dst.LayoutType = src.LayoutType
	}
	if dst.LayoutNo == "" {
		dst.LayoutNo = src.LayoutNo
	}
	if dst.PageNumber == nil {
		dst.PageNumber = src.PageNumber
	}
	if dst.Mom == "" {
		dst.Mom = src.Mom
	}
	if dst.Sheet == "" {
		dst.Sheet = src.Sheet
	}
	if dst.SheetIndex == nil {
		dst.SheetIndex = src.SheetIndex
	}

	if dst.Fields == nil && len(src.Fields) > 0 {
		dst.Fields = make(map[string]any, len(src.Fields))
	}
	for key, value := range src.Fields {
		if _, exists := dst.Fields[key]; !exists {
			dst.Fields[key] = common.DeepCopyValue(value)
		}
	}
}
