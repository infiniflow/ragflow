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
	"regexp"
	"sort"
	"strings"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/tableutil"
	"ragflow/internal/tokenizer"
)

var contextSentencePattern = regexp.MustCompile(`([。!?？；！\n]|\. )`)

func inferGeneralFileType(upstream schema.ChunkerFromUpstream) string {
	name := strings.TrimSpace(upstream.Name)
	if name == "" && upstream.File != nil {
		name = strings.TrimSpace(upstream.File.Name)
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	return ext
}

// sortPDFUnits orders each contiguous positioned run by physical reading
// order. Units with explicit parser order or without coordinates are barriers:
// they stay at their parser positions and preserve their relative order.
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

// Only contiguous runs of positioned items may be reordered.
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
	outline := make([]map[string]any, 0, len(input))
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
	encoded, err := json.Marshal(outline)
	if err != nil {
		return
	}
	if chunks[0].Extra == nil {
		chunks[0].Extra = make(map[string]json.RawMessage)
	}
	chunks[0].Extra["__outline__"] = encoded
}

// attachGeneralMediaContext selects complete configured delimiter units or
// sentences from the neighboring source blocks.
func attachGeneralMediaContext(units []schema.ChunkDoc, tableTokens, imageTokens int, primaryPattern *regexp.Regexp) {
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
		if _, localImage := units[i].Extra[entity.DOCXCellContextKey]; docType == "image" && localImage {
			local, _ := units[i].GetExtraString(entity.DOCXCellContextKey)
			units[i].ContextAbove, units[i].ContextBelow = "", ""
			if local != "" {
				if snippet := tokenizer.TrimContentToTokenLimit(local, budget); snippet != "" {
					units[i].ContextAbove = snippet + "\n"
				}
			}
			continue
		}
		units[i].ContextAbove = collectGeneralMediaContext(units, i, budget, true, pattern)
		units[i].ContextBelow = collectGeneralMediaContext(units, i, budget, false, pattern)
	}
}

func collectGeneralMediaContext(units []schema.ChunkDoc, index, budget int, above bool, pattern *regexp.Regexp) string {
	var parts []string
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
		tokens := tokenizeStr(text)
		if tokens >= remaining {
			piece := takeContextSentences(text, remaining, above, pattern)
			if above {
				parts = append([]string{piece}, parts...)
			} else {
				parts = append(parts, piece)
			}
			break
		}
		if above {
			parts = append([]string{text}, parts...)
		} else {
			parts = append(parts, text)
		}
		remaining -= tokens
	}
	return strings.Join(parts, "\n")
}

// generalContextSourceText returns the readable text a unit contributes as
// media context. Text units contribute their body; spreadsheet table
// segments contribute their data rows' cell text — the row IR's loose text
// rows were the image context before the HTML wire unification, and the
// repeating header stays out of the context exactly as it did then. Only
// spreadsheet segments qualify: PDF and DOCX table items carry no spreadsheet
// identity and contribute no media context.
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
		// RowsData is the general-context view: data-origin row spans are
		// resolved at the origin column, header-origin spans stay out of data
		// rows, and a colspan is not duplicated. CellTexts would skip every
		// Covered slot, dropping a data rowspan from the context entirely.
		rows, headerCount := tableutil.ResolveRows(td, tableutil.RowsData), td.HeaderRows
		// A header-only segment has no data row to contribute, and BuildTableData
		// keeps HeaderRows==1 even when every cell was empty and the grid is nil,
		// so headerCount can meet or exceed len(rows). Return instead of slicing
		// past the grid.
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

// takeContextSentences returns the whole sentences at one end of text whose
// combined token count reaches the budget, taking the last sentence even when
// it overshoots: a sentence is the smallest unit a context window may cut at,
// so a text without a sentence boundary comes back whole. Shared by the media
// context collectors of both chunkers using the supplied boundary pattern.
func takeContextSentences(text string, budget int, fromEnd bool, pattern *regexp.Regexp) string {
	sentences := splitByDelim(text, pattern, true)
	// The sentence pieces cover contiguous source segments. Track byte offsets
	// instead of repeatedly prepending slices and joining the selected text;
	// each candidate is still tokenized independently because BPE token counts
	// are not additive across sentence boundaries.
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

func mergeGeneralMetadata(dst *schema.ChunkDoc, src schema.ChunkDoc) {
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

	if dst.Extra == nil && len(src.Extra) > 0 {
		dst.Extra = make(map[string]json.RawMessage, len(src.Extra))
	}
	for key, value := range src.Extra {
		if _, exists := dst.Extra[key]; !exists {
			dst.Extra[key] = append(json.RawMessage(nil), value...)
		}
	}
}
