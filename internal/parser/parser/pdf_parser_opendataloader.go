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
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"ragflow/internal/common"
	"slices"
	"sort"
	"strings"
	"time"
)

// openDataLoaderTimeoutSeconds bounds the single submit call. OpenDataLoader
// parses synchronously, so a stalled server otherwise holds an ingestion worker
// open until the transport's own 20-minute header timeout.
const openDataLoaderTimeoutSeconds = 600

// parsePDFWithOpenDataLoader normalizes the selected server's JSON or Markdown
// output. Explicit tenant configuration never borrows a global endpoint or key.
func parsePDFWithOpenDataLoader(ctx context.Context, filename string, data []byte, parser *PDFParser) ParseResult {
	if len(data) == 0 {
		return emptyPDFResult(filename)
	}
	baseURL := strings.TrimSpace(parser.OpenDataLoaderAPIServer)
	if baseURL == "" && !parser.UseTenantModelConfig {
		baseURL = strings.TrimSpace(common.GetEnv(common.EnvOpenDataLoaderAPIServer))
	}
	if baseURL == "" {
		return ParseResult{Err: fmt.Errorf("parser: OpenDataLoader requires opendataloader_apiserver or OPENDATALOADER_APISERVER")}
	}
	apiKey := strings.TrimSpace(parser.OpenDataLoaderAPIKey)
	if apiKey == "" && !parser.UseTenantModelConfig {
		apiKey = strings.TrimSpace(common.GetEnv(common.EnvOpenDataLoaderAPIKey))
	}

	bodyReader, contentType, err := openDataLoaderMultipart(filename, data, parser)
	if err != nil {
		return ParseResult{Err: err}
	}
	timeout := time.Duration(parser.OpenDataLoaderTimeout) * time.Second
	if timeout <= 0 {
		timeout = openDataLoaderTimeoutSeconds * time.Second
	}
	// Derive from the pipeline context so a cancelled or expiring run stops
	// waiting on the server, and cap it by the configured timeout.
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/file_parse", bodyReader)
	if err != nil {
		return ParseResult{Err: fmt.Errorf("parser: OpenDataLoader request: %w", err)}
	}
	req.Header.Set("Content-Type", contentType)
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := common.GetSSRFHTTPClient().Do(req)
	if err != nil {
		return ParseResult{Err: fmt.Errorf("parser: OpenDataLoader submit: %w", err)}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return ParseResult{Err: fmt.Errorf("parser: OpenDataLoader read: %w", err)}
	}
	if resp.StatusCode >= 300 {
		return ParseResult{Err: fmt.Errorf("parser: OpenDataLoader HTTP %d: %s", resp.StatusCode, string(raw))}
	}
	var payload struct {
		JSONDoc any    `json:"json_doc"`
		MDText  string `json:"md_text"`
	}
	if err = json.Unmarshal(raw, &payload); err != nil {
		return ParseResult{Err: fmt.Errorf("parser: OpenDataLoader decode: %w", err)}
	}
	var jsonWarnings []string
	if payload.JSONDoc != nil {
		sizes, pageCount, geometryErr := openDataLoaderPageGeometry(ctx, data, openDataLoaderPageIndexes(payload.JSONDoc))
		items, warnings := openDataLoaderItemsWithGeometry(payload.JSONDoc, sizes)
		jsonWarnings = warnings
		if len(items) > 0 {
			if pageCount <= 0 {
				// No pdfium geometry (nocgo, or a document it cannot load):
				// fall back to the pages the service reported.
				pageCount = openDataLoaderReportedPageCount(payload.JSONDoc)
			}
			res := pdfItemsToResult(filename, items, pageCount)
			if geometryErr != nil {
				res.Warnings = append(res.Warnings, "OpenDataLoader PDF geometry unavailable: "+geometryErr.Error())
			}
			res.Warnings = append(res.Warnings, warnings...)
			return res
		}
	}
	if strings.TrimSpace(payload.MDText) != "" {
		res := pdfMarkdownToResult(ctx, filename, payload.MDText, 1)
		res.Warnings = append(res.Warnings, jsonWarnings...)
		return res
	}
	return ParseResult{Err: fmt.Errorf("parser: OpenDataLoader returned no parsed content"), Warnings: jsonWarnings}
}

func openDataLoaderMultipart(filename string, data []byte, parser *PDFParser) (io.Reader, string, error) {
	var body strings.Builder
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return nil, "", fmt.Errorf("parser: OpenDataLoader create form file: %w", err)
	}
	if _, err = part.Write(data); err != nil {
		return nil, "", fmt.Errorf("parser: OpenDataLoader write PDF: %w", err)
	}
	if parser.OpenDataLoaderHybrid != "" {
		_ = writer.WriteField("hybrid", parser.OpenDataLoaderHybrid)
	}
	if parser.OpenDataLoaderImageOutput != "" {
		_ = writer.WriteField("image_output", parser.OpenDataLoaderImageOutput)
	}
	if parser.OpenDataLoaderSanitize != nil {
		if *parser.OpenDataLoaderSanitize {
			_ = writer.WriteField("sanitize", "true")
		} else {
			_ = writer.WriteField("sanitize", "false")
		}
	}
	if err = writer.Close(); err != nil {
		return nil, "", fmt.Errorf("parser: OpenDataLoader finalize form: %w", err)
	}
	return strings.NewReader(body.String()), writer.FormDataContentType(), nil
}

// openDataLoaderBleedTolerance is how far past the page edge a box may reach,
// as a fraction of that page dimension. Printed content bleeds slightly; a box
// further out is not a bleed but a disagreement about the coordinate space.
const openDataLoaderBleedTolerance = 0.1

// openDataLoaderItemsWithGeometry flattens every typed element into a parse
// item. pageSizes maps a 0-based page index to the PDF's page size in points;
// when it is nil (nocgo, or a document pdfium cannot load) the items keep
// their text and the reported page number, but carry no positions. The second
// return value reports the pages whose boxes did not fit that page size.
//
// OpenDataLoader reports boxes as [left, bottom, right, top] in PDF points
// with the origin at the bottom-left. The point space is a service contract
// this adapter cannot read, so a box that cannot belong to its page is taken
// as evidence of a different space.
func openDataLoaderItemsWithGeometry(root any, pageSizes map[int][2]float64) ([]map[string]any, []string) {
	return openDataLoaderItemsWithTableBudget(root, pageSizes, openDataLoaderTableSlotBudget)
}

func openDataLoaderItemsWithTableBudget(root any, pageSizes map[int][2]float64, tableBudget int) ([]map[string]any, []string) {
	var blocks []ExternalBlock
	var tableOverBudget bool
	var walk func(any, bool)
	walk = func(node any, figuresOnly bool) {
		switch v := node.(type) {
		case map[string]any:
			if !figuresOnly || openDataLoaderIsFigure(v) {
				if block, ok, overBudget := openDataLoaderBlock(v, tableBudget); ok {
					tableOverBudget = tableOverBudget || overBudget
					blocks = append(blocks, block)
					if block.Type == ExternalBlockTable || overBudget {
						// The table has consumed its cell text, but separately
						// located figures still need their own crop regions.
						figuresOnly = true
					}
				}
			}
			for _, child := range v {
				walk(child, figuresOnly)
			}
		case []any:
			for _, child := range v {
				walk(child, figuresOnly)
			}
		}
	}
	walk(root, false)
	items, warnings := externalBlockMaps(blocks, ExternalBlockOptions{
		Provider:          "OpenDataLoader",
		PageSizes:         externalPageSizes(pageSizes),
		BleedTolerance:    openDataLoaderBleedTolerance,
		FigurePlaceholder: "[Image]",
	})
	if tableOverBudget {
		warnings = append(warnings, "OpenDataLoader: omitted nested table layout exceeding the rendering budget")
	}
	return items, warnings
}

func openDataLoaderIsFigure(el map[string]any) bool {
	switch strings.ToLower(strings.TrimSpace(stringValue(el["type"]))) {
	case "image", "picture", "figure":
		return true
	}
	return false
}

// openDataLoaderBlock reads one typed element. Nodes without a type are
// containers and yield no block.
func openDataLoaderBlock(el map[string]any, tableBudget int) (block ExternalBlock, ok, tableOverBudget bool) {
	rawType, _ := el["type"].(string)
	t := strings.ToLower(strings.TrimSpace(rawType))
	if t == "" {
		return ExternalBlock{}, false, false
	}
	block = ExternalBlock{Type: ExternalBlockText, Text: stringValue(el["content"])}
	if strings.TrimSpace(block.Text) == "" {
		block.Text = stringValue(el["text"])
	}
	switch t {
	case "table":
		block.Type = ExternalBlockTable
		block.HTML = stringValue(el["html"])
		if strings.TrimSpace(block.HTML) == "" {
			block.HTML = stringValue(el["html_content"])
		}
		// Markup wins over cells, so the cells are read only without it. A
		// nested rows/cells table is rendered to markup so its spans survive.
		if strings.TrimSpace(block.HTML) == "" {
			block.HTML, tableOverBudget = openDataLoaderNestedTableHTML(el, tableBudget)
			if summary := strings.TrimSpace(block.Text); block.HTML != "" && summary != "" {
				parts := openDataLoaderNestedTableTextParts(el)
				if summary != strings.Join(parts, "\n") && !slices.Contains(parts, summary) {
					block.Captions = []string{summary}
				}
			}
		}
		if strings.TrimSpace(block.HTML) == "" {
			block.TableCells = openDataLoaderCellRows(el["cells"])
			if tableOverBudget && !rowsHaveText(block.TableCells) {
				// Extracted cell text can contain literal table tags.
				block.Type = ExternalBlockText
				block.Text = openDataLoaderNestedTableText(el, block.Text)
			}
		}
	case "image", "picture", "figure":
		block.Type = ExternalBlockFigure
	case "formula", "equation":
		block.Type = ExternalBlockEquation
	case "title", "heading":
		block.Type = ExternalBlockTitle
	}
	if page, ok := openDataLoaderPageNumber(el); ok {
		block.Page = page
		if box, ok := openDataLoaderBox(el); ok {
			block.Regions = []ExternalRegion{{Page: page, Box: box, BottomLeft: true}}
		}
	}
	return block, true, tableOverBudget
}

// openDataLoaderReportedPageCount is the page-count fallback when pdfium is
// unavailable: prefer the root's page total, then the highest page number any
// element reports (a sparse document must not be counted by distinct pages),
// and finally one, because items exist.
func openDataLoaderReportedPageCount(root any) int {
	if top, ok := root.(map[string]any); ok {
		for _, key := range []string{"number of pages", "number_of_pages", "page count", "page_count"} {
			if count := int(numberValue(top[key])); count > 0 {
				return count
			}
		}
	}
	count := 0
	for page := range collectPDFPageNumbers(root) {
		if page > count {
			count = page
		}
	}
	if count == 0 {
		count = 1
	}
	return count
}

// openDataLoaderPageIndexes lists the zero-based pages the service reported
// content for, so the geometry lookup only opens those pages.
func openDataLoaderPageIndexes(root any) []int {
	pages := collectPDFPageNumbers(root)
	indexes := make([]int, 0, len(pages))
	for page := range pages {
		indexes = append(indexes, page-1)
	}
	sort.Ints(indexes)
	return indexes
}

func openDataLoaderPageNumber(el map[string]any) (int, bool) {
	for _, key := range []string{"page number", "page_number", "page"} {
		if raw, ok := el[key]; ok {
			n := numberValue(raw)
			if page := int(n); n > 0 && float64(page) == n {
				return page, true
			}
		}
	}
	return 0, false
}

func openDataLoaderBox(el map[string]any) ([4]float64, bool) {
	var box [4]float64
	for _, key := range []string{"bounding box", "bounding_box", "bbox"} {
		coords, ok := el[key].([]any)
		if !ok || len(coords) < 4 {
			continue
		}
		for i := 0; i < 4; i++ {
			v, ok := numericAny(coords[i])
			if !ok {
				return box, false
			}
			box[i] = v
		}
		return box, true
	}
	return box, false
}

// openDataLoaderMaxSpan bounds a hostile or malformed cell span so placing it
// cannot drive an unbounded loop. It matches the table HTML parser's clamp.
const openDataLoaderMaxSpan = 1000

// Bound both the output grid and placement work, including overlapping spans.
const openDataLoaderTableSlotBudget = 100_000

// openDataLoaderNestedTableHTML renders the nested rows[].cells[] form
// OpenDataLoader uses for tables. Cells are placed by their 1-based row and
// column numbers, and their row/column spans are kept so a merged cell stays
// merged. An element without rows yields no markup.
func openDataLoaderNestedTableHTML(el map[string]any, budget int) (markup string, overBudget bool) {
	rawRows, ok := el["rows"].([]any)
	if !ok || len(rawRows) == 0 {
		return "", false
	}
	if len(rawRows) > budget {
		return "", true
	}
	type rowNode struct {
		number int
		cells  []any
	}
	rows := make([]rowNode, 0, len(rawRows))
	height, remainingCells := 0, budget
	for i, rawRow := range rawRows {
		row, ok := rawRow.(map[string]any)
		if !ok {
			continue
		}
		logical := numberValue(row["row number"])
		if logical < 1 {
			logical = numberValue(row["row_number"])
		}
		if logical > float64(budget) {
			return "", true
		}
		number := i + 1
		if logical >= 1 && logical == float64(int(logical)) {
			number = int(logical)
		}
		cells, _ := row["cells"].([]any)
		if len(cells) > remainingCells {
			return "", true
		}
		remainingCells -= len(cells)
		height = max(height, number)
		for _, rawCell := range cells {
			if cell, ok := rawCell.(map[string]any); ok {
				span := openDataLoaderSpan(cell, "row span", "row_span")
				if span-1 > budget-number {
					return "", true
				}
				height = max(height, number+span-1)
			}
		}
		rows = append(rows, rowNode{number: number, cells: cells})
	}
	if len(rows) == 0 {
		return "", false
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].number < rows[j].number })

	type originCell struct {
		colSpan, rowSpan int
		text             string
	}
	type sourceCell struct {
		col, colSpan, rowSpan, order int
		text                         string
	}
	origins := make(map[int]map[int]originCell)
	covered := make(map[int]map[int]bool)
	markCovered := func(row, col int) {
		if row < 0 || row >= height || col < 0 {
			return
		}
		if covered[row] == nil {
			covered[row] = map[int]bool{}
		}
		covered[row][col] = true
	}
	width := 0
	maxWidth := budget / height
	remainingSpans := budget
	previousRow, next := -1, 0
	for _, row := range rows {
		r := row.number - 1
		if r != previousRow {
			previousRow, next = r, 0
		}
		source := make([]sourceCell, 0, len(row.cells))
		for j, rawCell := range row.cells {
			cell, ok := rawCell.(map[string]any)
			if !ok {
				continue
			}
			column := numberValue(cell["column number"])
			if column < 1 {
				column = numberValue(cell["column_number"])
			}
			if column > float64(maxWidth) {
				return "", true
			}
			col := 0
			if column >= 1 {
				col = int(column)
			}
			source = append(source, sourceCell{
				col:     col,
				colSpan: openDataLoaderSpan(cell, "column span", "column_span"),
				rowSpan: openDataLoaderSpan(cell, "row span", "row_span"),
				order:   j,
				text:    openDataLoaderTableCellText(cell),
			})
		}
		sort.SliceStable(source, func(i, j int) bool {
			li, lj := source[i].col, source[j].col
			if li <= 0 {
				li = 1 << 30
			}
			if lj <= 0 {
				lj = 1 << 30
			}
			if li != lj {
				return li < lj
			}
			return source[i].order < source[j].order
		})
		for _, cell := range source {
			col := cell.col - 1
			if col < next {
				col = next
			}
			for covered[r][col] {
				col++
			}
			if cell.colSpan > maxWidth-col {
				return "", true
			}
			spanRows := cell.rowSpan
			if spanRows > remainingSpans/cell.colSpan {
				return "", true
			}
			remainingSpans -= spanRows * cell.colSpan
			if origins[r] == nil {
				origins[r] = map[int]originCell{}
			}
			origins[r][col] = originCell{colSpan: cell.colSpan, rowSpan: cell.rowSpan, text: cell.text}
			for dc := 1; dc < cell.colSpan; dc++ {
				markCovered(r, col+dc)
			}
			for dr := 1; dr < spanRows; dr++ {
				for dc := 0; dc < cell.colSpan; dc++ {
					markCovered(r+dr, col+dc)
				}
			}
			if end := col + cell.colSpan; end > width {
				width = end
			}
			next = col + cell.colSpan
		}
	}
	if width == 0 {
		return "", false
	}
	var b strings.Builder
	b.WriteString("<table>")
	for r := range height {
		b.WriteString("<tr>")
		for c := 0; c < width; c++ {
			if cell, ok := origins[r][c]; ok {
				b.WriteString("<td")
				if cell.colSpan > 1 {
					fmt.Fprintf(&b, " colspan=\"%d\"", cell.colSpan)
				}
				if cell.rowSpan > 1 {
					fmt.Fprintf(&b, " rowspan=\"%d\"", cell.rowSpan)
				}
				b.WriteString(">")
				b.WriteString(html.EscapeString(cell.text))
				b.WriteString("</td>")
				continue
			}
			if covered[r][c] {
				// A span origin already covers this slot; emitting a cell here
				// would shift every following column.
				continue
			}
			b.WriteString("<td></td>")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</table>")
	return b.String(), false
}

// openDataLoaderSpan reads the first positive span value, clamped to
// openDataLoaderMaxSpan; an absent or invalid span is one cell.
func openDataLoaderSpan(cell map[string]any, keys ...string) int {
	for _, key := range keys {
		if span := int(numberValue(cell[key])); span > 0 {
			if span > openDataLoaderMaxSpan {
				return openDataLoaderMaxSpan
			}
			return span
		}
	}
	return 1
}

// openDataLoaderTableCellText gathers the text of a cell's kids, which
// OpenDataLoader models as their own paragraphs.
func openDataLoaderTableCellText(cell map[string]any) string {
	var parts []string
	var walk func(any)
	walk = func(node any) {
		switch v := node.(type) {
		case map[string]any:
			if openDataLoaderIsFigure(v) {
				return
			}
			if s := strings.TrimSpace(stringValue(v["content"])); s != "" {
				parts = append(parts, s)
			} else if s := strings.TrimSpace(stringValue(v["text"])); s != "" {
				parts = append(parts, s)
			}
			walk(v["kids"])
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	if s := strings.TrimSpace(stringValue(cell["content"])); s != "" {
		parts = append(parts, s)
	} else if s := strings.TrimSpace(stringValue(cell["text"])); s != "" {
		parts = append(parts, s)
	}
	walk(cell["kids"])
	return strings.Join(parts, "\n")
}

// openDataLoaderNestedTableTextParts reads actual cells without expanding
// coordinates or spans.
func openDataLoaderNestedTableTextParts(el map[string]any) []string {
	rows, _ := el["rows"].([]any)
	var parts []string
	for _, rawRow := range rows {
		row, _ := rawRow.(map[string]any)
		cells, _ := row["cells"].([]any)
		for _, rawCell := range cells {
			cell, _ := rawCell.(map[string]any)
			if body := openDataLoaderTableCellText(cell); body != "" {
				parts = append(parts, body)
			}
		}
	}
	return parts
}

// openDataLoaderNestedTableText retains a distinct summary once alongside the actual cells.
func openDataLoaderNestedTableText(el map[string]any, summary string) string {
	parts := openDataLoaderNestedTableTextParts(el)
	summary = strings.TrimSpace(summary)
	if len(parts) == 0 {
		return summary
	}
	body := strings.Join(parts, "\n")
	if summary == "" || summary == body || slices.Contains(parts, summary) {
		return body
	}
	return summary + "\n" + body
}

func openDataLoaderCellRows(raw any) [][]string {
	cells, ok := raw.([]any)
	if !ok {
		return nil
	}
	rows := make(map[int][]string)
	maxRow := -1
	for _, cellRaw := range cells {
		cell, ok := cellRaw.(map[string]any)
		if !ok {
			continue
		}
		row := int(numberValue(cell["row"]))
		if row == 0 {
			row = int(numberValue(cell["row_index"]))
		}
		rows[row] = append(rows[row], stringValue(cell["content"]))
		if row > maxRow {
			maxRow = row
		}
	}
	if len(rows) == 0 || maxRow < 0 {
		return nil
	}
	// Walk the rows that exist, not every index up to the highest: one far-off
	// row index must not become a scan of that length.
	ordered := make([][]string, 0, len(rows))
	for _, row := range slices.Sorted(maps.Keys(rows)) {
		if row >= 0 {
			ordered = append(ordered, rows[row])
		}
	}
	return ordered
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

func numberValue(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	return 0
}
