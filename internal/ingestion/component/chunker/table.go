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

// TableChunker emits chunks grouped by upstream table rows (default 1 row per
// chunk, configurable via rows_per_chunk).
//
// Unlike TokenChunker (which splits text by token count) or OneChunker (which
// collapses a document into a single chunk), TableChunker keeps complete table
// rows as the unit of chunking. Every table arrives as structured TableData on
// ChunkDoc.TableData, and each batch of up to rows_per_chunk non-empty data
// rows becomes one HTML table chunk carrying the full header rows and caption,
// plus the matching per-row position tuples for row-aligned spreadsheets. A
// table with no non-empty data rows stays one whole chunk.
package chunker

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/tableutil"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

type tableChunkerParam struct {
	chunkerImageParam
	schema.TableChunkerParam
	invalidRowsPerChunk  any
	invalidIncludeHeader any
}

func (p *tableChunkerParam) Update(conf map[string]any) {
	p.updateImageOptions(conf)
	if conf == nil {
		return
	}
	if raw, ok := conf["include_header"]; ok && raw != nil {
		if b, ok := raw.(bool); ok {
			p.invalidIncludeHeader = nil
			p.TableChunkerParam.IncludeHeader = b
		} else {
			p.invalidIncludeHeader = raw
		}
	}
	raw, ok := conf["rows_per_chunk"]
	if !ok || raw == nil {
		return
	}
	v, ok := schema.NumericFromAny(raw)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v ||
		v < float64(math.MinInt) || v > float64(math.MaxInt) {
		p.invalidRowsPerChunk = raw
		return
	}
	p.invalidRowsPerChunk = nil
	p.TableChunkerParam.RowsPerChunk = int(v)
}

func (tableChunkerParam) Defaults() tableChunkerParam {
	return tableChunkerParam{
		TableChunkerParam: schema.TableChunkerParam{}.Defaults(),
	}
}

func (p *tableChunkerParam) Validate() error {
	if p.invalidRowsPerChunk != nil {
		return fmt.Errorf("rows_per_chunk must be an integer in [1, %d], got %v", schema.MaxTableChunkerRowsPerChunk, p.invalidRowsPerChunk)
	}
	if p.invalidIncludeHeader != nil {
		return fmt.Errorf("include_header must be a boolean, got %v", p.invalidIncludeHeader)
	}
	return p.TableChunkerParam.Validate()
}

type TableChunkerComponent struct {
	name  string
	param tableChunkerParam
}

func NewTableChunker(params map[string]any) (runtime.Component, error) {
	p := tableChunkerParam{}.Defaults()
	(&p).Update(params)
	if err := (&p).Validate(); err != nil {
		return nil, fmt.Errorf("TableChunker: %w", err)
	}
	return &TableChunkerComponent{
		name:  ComponentNameTableChunker,
		param: p,
	}, nil
}
func (c *TableChunkerComponent) Inputs() map[string]string { return ChunkerInputs }

func (c *TableChunkerComponent) Outputs() map[string]string { return ChunkerOutputs }

func (c *TableChunkerComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	return c.invoke(ctx, inputs)
}

// invoke expands the decoded upstream tables into row-grouped table chunks.
func (c *TableChunkerComponent) invoke(ctx context.Context, inputs map[string]any) (map[string]any, error) {
	if inputs == nil {
		return emptyOutputs(), nil
	}
	upstream, err := decodeChunkerFromUpstream(inputs)
	if err != nil {
		return inputErrorOutput(err), nil
	}

	// Row-structured payload: batch non-empty table rows according to rows_per_chunk.
	items := c.tableItems(ctx, schema.PickChunks(upstream.Chunks, upstream.JSONResult))
	if len(items) == 0 {
		return emptyOutputs(), nil
	}
	return chunkOutputs(items), nil
}

// Excel anchors use the original one-based worksheet and row numbers.
func tableFigureRow(item schema.ChunkDoc) [2]int {
	if item.SheetIndex != nil && *item.SheetIndex > 0 && isDocumentFigure(item) {
		if row := nonNegativeIndex(item.Extra["row_start"]); row != nil && *row > 0 {
			return [2]int{*item.SheetIndex, *row}
		}
	}
	return [2]int{}
}

// A floating picture can precede or follow its row in the parser output.
// Index only the pictures and let the existing row batches claim them.
func (c *TableChunkerComponent) tableItems(ctx context.Context, items []schema.ChunkDoc) []schema.ChunkDoc {
	var figures map[[2]int][]schema.ChunkFigure
	if c.param.references(ctx) {
		figures = make(map[[2]int][]schema.ChunkFigure)
		for i, item := range items {
			if key := tableFigureRow(item); key != [2]int{} {
				figures[key] = append(figures[key], schema.ChunkFigure{Source: &items[i], Index: i})
			}
		}
	}
	chunks := make([]schema.ChunkDoc, 0, len(items))
	for _, item := range items {
		chunks = append(chunks, expandHTMLTableRows(item, c.param.RowsPerChunk, c.param.IncludeHeader, figures)...)
	}
	if len(figures) > 0 {
		// Unmatched pictures (including headers and empty rows) stay standalone.
		chunks = slices.DeleteFunc(chunks, func(item schema.ChunkDoc) bool {
			refs, found := figures[tableFigureRow(item)]
			return found && len(refs) == 0
		})
	}
	return chunks
}

// expandHTMLTableRows turns one table payload into chunks of at most
// rowsPerChunk non-empty data rows. When includeHeader is true each chunk
// carries the cloned header block (preserving header-internal colspan/rowspan)
// and caption; when false, all chunks emit data rows only with no header and no
// caption.
//
// It reads data-row merge geometry through tableutil.RowsTable so data-origin
// spans are repeated across their covered slots and each projected row keeps
// the same column count as the header, while a header-origin span stays inside
// the header block and is not stamped into a data row.
func expandHTMLTableRows(item schema.ChunkDoc, rowsPerChunk int, includeHeader bool, figures map[[2]int][]schema.ChunkFigure) []schema.ChunkDoc {
	td := item.TableData
	if td == nil {
		return []schema.ChunkDoc{item}
	}
	if rowsPerChunk < 1 {
		rowsPerChunk = 1
	}
	rows, headerCount := tableutil.ResolveRows(td, tableutil.RowsTable), td.HeaderRows
	if headerCount < 0 {
		headerCount = 0
	}
	if len(rows) <= headerCount {
		if !includeHeader {
			common.Warn("TableChunker: dropping table with no data rows because include_header is false",
				zap.String("sheet", item.Sheet),
				zap.Int("total_rows", len(rows)),
				zap.Int("header_rows", headerCount))
			return nil
		}
		out := item
		out.Text = tableutil.RenderTableHTML(td)
		out.TableData = nil
		return []schema.ChunkDoc{out}
	}
	// R1: a row chunk must carry only the tuples of its own data rows. That is
	// only sound when the item carries spreadsheet identity and its matrix was
	// built row-aligned (one five-field tuple per row, header included); a
	// whole-table tuple must not be copied onto every chunk, and PDF items write
	// layout boxes into the same field, so misaligned or non-spreadsheet
	// payloads get no positions at all.
	var matrix [][]float64
	aligned := false
	if item.SheetIndex != nil && len(item.Positions) > 0 {
		if err := json.Unmarshal(item.Positions, &matrix); err == nil && len(matrix) == len(rows) {
			aligned = true
			for _, tuple := range matrix {
				if len(tuple) != 5 {
					aligned = false
					break
				}
			}
		}
	}
	type indexedRow struct {
		cells  []string
		rowIdx int
	}
	dataRows := make([]indexedRow, 0, len(rows)-headerCount)
	for i, row := range rows[headerCount:] {
		rowIdx := headerCount + i
		// Skip rows without any own non-empty cell (including pure layout
		// spacer rows inside a vertical merge whose text only comes from an
		// earlier origin row) so each chunk holds up to rowsPerChunk real data
		// rows.
		hasOwnText := false
		for _, cell := range td.Grid[rowIdx] {
			if !cell.Covered && strings.TrimSpace(cell.Text) != "" {
				hasOwnText = true
				break
			}
		}
		if !hasOwnText {
			continue
		}
		dataRows = append(dataRows, indexedRow{cells: row, rowIdx: rowIdx})
	}
	if len(dataRows) == 0 {
		if !includeHeader {
			common.Warn("TableChunker: dropping table with no non-empty data rows because include_header is false",
				zap.String("sheet", item.Sheet),
				zap.Int("total_rows", len(rows)),
				zap.Int("header_rows", headerCount))
			return nil
		}
		single := item
		single.Text = tableutil.RenderTableHTML(td)
		single.TableData = nil
		return []schema.ChunkDoc{single}
	}

	var headerGrid [][]entity.TableCell
	chunkHeaderRows := 0
	chunkCaption := ""
	if includeHeader {
		headerGrid = tableutil.CloneHeaderBlock(td.Grid, headerCount)
		chunkHeaderRows = len(headerGrid)
		chunkCaption = td.Caption
	}

	out := make([]schema.ChunkDoc, 0, (len(dataRows)+rowsPerChunk-1)/rowsPerChunk)
	for start := 0; start < len(dataRows); {
		end := start + min(rowsPerChunk, len(dataRows)-start)
		batch := dataRows[start:end]
		batchData := make([][]string, len(batch))
		for i, r := range batch {
			batchData[i] = r.cells
		}
		chunkGrid := make([][]entity.TableCell, 0, len(headerGrid)+len(batchData))
		chunkGrid = append(chunkGrid, headerGrid...)
		chunkGrid = append(chunkGrid, cellGrid(batchData)...)

		doc := item
		doc.Text = tableutil.RenderTableHTML(&entity.TableData{
			Grid:       chunkGrid,
			HeaderRows: chunkHeaderRows,
			Caption:    chunkCaption,
		})
		doc.TKNums = nil
		doc.Positions = nil
		doc.TableData = nil
		if aligned {
			tuples := make([][]float64, 0, len(batch))
			for _, r := range batch {
				pos := matrix[r.rowIdx]
				tuples = append(tuples, pos)
				if len(figures) == 0 || pos[0] != float64(*item.SheetIndex) || pos[1] != pos[2] || pos[1] != math.Trunc(pos[1]) {
					continue
				}
				key := [2]int{*item.SheetIndex, int(pos[1])}
				if refs := figures[key]; len(refs) > 0 {
					for _, fig := range refs {
						appendFigure(&doc, fig)
					}
					figures[key] = nil
				}
			}
			if encoded, err := json.Marshal(tuples); err == nil {
				doc.Positions = encoded
			}
		}
		out = append(out, doc)
		start = end
	}
	return out
}

// cellGrid builds a merge-free dense Grid from row-major cell strings. It is
// used to render a table chunk (the projected header rows plus one or more data
// rows) as HTML; merged-cell geometry is intentionally not reconstructed here,
// so the sub-table shows each cell plainly rather than with colspan/rowspan.
func cellGrid(rows [][]string) [][]entity.TableCell {
	grid := make([][]entity.TableCell, len(rows))
	for i, r := range rows {
		grid[i] = make([]entity.TableCell, len(r))
		for j, c := range r {
			grid[i][j] = entity.TableCell{Text: c}
		}
	}
	return grid
}

// tableDataOf returns the structured TableData for an item. The parser emits
// it on ChunkDoc.TableData; items without it (pre-upgrade HTML markup or
// non-table records) return nil and pass through unchanged. Re-chunk always
// re-parses from the source document, so a payload never arrives with HTML
// but no TableData, and no HTML fallback is performed (decision §9.1).
func tableDataOf(item schema.ChunkDoc) *entity.TableData {
	return item.TableData
}

func init() {
	MustRegisterChunker(ComponentNameTableChunker)
}
