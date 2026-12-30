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
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/chunk"
	"ragflow/internal/parser/tableutil"
)

// compileTokenDelimPattern compiles only backtick entries in custom mode so
// bare delimiters (e.g. "\n") do not split custom records.
func compileTokenDelimPattern(delims []string) (*regexp.Regexp, bool) {
	if hasCustomDelim(delims) {
		return chunk.CompileDelimiterListPattern(delims), true
	}
	return compileDelimPattern(delims), false
}

// decodeChunkerFromUpstreamRaw decodes and validates inputs without eagerly
// rendering TableData to HTML before table splitting.
func decodeChunkerFromUpstreamRaw(inputs map[string]any) (schema.ChunkerFromUpstream, error) {
	var out schema.ChunkerFromUpstream
	if err := out.DecodeInputs(inputs); err != nil {
		return out, err
	}
	if err := out.Validate(); err != nil {
		return out, err
	}
	if err := validateUpstreamMediaRefs(out.JSONResult); err != nil {
		return out, err
	}
	if err := validateUpstreamMediaRefs(out.Chunks); err != nil {
		return out, err
	}
	if err := validateUpstreamTables(out.JSONResult); err != nil {
		return out, err
	}
	if err := validateUpstreamTables(out.Chunks); err != nil {
		return out, err
	}
	return out, nil
}

func validateUpstreamTables(docs []schema.ChunkDoc) error {
	for i, d := range docs {
		if d.TableData != nil && d.TableData.HeaderRows < 0 {
			return fmt.Errorf("item %d: negative table header_rows %d", i, d.TableData.HeaderRows)
		}
	}
	return nil
}

// normalizeTextItemNewlines normalizes CRLF/CR line endings on a text item and
// projects attached figure offsets onto the normalized visible text.
func normalizeTextItemNewlines(item *schema.ChunkDoc) {
	if !strings.ContainsRune(item.Text, '\r') {
		return
	}
	if len(item.Figures) > 0 {
		visible := []rune(removeTag(item.Text))
		figs := slices.Clone(item.Figures)
		for i := range figs {
			figs[i].Offset = projectNormalizedNewlineOffset(visible, figs[i].Offset)
		}
		item.Figures = figs
	}
	item.Text = normalizeGeneralNewlines(item.Text)
}

func projectNormalizedNewlineOffset(visible []rune, offset int) int {
	if offset <= 0 {
		return 0
	}
	limit := min(offset, len(visible))
	dropped := 0
	for i := 0; i < limit; i++ {
		if visible[i] == '\r' && i+1 < len(visible) && visible[i+1] == '\n' {
			dropped++
		}
	}
	return max(0, offset-dropped)
}

// hasPDFGeometry reports whether items carry PDF/layout position boxes rather
// than spreadsheet row/column tuples, using data shape instead of file_type.
func hasPDFGeometry(items []schema.ChunkDoc) bool {
	for _, it := range items {
		if hasSpreadsheetIdentity(it) {
			return false
		}
	}
	return hasPDFPositions(items)
}

// splitTokenTable splits oversized TableData items via splitLargeTable and
// slices spreadsheet or PDF positions per part. TableData stays attached until
// finalization so adjacent spreadsheet images can collect data-row context.
func splitTokenTable(unit schema.ChunkDoc, maxTokens int, docID string) []schema.ChunkDoc {
	td := tableDataOf(unit)
	if td == nil {
		txt := itemTextOrFallback(unit)
		ck := buildChunkDoc(unit, "table", txt, "", "")
		ck.Figures = unit.Figures
		return []schema.ChunkDoc{ck}
	}

	isSpreadsheet := hasSpreadsheetIdentity(unit)
	var matrix [][]float64
	alignedSpreadsheet := false
	if isSpreadsheet && json.Unmarshal(unit.Positions, &matrix) == nil && len(matrix) == len(td.Grid) {
		alignedSpreadsheet = true
		for _, tuple := range matrix {
			if len(tuple) != 5 {
				alignedSpreadsheet = false
				break
			}
		}
	}

	parts, ranges, headerRows := splitLargeTable(td, maxTokens, tokenizeStr, docID)
	if ranges == nil {
		html := tableutil.RenderTableHTML(td)
		out := buildChunkDoc(unit, "table", html, "", "")
		out.TableData = td
		if len(unit.Figures) > 0 {
			out.Figures = append([]schema.ChunkFigure(nil), unit.Figures...)
			offset := visibleLength(html)
			for i := range out.Figures {
				if !out.Figures[i].Leading {
					out.Figures[i].Offset = offset
				}
			}
		}
		return []schema.ChunkDoc{out}
	}

	var pdfSliced, posSliced []json.RawMessage
	if !isSpreadsheet && (len(unit.PDFPositions) > 0 || len(unit.Positions) > 0) {
		counts := make([]int, len(parts))
		for i, part := range parts {
			counts[i] = tableDataPartWeight(part, headerRows, ranges[i])
		}
		pdfSliced, posSliced = slicePositionsByCounts(unit.PDFPositions, unit.Positions, counts)
	}

	out := make([]schema.ChunkDoc, 0, len(parts))
	for i := range parts {
		part := parts[i]
		html := tableutil.RenderTableHTML(&part)
		piece := buildChunkDoc(unit, "table", html, "", "")
		piece.TableData = &part
		if isSpreadsheet {
			piece.Positions = nil
			lo := headerRows + ranges[i][0]
			hi := headerRows + ranges[i][1]
			if alignedSpreadsheet && hi <= len(matrix) {
				sub := make([][]float64, 0, headerRows+hi-lo)
				sub = append(sub, matrix[:headerRows]...)
				sub = append(sub, matrix[lo:hi]...)
				piece.Positions = spreadsheetPreviewPositions(sub, headerRows)
			}
		} else if pdfSliced != nil || posSliced != nil {
			piece.PDFPositions = pdfSliced[i]
			piece.Positions = posSliced[i]
		}
		out = append(out, piece)
	}

	assignSplitTableFigures(unit.Figures, out, headerRows, ranges)
	return out
}

func tableDataPartWeight(part entity.TableData, headerRows int, dataRange [2]int) int {
	runes := 0
	for r := headerRows; r < len(part.Grid); r++ {
		for _, cell := range part.Grid[r] {
			if !cell.Covered {
				runes += utf8.RuneCountInString(cell.Text)
			}
		}
	}
	if runes > 0 {
		return runes
	}
	return max(1, dataRange[1]-dataRange[0])
}

// assignSplitTableFigures routes figures by 1-based row_index (matching DOCX
// and HTML/EPUB producers), falling back to part 0 when row_index is absent
// or lies in the header block.
func assignSplitTableFigures(figures []schema.ChunkFigure, parts []schema.ChunkDoc, headerRows int, ranges [][2]int) {
	if len(figures) == 0 || len(parts) == 0 {
		return
	}
	for _, fig := range figures {
		targetIdx := 0
		if fig.Source != nil {
			if row := nonNegativeIndex(fig.Source.Fields["row_index"]); row != nil && *row > 0 {
				dataRow := *row - 1 - headerRows
				for i, r := range ranges {
					if dataRow >= r[0] && dataRow < r[1] {
						targetIdx = i
						break
					}
				}
			}
		}
		fig.Offset = visibleLength(parts[targetIdx].Text)
		parts[targetIdx].Figures = append(parts[targetIdx].Figures, fig)
	}
}

func visibleSourceText(text string) string {
	return removeTag(normalizeGeneralNewlines(text))
}

func shiftPDFSourceSpans(spans []pdfSourceSpan, delta int) []pdfSourceSpan {
	if len(spans) == 0 || delta == 0 {
		return spans
	}
	out := make([]pdfSourceSpan, len(spans))
	for i, s := range spans {
		s.start += delta
		s.end += delta
		out[i] = s
	}
	return out
}
