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
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/chunk"
	"ragflow/internal/parser/tableutil"
	"ragflow/internal/tokenizer"
)

// compileTokenDelimPattern compiles a TokenChunker delimiter list. When any
// entry is backtick-wrapped (custom mode), only the backtick entries are
// compiled so bare delimiters (such as the default "\n") do not hijack custom
// splitting or shatter multi-paragraph custom records. Otherwise every bare
// entry is compiled as a lossless split hint.
func compileTokenDelimPattern(delims []string) (*regexp.Regexp, bool) {
	if hasCustomDelim(delims) {
		return chunk.CompileDelimiterListPattern(delims), true
	}
	return compileDelimPattern(delims), false
}

// decodeChunkerFromUpstreamRaw decodes and validates the upstream payload
// without eagerly rendering TableData to HTML, so large structured tables that
// will be split by token budget are rendered once per emitted part rather than
// once as an entire HTML string and again per part.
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
	return out, nil
}

// isExplicitPDFInput reports whether the upstream payload is explicitly a PDF
// document (not a missing-extension fallback or a spreadsheet), so PDF reading
// order sorting never reorders non-PDF or spreadsheet positions.
func isExplicitPDFInput(upstream schema.ChunkerFromUpstream, items []schema.ChunkDoc) bool {
	ft := strings.ToLower(strings.TrimSpace(upstream.FileType))
	if ft == "" {
		ft = inferGeneralFileType(upstream)
	}
	if ft != "pdf" {
		return false
	}
	for _, it := range items {
		if hasSpreadsheetIdentity(it) {
			return false
		}
	}
	return true
}

// splitTokenTable enforces the ChunkTokenSize budget on a structured TableData
// table across all document formats (Spreadsheet, PDF, DOCX, Markdown).
//
// Whole tables that fit the budget stay as one chunk. Oversized tables are
// split on complete data rows with replicated headers/caption and rowspan-safe
// cuts via splitLargeTable. Spreadsheet row-aligned positions are sliced per
// row range (with preview scroll order); non-spreadsheet PDF/DOCX table
// positions are sliced proportionally by per-part data weight.
//
// Emitted chunks keep their part's TableData until the final output pass so
// adjacent spreadsheet images can read data rows for media context.
func splitTokenTable(unit schema.ChunkDoc, maxTokens int, docID string) []schema.ChunkDoc {
	td := tableDataOf(unit)
	if td == nil {
		txt := itemTextOrFallback(unit)
		ck := buildChunkDoc(unit, "table", txt, "", "")
		ck.Figures = unit.Figures
		return []schema.ChunkDoc{ck}
	}

	var matrix [][]float64
	alignedSpreadsheet := false
	if unit.SheetIndex != nil && json.Unmarshal(unit.Positions, &matrix) == nil && len(matrix) == len(td.Grid) {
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
		// Always render authoritative HTML from TableData so Text can never
		// diverge from structured TableData.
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
	if unit.SheetIndex == nil && (len(unit.PDFPositions) > 0 || len(unit.Positions) > 0) {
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
		if unit.SheetIndex != nil {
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

// assignSplitTableFigures routes DOCX table-attached figures (identified by
// 0-based grid row_index) to the sub-table carrying that row. Figures lacking
// row_index fall back to the first sub-table (part 0) so no attached image is
// silently dropped during table splitting.
func assignSplitTableFigures(figures []schema.ChunkFigure, parts []schema.ChunkDoc, headerRows int, ranges [][2]int) {
	if len(figures) == 0 || len(parts) == 0 {
		return
	}
	for _, fig := range figures {
		targetIdx := 0
		if fig.Source != nil {
			if row := nonNegativeIndex(fig.Source.Extra["row_index"]); row != nil {
				dataRow := *row - headerRows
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

// attachTokenMediaContext attaches surrounding context to table and image
// chunks in TokenChunker. It unifies TokenChunker's context collection with
// GeneralChunker's format-aware capabilities:
//   - DOCX table-cell local context (DOCXCellContextKey)
//   - Spreadsheet same-sheet/same-table boundary enforcement and data-row text
//   - Sentence truncation combining configured delimiters with sentence bounds
func attachTokenMediaContext(chunks []schema.ChunkDoc, tableCtx, imageCtx int, primaryPattern *regexp.Regexp, customDelim bool) []schema.ChunkDoc {
	if tableCtx <= 0 && imageCtx <= 0 {
		return chunks
	}
	pattern := contextSentencePattern
	if primaryPattern != nil {
		pattern = regexp.MustCompile("(?:" + primaryPattern.String() + ")|(?:" + pattern.String() + ")")
	}
	for i, ck := range chunks {
		docType := itemDocType(ck)
		if docType != "table" && docType != "image" {
			continue
		}
		budget := imageCtx
		if docType == "table" {
			budget = tableCtx
		}
		if budget <= 0 {
			continue
		}
		if _, localImage := chunks[i].Extra[entity.DOCXCellContextKey]; docType == "image" && localImage {
			local, _ := chunks[i].GetExtraString(entity.DOCXCellContextKey)
			chunks[i].ContextAbove, chunks[i].ContextBelow = "", ""
			if local != "" {
				if snippet := tokenizer.TrimContentToTokenLimit(local, budget); snippet != "" {
					chunks[i].ContextAbove = snippet + "\n"
				}
			}
			continue
		}
		chunks[i].ContextAbove = collectTokenContext(chunks, i, budget, true, pattern, customDelim)
		chunks[i].ContextBelow = collectTokenContext(chunks, i, budget, false, pattern, customDelim)
	}
	return chunks
}

type tokenContextPart struct {
	text  string
	table bool
}

func collectTokenContext(chunks []schema.ChunkDoc, i, ctxTokens int, above bool, pattern *regexp.Regexp, customDelim bool) string {
	var parts []tokenContextPart
	remain := ctxTokens
	step := -1
	if !above {
		step = 1
	}
	for pos := i + step; pos >= 0 && pos < len(chunks) && remain > 0; pos += step {
		if generalMediaContextCrossesSpreadsheetBoundary(chunks[i], chunks[pos]) {
			break
		}
		txt, ok := generalContextSourceText(chunks[pos])
		if !ok || strings.TrimSpace(txt) == "" {
			continue
		}
		txt = normalizeGeneralNewlines(txt)
		isTable := itemDocType(chunks[pos]) == "table"
		tk := intValue(chunks[pos].TKNums)
		if isTable || tk <= 0 {
			tk = tokenizeStr(txt)
		}
		if tk >= remain {
			piece := tokenContextPart{text: takeContextSentences(txt, remain, above, pattern), table: isTable}
			if above {
				parts = append([]tokenContextPart{piece}, parts...)
			} else {
				parts = append(parts, piece)
			}
			break
		}
		part := tokenContextPart{text: txt, table: isTable}
		if above {
			parts = append([]tokenContextPart{part}, parts...)
		} else {
			parts = append(parts, part)
		}
		remain -= tk
	}
	return joinTokenContextParts(parts, customDelim)
}

// joinTokenContextParts joins collected context segments without breaking
// lossless bare-delimiter text concatenation (e.g. "第一句。" + "第二句。"),
// while inserting "\n" between trimmed custom chunks or spreadsheet table rows
// that carry no boundary whitespace of their own.
func joinTokenContextParts(parts []tokenContextPart, customDelim bool) string {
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
		if (customDelim || prev.table || cur.table) &&
			prev.text != "" && cur.text != "" &&
			strings.TrimRightFunc(prev.text, unicode.IsSpace) == prev.text &&
			strings.TrimLeftFunc(cur.text, unicode.IsSpace) == cur.text {
			b.WriteByte('\n')
		}
		b.WriteString(cur.text)
	}
	return b.String()
}

// visibleSourceText returns the tag-free, LF-normalized text that pdfUnitSources
// measures byte offsets against, keeping pdfSourceSpan slicing aligned even when
// source text carries CRLF line endings.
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
