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

package table

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

const outgoingRowMarker = `(?:(?:comment\s+response\s+)?continued\s+` + nextPageQualifier + `|续下页|下页续)`
const incomingRowMarker = `(?:continued\s+from\s+(?:the\s+)?previous\s+page|` + fromPreviousPageChinese + `|续上页)`

var (
	standaloneRecordID = regexp.MustCompile(`^(?:[A-Z]{1,3}|[A-Za-z]+[-./_\x{2011}]?[0-9０-９]+(?:[-./_\x{2011}][0-9０-９]+)*|[（(]?[0-9０-９]+(?:[.-][0-9０-９]+)*)[.．)）]?$`)
	prefixedRecordID   = regexp.MustCompile(`^(?:[A-Z]|[0-9０-９]+)[.)）．] +\S`)
	recordIDLetters    = regexp.MustCompile(`[A-Za-z]+`)
	decimalOrDateValue = regexp.MustCompile(`^(?:[+-]?[0-9０-９]+[.][0-9０-９]{2}|[0-9]{4}[-/][0-9]{1,2}[-/][0-9]{1,2})$`)
	completeAmount     = regexp.MustCompile(`^(?:(?:[A-Z]{3}|人民币)\s*|\p{Sc}\s*)?[−+－-]?\s*(?:[0-9０-９]+|[0-9０-９]{1,3}(?:[,，][0-9０-９]{3})+)(?:[.．][0-9０-９]+)?\s*(?:[A-Z]{3}|\p{Sc}|人民币|亿元|万元|千元|元)?$`)
	recordIDDigits     = regexp.MustCompile(`[0-9０-９]+`)
)

var (
	parentRowNumber = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
	rowSubitem      = regexp.MustCompile(`(?:^|[；;\n])\s*[（(]([1-9][0-9]{0,2})[）)]`)
	rowContinues    = regexp.MustCompile(`(?i)(?:[（(]\s*` + outgoingRowMarker + `\s*[）)]|(?:^|[\s\p{Zs}])` + outgoingRowMarker + `)\s*[.。:：]?$`)
	rowContinued    = regexp.MustCompile(`(?i)^(?:[（(]\s*` + incomingRowMarker + `\s*[）)]|` + incomingRowMarker + `(?:$|[\s\p{Zs}.。:：]))`)
)

// pageRowContinuation reports the source tail and rows to consume. It also
// signals when verified row boundaries must survive orphan cleanup.
func pageRowContinuation(left, right pdf.TableItem, leftGrid, rightGrid [][]pdf.TSRCell, ar, br pdf.Position, record [][]pdf.TSRCell, headers []string) (tail, count int, preserve bool) {
	if left.RenderVH || right.RenderVH || len(leftGrid) == 0 || len(rightGrid) == 0 {
		return 0, 0, false
	}
	ld, rd := pageColumnDividers(left, ar), pageColumnDividers(right, br)
	if ld == nil || rd == nil || len(ld) != len(rd) {
		return 0, 0, false
	}
	tail = lastDataRow(left, leftGrid)
	count = headRowCount(right, rightGrid)
	if tail < 0 || count == 0 || !rowFitsColumns(left, leftGrid[tail], ar, ld) {
		return 0, 0, false
	}
	for _, row := range rightGrid[:count] {
		if !rowFitsColumns(right, row, br, rd) {
			return 0, 0, false
		}
	}
	fragments := rightGrid[:count]
	remaining := rightGrid[count:]
	tailGroupStart := tail
	tailGroup := leftGrid[tail : tail+1]
	if len(record) > 0 {
		// The previous page was entirely part of this already accepted record.
		tailGroupStart = 0
		tailGroup = leftGrid
	} else {
		record = tailGroup
	}
	numbered := len(remaining) > 0 && rowFitsColumns(right, remaining[0], br, rd) &&
		hasNumberedRowContinuation(record, fragments, remaining[0], headers)
	marked := hasPairedRowMarkers(tailGroup, fragments)
	if !numbered && !marked {
		return 0, 0, false
	}
	if rowGroupHasCrossColumnSpan(left, leftGrid, tailGroupStart, len(tailGroup)) ||
		rowGroupHasCrossColumnSpan(right, rightGrid, 0, count) ||
		hasIndependentAmounts(record, fragments, headers) {
		return tail, 0, true
	}
	if numbered && !hasIndependentRecord(record[0], fragments, headers, false) {
		return tail, count, true
	}
	if marked && !hasIndependentRecord(record[0], fragments, headers, true) {
		return tail, count, true
	}
	return tail, 0, true
}

func canWriteRowFragments(grid [][]pdf.TSRCell, tail int, fragments [][]pdf.TSRCell, item pdf.TableItem) bool {
	hasSpans := slices.ContainsFunc(grid, func(row []pdf.TSRCell) bool {
		return slices.ContainsFunc(row, func(cell pdf.TSRCell) bool {
			return strings.Contains(cell.Label, "spanning")
		})
	})
	if !hasSpans {
		return true
	}
	_, covered := calSpans(grid, tableColumnCenters(item.Cells), false)
	for _, row := range fragments {
		for col, cell := range row {
			if covered[[2]int{tail, col}] && strings.TrimSpace(cell.Text) != "" {
				return false
			}
		}
	}
	return true
}

func appendRowFragments(grid [][]pdf.TSRCell, tail int, fragments [][]pdf.TSRCell, item pdf.TableItem, region pdf.Position) [][]pdf.TSRCell {
	merged := slices.Clone(grid)
	target := slices.Clone(grid[tail])
	merged[tail] = target
	dividers := pageColumnDividers(item, region)
	edges := append(append([]float64{0}, dividers...), 1)
	y0, y1 := math.Inf(1), math.Inf(-1)
	for _, cell := range target {
		if cell.Y1 > cell.Y0 && cell.Label != "table spanning cell" {
			y0, y1 = min(y0, cell.Y0), max(y1, cell.Y1)
		}
	}
	if y1 <= y0 {
		for _, cell := range target {
			if cell.Y1 > cell.Y0 {
				y0, y1 = min(y0, cell.Y0), max(y1, cell.Y1)
			}
		}
	}
	for _, fragment := range fragments {
		for col, cell := range fragment {
			value := strings.TrimSpace(cell.Text)
			if value == "" {
				continue
			}
			dst := &target[col]
			if dst.X0 == 0 && dst.X1 == 0 && dst.Y0 == 0 && dst.Y1 == 0 && y1 > y0 {
				width := region.Right - region.Left
				dst.X0 = (region.Left+edges[col]*width)*item.Scale - item.CropOffX
				dst.X1 = (region.Left+edges[col+1]*width)*item.Scale - item.CropOffX
				dst.Y0, dst.Y1 = y0, y1
			}
			dst.Text = strings.TrimSpace(dst.Text + " " + value)
		}
	}
	return merged
}

func lastDataRow(item pdf.TableItem, rows [][]pdf.TSRCell) int {
	last := len(rows) - 1
	row := rows[last]
	if len(row) == 0 || !parentRowNumber.MatchString(strings.TrimSpace(row[0].Text)) ||
		HasText([][]pdf.TSRCell{row[1:]}) {
		return last
	}
	// A lone numeral below the detected rows and columns is not a candidate.
	// Its text remains in the output grid.
	bottom := 0.0
	for _, cell := range item.Cells {
		if cell.Label == "table row" || cell.Label == "table column" {
			bottom = max(bottom, cell.Y1)
		}
	}
	if bottom != 0 && row[0].Y0 > bottom {
		return last - 1
	}
	return last
}

func rowFitsColumns(item pdf.TableItem, row []pdf.TSRCell, region pdf.Position, dividers []float64) bool {
	if len(row) != len(dividers)+1 || region.Right <= region.Left {
		return false
	}
	for col, cell := range row {
		if strings.TrimSpace(cell.Text) == "" {
			continue
		}
		center := ((cell.X0+cell.X1)/2 + item.CropOffX) / item.Scale
		x := (center - region.Left) / (region.Right - region.Left)
		if cell.X1 <= cell.X0 || x < 0 || x > 1 {
			return false
		}
		physicalCol := 0
		for _, divider := range dividers {
			if x > divider {
				physicalCol++
			}
		}
		if physicalCol != col {
			return false
		}
	}
	return true
}

// A colspan can originate above the candidate row and cover its destination
// cells. Check the same center coverage as rendering, using TSR bounds for
// columns that have no standalone cells in the grid.
func rowGroupHasCrossColumnSpan(item pdf.TableItem, grid [][]pdf.TSRCell, start, count int) bool {
	var lefts, rights, tops, bottoms []float64
	columns := tableColumnCells(item.Cells)
	for _, cell := range item.Cells {
		if !strings.Contains(cell.Label, "spanning") && cell.ColSpan <= 1 {
			continue
		}
		covered := 0
		for _, column := range columns {
			if spanCoversCenter(cell.X0, cell.X1, column.X0, column.X1) {
				covered++
			}
		}
		if covered < 2 && cell.ColSpan <= 1 {
			continue
		}
		for _, row := range grid[start : start+count] {
			if inside, _ := textInBand(row, cell); inside {
				return true
			}
		}
	}
	for i, row := range grid {
		insideGroup := i >= start && i < start+count
		for col, cell := range row {
			if insideGroup && strings.Contains(cell.Label, "covered") {
				return true
			}
			if cell.ColSpan <= 1 && !strings.Contains(cell.Label, "spanning") {
				continue
			}
			if tops == nil {
				lefts, rights, tops, bottoms = gridBounds(grid)
				if len(tops) != len(grid) || len(columns) != len(lefts) {
					return true
				}
			}
			crosses := cell.ColSpan > 1 || cell.X1 <= cell.X0
			for other, detected := range columns {
				if crosses {
					break
				}
				if other == col {
					continue
				}
				x0, x1 := lefts[other], rights[other]
				if x0 >= x1 {
					x0, x1 = detected.X0, detected.X1
				}
				crosses = spanCoversCenter(cell.X0, cell.X1, x0, x1)
			}
			if !crosses {
				continue
			}
			if insideGroup {
				return true
			}
			for r := start; r < start+count; r++ {
				if tops[r] <= bottoms[r] && spanCoversCenter(cell.Y0, cell.Y1, tops[r], bottoms[r]) {
					return true
				}
			}
		}
	}
	return false
}

// headRowCount identifies a whole physical row at the beginning of the
// continuation. Conflicting row hypotheses are left as separate grid rows.
func headRowCount(item pdf.TableItem, rows [][]pdf.TSRCell) int {
	count := 0
	for _, band := range item.Cells {
		if band.Label != "table row" || band.Y1 <= band.Y0 {
			continue
		}
		n := 0
		for _, row := range rows {
			inside, outside := textInBand(row, band)
			if outside || !inside {
				if inside {
					n = 0
				}
				break
			}
			n++
		}
		if n == 0 {
			continue
		}
		// A projected header is a boundary even when it starts at the
		// same position as the first ordinary row band.
		for _, other := range item.Cells {
			switch other.Label {
			case "table projected row header":
				for _, row := range rows[:n] {
					if inside, _ := textInBand(row, other); inside {
						return 0
					}
				}
			case "table row":
				if other.Y0 <= band.Y0 || other.Y0 >= band.Y1 {
					continue
				}
				for _, row := range rows[1:n] {
					if inside, outside := textInBand(row, other); inside && !outside {
						return 0
					}
				}
			}
		}
		if count != 0 && count != n {
			return 0
		}
		count = n
	}
	return count
}

func textInBand(row []pdf.TSRCell, band pdf.TSRCell) (inside, outside bool) {
	for _, cell := range row {
		if strings.TrimSpace(cell.Text) == "" {
			continue
		}
		mid := (cell.Y0 + cell.Y1) / 2
		if cell.Y1 > cell.Y0 && mid >= band.Y0 && mid < band.Y1 {
			inside = true
		} else {
			outside = true
		}
	}
	return inside, outside
}

func hasNumberedRowContinuation(record, fragments [][]pdf.TSRCell, nextRow []pdf.TSRCell, headers []string) bool {
	keyCol := -1
	knownIDColumn := slices.ContainsFunc(headers, isRecordIDHeader)
	firstField := firstPopulatedColumn(record[0])
	for col, cell := range record[0] {
		header := columnHeader(headers, col)
		if !isRecordIDHeader(header) && (knownIDColumn || header != "" || col != firstField) {
			continue
		}
		key, next := strings.TrimSpace(cell.Text), strings.TrimSpace(nextRow[col].Text)
		if !parentRowNumber.MatchString(key) || !parentRowNumber.MatchString(next) {
			continue
		}
		id, _ := strconv.Atoi(key)
		nextID, _ := strconv.Atoi(next)
		if nextID != id+1 {
			continue
		}
		if keyCol >= 0 {
			return false
		}
		keyCol = col
	}
	if keyCol < 0 {
		return false
	}
	for _, row := range fragments {
		if strings.TrimSpace(row[keyCol].Text) != "" {
			return false
		}
	}
	for col := range record[0] {
		if col == keyCol {
			continue
		}
		var prior []int
		for i := len(record) - 1; i >= 0 && len(prior) == 0; i-- {
			prior = subitemNumbers(record[i][col].Text)
		}
		var following []int
		for _, row := range fragments {
			following = append(following, subitemNumbers(row[col].Text)...)
		}
		if len(prior) == 0 || len(following) < 2 {
			continue
		}
		expected := prior[len(prior)-1] + 1
		continuous := true
		for i, number := range following {
			if number != expected+i {
				continuous = false
				break
			}
		}
		if continuous {
			return true
		}
	}
	return false
}

func recordColumnHeaders(item *pdf.TableItem) []string {
	if item.HeaderRows <= 0 || item.HeaderRows > len(item.Grid) {
		return nil
	}
	columns := tableColumnCells(item.Cells)
	var headers []string
	for _, row := range item.Grid[:item.HeaderRows] {
		if len(columns) > 0 && len(row) != len(columns) {
			// Compressed rows do not index the same physical columns.
			return nil
		}
		for len(headers) < len(row) {
			headers = append(headers, "")
		}
		for col, cell := range row {
			text := normalizeTableHeaderCell(cell.Text)
			if text != "" && !isRecordIDHeader(headers[col]) && !isAmountHeader(headers[col]) {
				headers[col] = text
			}
		}
	}
	return headers
}

func columnHeader(headers []string, col int) string {
	if col < len(headers) {
		return headers[col]
	}
	return ""
}

func isRecordIDHeader(header string) bool {
	switch strings.TrimRight(header, ".:：") {
	// Include the header vocabulary from the original sequenceColumn rule.
	case "#", "id", "no", "record", "record id", "record no", "record number", "row id", "row no",
		"item no", "item number", "serial no", "serial number", "序号", "编号", "行号", "条款号", "项号":
		return true
	}
	return false
}

func hasIndependentAmounts(record, fragments [][]pdf.TSRCell, headers []string) bool {
	for col := range record[0] {
		header := columnHeader(headers, col)
		if !isAmountHeader(header) {
			continue
		}
		hasAmount := func(row []pdf.TSRCell) bool {
			value, _ := splitIncomingMarker(row[col].Text)
			value = strings.TrimSpace(rowContinues.ReplaceAllString(value, ""))
			if (strings.HasPrefix(value, "(") && strings.HasSuffix(value, ")")) ||
				(strings.HasPrefix(value, "（") && strings.HasSuffix(value, "）")) {
				value = strings.TrimSpace(strings.Trim(value, "()（）"))
			}
			// Keep the legacy numeric-value recognition for bare values.
			n, err := strconv.ParseFloat(strings.TrimSuffix(value, "%"), 64)
			return (err == nil && !math.IsInf(n, 0) && !math.IsNaN(n)) || completeAmount.MatchString(value)
		}
		// A complete value on each side supplies independent record evidence.
		if slices.ContainsFunc(record, hasAmount) && slices.ContainsFunc(fragments, hasAmount) {
			return true
		}
	}
	return false
}

func isAmountHeader(header string) bool {
	if units := strings.IndexAny(header, "(（/／:："); units >= 0 {
		header = strings.TrimSpace(header[:units])
	}
	switch header {
	case "单价", "总价", "价款":
		return true
	}
	if strings.HasSuffix(header, "金额") {
		return true
	}
	for _, word := range strings.Fields(header) {
		if word == "amount" {
			return true
		}
	}
	return header == "price" || header == "cost" || strings.HasSuffix(header, " price") || strings.HasSuffix(header, " cost")
}

func recordIDForm(text string) string {
	if !standaloneRecordID.MatchString(text) {
		return ""
	}
	text = strings.Trim(text, "(（)）.．")
	text = strings.ReplaceAll(text, "\u2011", "-")
	return recordIDLetters.ReplaceAllString(recordIDDigits.ReplaceAllString(text, "#"), "A")
}

func firstPopulatedColumn(row []pdf.TSRCell) int {
	return slices.IndexFunc(row, func(cell pdf.TSRCell) bool {
		return strings.TrimSpace(cell.Text) != ""
	})
}

func hasIndependentRecord(tail []pdf.TSRCell, fragments [][]pdf.TSRCell, headers []string, guardUnlabelledFirstField bool) bool {
	firstField := firstPopulatedColumn(tail)
	knownIDColumn := slices.ContainsFunc(headers, isRecordIDHeader)
	for col, cell := range tail {
		previous := strings.TrimSpace(cell.Text)
		previousForm := recordIDForm(previous)
		header := columnHeader(headers, col)
		idColumn := isRecordIDHeader(header)
		startsWithMarker := false
		for _, row := range fragments {
			text := strings.TrimSpace(row[col].Text)
			if text == "" {
				continue
			}
			if rest, marked := splitIncomingMarker(text); marked {
				startsWithMarker = true
				if idColumn && rest != "" {
					return true
				}
				if guardUnlabelledFirstField && !knownIDColumn && col <= firstField &&
					(recordIDForm(rest) != "" || prefixedRecordID.MatchString(rest)) {
					return true
				}
				continue
			}
			if idColumn {
				return true
			}
			form := recordIDForm(text)
			// Values and parenthesized subitems in later fields are not record IDs.
			matchingValue := col > firstField &&
				((decimalOrDateValue.MatchString(previous) && decimalOrDateValue.MatchString(text)) ||
					(rowSubitem.MatchString(previous) && rowSubitem.MatchString(text)))
			if header == "" && form != "" && !matchingValue && (col < firstField || form == previousForm) {
				return true
			}
			if startsWithMarker {
				if firstField == col && (form != "" || prefixedRecordID.MatchString(text)) {
					return true
				}
				continue
			}
			if guardUnlabelledFirstField && !knownIDColumn && col <= firstField && !rowContinues.MatchString(previous) {
				return true
			}
		}
	}
	return false
}

func splitIncomingMarker(text string) (string, bool) {
	text = strings.TrimSpace(text)
	marker := rowContinued.FindStringIndex(text)
	if marker == nil {
		return text, false
	}
	rest := strings.TrimLeftFunc(text[marker[1]:], func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(".。:：", r)
	})
	return rest, true
}

func subitemNumbers(text string) []int {
	body, _ := splitIncomingMarker(text)
	var out []int
	for _, match := range rowSubitem.FindAllStringSubmatch(body, -1) {
		n, _ := strconv.Atoi(match[1])
		out = append(out, n)
	}
	return out
}

func hasPairedRowMarkers(tailGroup, fragments [][]pdf.TSRCell) bool {
	var outgoing, incoming []int
	seenText := make([]bool, len(tailGroup[0]))
	for col := range tailGroup[0] {
		for i := len(tailGroup) - 1; i >= 0; i-- {
			text := strings.TrimSpace(tailGroup[i][col].Text)
			if text == "" {
				continue
			}
			if rowContinues.MatchString(text) {
				outgoing = append(outgoing, col)
			}
			break
		}
	}
	for _, row := range fragments {
		for col, cell := range row {
			text := strings.TrimSpace(cell.Text)
			if text == "" {
				continue
			}
			if rowContinued.MatchString(text) {
				if seenText[col] {
					return false
				}
				incoming = append(incoming, col)
			}
			seenText[col] = true
		}
	}
	return len(outgoing) == 1 && slices.Equal(outgoing, incoming)
}
