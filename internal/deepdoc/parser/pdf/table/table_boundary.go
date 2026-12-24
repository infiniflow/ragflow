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
	"cmp"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func pageEdgeTablesMatch(a, b pdf.Position, pageHeights, medianHeights map[int]float64) bool {
	if !hasTableWidthOverlap(a, b) {
		return false
	}

	page := a.PageNumbers[0]
	lineHeight := medianHeights[page]
	if lineHeight <= 0 {
		lineHeight = 10
	}
	gap := max(0, b.Top)
	if height := pageHeights[page]; height > 0 {
		gap += max(0, height-a.Bottom)
	}
	return gap <= 23*lineHeight
}

func hasTableWidthOverlap(a, b pdf.Position) bool {
	width := max(a.Right-a.Left, b.Right-b.Left)
	overlap := min(a.Right, b.Right) - max(a.Left, b.Left)
	return width > 0 && overlap >= .75*width
}

// A heading only blocks a link when it lies between the two table regions.
func hasTableBoundary(boxes []pdf.TextBox, a, b pdf.Position) bool {
	for _, box := range boxes {
		if box.LayoutType == pdf.LayoutTypeHeader || box.LayoutType == pdf.LayoutTypeFooter {
			continue
		}
		y := (box.Top + box.Bottom) / 2
		between := (box.PageNumber == a.PageNumbers[0] && y > a.Bottom &&
			box.X1 > a.Left && box.X0 < a.Right) ||
			(box.PageNumber == b.PageNumbers[0] && y < b.Top &&
				box.X1 > b.Left && box.X0 < b.Right)
		if !between || isContinuationCaption(box.Text) {
			continue
		}
		if box.LayoutType == pdf.LayoutTypeTitle || box.LayoutType == pdf.LayoutTypeReference ||
			CaptionKind(pdf.Section{Text: box.Text, LayoutType: box.LayoutType}) != "" {
			return true
		}
	}
	return false
}

// A standalone marker or a delimited suffix can describe a continuation.
var continuationMarker = regexp.MustCompile(`(?i)(?:^` + continuationPhrase +
	`|` + parenthesizedContinuation + `|\p{Pd}\s*` + continuationPhrase + `)$`)

func isContinuationCaption(text string) bool {
	return continuationMarker.MatchString(strings.TrimSpace(text))
}

func pageColumnsMatch(a, b pdf.TableItem, ar, br pdf.Position) bool {
	if a.RenderVH || len(a.Grid) == 0 || len(b.Grid) == 0 ||
		a.RegionRight <= a.RegionLeft || b.RegionRight <= b.RegionLeft {
		return true
	}
	left, right := pageColumnDividers(a, ar), pageColumnDividers(b, br)
	if left == nil || right == nil {
		return true
	}
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if math.Abs(left[i]-right[i]) > .065 {
			return false
		}
	}
	return true
}

func pageColumnDividers(table pdf.TableItem, region pdf.Position) []float64 {
	if table.Scale <= 0 {
		return nil
	}
	var columns []pdf.TSRCell
	for _, cell := range table.Cells {
		if cell.Label == "table column" && cell.X1 > cell.X0 {
			columns = append(columns, cell)
		}
	}
	if len(columns) == 0 {
		return nil
	}
	slices.SortFunc(columns, func(a, b pdf.TSRCell) int {
		return cmp.Compare(a.X0, b.X0)
	})
	dividers := make([]float64, 0, max(0, len(columns)-1))
	for i := 1; i < len(columns); i++ {
		x := ((columns[i-1].X1+columns[i].X0)/2 + table.CropOffX) / table.Scale
		dividers = append(dividers, (x-region.Left)/(region.Right-region.Left))
	}
	return dividers
}

const outgoingRowMarker = `(?:(?:comment\s+response\s+)?continued\s+on\s+next\s+page|续下页|下页续)`
const incomingRowMarker = `(?:continued\s+from\s+(?:the\s+)?previous\s+page|接上页|续上页)`

var (
	standaloneRecordID = regexp.MustCompile(`^[\p{P}]*(?:[A-Z]{1,3}|[A-Za-z]+[\p{Pd}./_]?[0-9]+(?:[\p{Pd}./_][0-9]+)*|\(?[0-9]+(?:[.-][0-9]+)*)[.)]?(?:$|\p{P})`)
	punctOnly          = regexp.MustCompile(`^[\p{P}]+$`)
	parentRowNumber    = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
	rowSubitem         = regexp.MustCompile(`(?:^|[；;\n])\s*[（(]([1-9][0-9]{0,2})[）)]`)
	rowContinues       = regexp.MustCompile(`(?i)(?:[（(]\s*` + outgoingRowMarker + `\s*[）)]|(?:^|[\s\p{Zs}])` + outgoingRowMarker + `)\s*[.。:：]?$`)
	rowContinued       = regexp.MustCompile(`(?i)^(?:[（(]\s*` + incomingRowMarker + `\s*[）)]|` + incomingRowMarker + `(?:$|[\s\p{Zs}.。:：]))`)
)

func continuationCount(left, right, anchor pdf.TableItem, source, record [][]pdf.TSRCell) int {
	first := slices.IndexFunc(record[0], func(c pdf.TSRCell) bool { return strings.TrimSpace(c.Text) != "" })
	if first < 0 || left.RenderVH || right.RenderVH || right.HeaderRows > 0 || len(right.Grid) == 0 {
		return 0
	}
	ar, br := tableRegionPositions(left)[0], tableRegionPositions(right)[0]
	ld, rd := pageColumnDividers(left, ar), pageColumnDividers(right, br)
	count := headRowCount(right, right.Grid)
	left.RegionLeft, left.RegionRight = ar.Left, ar.Right
	right.RegionLeft, right.RegionRight = br.Left, br.Right
	if !pageColumnsMatch(left, right, ar, br) || ld == nil || rd == nil || len(ld) != len(rd) || count == 0 || !rowsFitColumns(left, source, ar, ld) || !rowsFitColumns(right, right.Grid[:count], br, rd) {
		return 0
	}
	shared := make(map[int]bool)
	spans, covered := calSpans(shiftGridY(right.Grid, 0), true)
	if spans == nil {
		return 0
	}
	for pos := range covered {
		if pos[0] < count && strings.TrimSpace(right.Grid[pos[0]][pos[1]].Text) != "" {
			return 0
		}
	}
	for origin, span := range spans {
		last := origin[0] + span[1] - 1
		if origin[0] < count {
			if last >= count || span[0] != 1 {
				return 0
			}
			shared[origin[1]] = origin[0] == 0 && last == count-1
		}
	}
	ordinal := slices.ContainsFunc(anchor.Grid[:min(len(anchor.Grid), max(0, anchor.HeaderRows))], func(row []pdf.TSRCell) bool {
		return first < len(row) && slices.Contains([]string{"序号", "no", "no.", "#"}, normalizeTableHeaderCell(row[first].Text))
	})
	if pairedMarkers(source, right.Grid[:count], first, ordinal) ||
		(ordinal && count < len(right.Grid) && rowsFitColumns(right, right.Grid[count:count+1], br, rd) && numberedContinuation(record, right.Grid[:count], right.Grid[count], first, shared)) {
		return count
	}
	return 0
}
func rowsFitColumns(item pdf.TableItem, rows [][]pdf.TSRCell, region pdf.Position, dividers []float64) bool {
	for _, row := range rows {
		if len(row) != len(dividers)+1 || !(region.Right > region.Left) {
			return false
		}
		for col, cell := range row {
			x := (((cell.X0+cell.X1)/2+item.CropOffX)/item.Scale - region.Left) / (region.Right - region.Left)
			if strings.TrimSpace(cell.Text) != "" && (!(cell.X1 > cell.X0 && cell.Y1 > cell.Y0 && x >= 0 && x <= 1) || sort.SearchFloat64s(dividers, x) != col) {
				return false
			}
		}
	}
	return true
}
func headRowCount(item pdf.TableItem, rows [][]pdf.TSRCell) int {
	tops, bottoms := make([]float64, len(rows)), make([]float64, len(rows))
	for i, row := range rows {
		tops[i], bottoms[i] = math.Inf(1), math.Inf(-1)
		for _, cell := range row {
			if strings.TrimSpace(cell.Text) != "" {
				mid := (cell.Y0 + cell.Y1) / 2
				tops[i], bottoms[i] = min(tops[i], mid), max(bottoms[i], mid)
			}
		}
	}
	count, top, bottom := 0, 0.0, 0.0
	for _, band := range item.Cells {
		if band.Label == "table row" && band.Y1 > band.Y0 {
			n := 0
			for n < len(tops) && tops[n] <= bottoms[n] && tops[n] >= band.Y0 && bottoms[n] < band.Y1 {
				n++
			}
			if n > 0 && (n == len(tops) || tops[n] >= band.Y1 || tops[n] > bottoms[n]) {
				if count > 0 && count != n {
					return 0
				}
				count, top, bottom = n, band.Y0, band.Y1
			}
		}
	}
	for _, band := range item.Cells {
		for i := 0; i < count; i++ {
			if tops[i] < band.Y1 && bottoms[i] >= band.Y0 && (band.Label == "table projected row header" || (band.Label == "table row" && i > 0 && band.Y0 > top && tops[i] >= band.Y0 && bottoms[i] < band.Y1)) {
				return 0
			}
		}
	}
	_, _, rowTop, rowBottom := gridBounds(rows)
	next := count + slices.IndexFunc(rows[count:], HasAnyText)
	for _, row := range rows[:count] {
		if next >= count && rowTop[next] > rowBottom[next] && slices.ContainsFunc(row, func(cell pdf.TSRCell) bool {
			return strings.Contains(cell.Label, "spanning") && cell.Y1 >= tops[next]
		}) {
			return 0
		}
	}
	// Use only the accepted TSR band, regardless of OCR box overhang.
	bands := GridRowBands(item.Cells)
	head, hits := -1, 0
	for i, band := range bands {
		center := (band.Y0 + band.Y1) / 2
		if i > 0 && center <= (bands[i-1].Y0+bands[i-1].Y1)/2 {
			return 0
		}
		if center >= top && center < bottom {
			head, hits = i, hits+1
		}
	}
	grid := groupCells(item.Cells, true)
	if hits != 1 || grid == nil {
		return 0
	}
	spans, covered := CalSpans(grid)
	for col := range grid[head] {
		pos := [2]int{head, col}
		if _, origin := spans[pos]; origin || covered[pos] {
			return 0
		}
	}
	return count
}
func numberedContinuation(record, fragments [][]pdf.TSRCell, next []pdf.TSRCell, key int, shared map[int]bool) bool {
	a, b := strings.TrimSpace(record[0][key].Text), strings.TrimSpace(next[key].Text)
	id, _ := strconv.Atoi(a)
	if !parentRowNumber.MatchString(a) || b != strconv.Itoa(id+1) {
		return false
	}
	proved := false
	for col := range next {
		var following []int
		nonempty := false
		for _, row := range fragments {
			text := strings.TrimSpace(row[col].Text)
			if text != "" {
				if col <= key || recordStart(markerBody(text), true) {
					return false
				}
				nonempty = true
				following = append(following, subitemNumbers(text)...)
			}
		}
		if nonempty && !(len(following) == 0 && shared[col]) {
			if len(following) < 2 || !consecutiveSubitems(record, col, following) {
				return false
			}
			proved = true
		}
	}
	return proved
}
func consecutiveSubitems(record [][]pdf.TSRCell, col int, following []int) bool {
	var prior []int
	for i := len(record) - 1; i >= 0 && len(prior) == 0; i-- {
		prior = subitemNumbers(record[i][col].Text)
	}
	for i, n := range following {
		if len(prior) == 0 || n != prior[len(prior)-1]+1+i {
			return false
		}
	}
	return true
}
func markerBody(text string) string {
	return strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(rowContinued.ReplaceAllString(strings.TrimSpace(text), "")), ".。:："))
}
func recordStart(text string, allowSubitem bool) bool {
	if match := rowSubitem.FindStringIndex(text); allowSubitem && len(match) > 0 && match[0] == 0 {
		return false
	}
	fields := strings.Fields(norm.NFKC.String(text))
	for len(fields) > 0 && punctOnly.MatchString(fields[0]) {
		fields = fields[1:]
	}
	return len(fields) > 0 && standaloneRecordID.MatchString(fields[0]) ||
		len(fields) > 2 && punctOnly.MatchString(fields[1]) && standaloneRecordID.MatchString(fields[0]+fields[1]+fields[2])
}

func appendFragments(targetItem pdf.TableItem, target []pdf.TSRCell, fragments [][]pdf.TSRCell) bool {
	dst, bands := groupCells(targetItem.Cells, true), GridRowBands(targetItem.Cells)
	spans, covered := CalSpans(dst)
	for _, row := range fragments {
		for col, cell := range row {
			if value := strings.TrimSpace(cell.Text); value != "" {
				dest := target[col]
				box := pdf.TextBox{X0: dest.X0, X1: dest.X1, Top: dest.Y0, Bottom: dest.Y1}
				hits, pos := 0, [2]int{0, col}
				for i := range bands {
					if findOverlappedWithThreshold(box, bands[i:i+1], 0.3) >= 0 {
						pos[0], hits = i, hits+1
					}
				}
				mapped := hits == 1 && pos[0] < len(dst) && col < len(dst[pos[0]])
				if _, origin := spans[pos]; !mapped || origin || covered[pos] || strings.Contains(dest.Label, "covered") || isHeaderLabel(dest.Label) {
					return false
				}
				target[col].Text = strings.TrimSpace(target[col].Text + " " + value)
			}
		}
	}
	region := tableRegionPositions(targetItem)[0]
	return rowsFitColumns(targetItem, [][]pdf.TSRCell{target}, region, pageColumnDividers(targetItem, region))
}
func subitemNumbers(text string) []int {
	var out []int
	for _, match := range rowSubitem.FindAllStringSubmatch(markerBody(text), -1) {
		n, _ := strconv.Atoi(match[1])
		out = append(out, n)
	}
	return out
}
func pairedMarkers(source, fragments [][]pdf.TSRCell, first int, ordinal bool) bool {
	marked := -1
	for col := range source[0] {
		for i := len(source) - 1; i >= 0; i-- {
			text := strings.TrimSpace(source[i][col].Text)
			if text != "" {
				if rowContinues.MatchString(text) {
					if body := strings.TrimSpace(rowContinues.ReplaceAllString(text, "")); marked >= 0 || recordStart(body, ordinal) {
						return false
					}
					marked = col
				}
				break
			}
		}
	}
	if marked < 0 || (len(source[0]) > 1 && marked <= first) {
		return false
	}
	seen := false
	var following []int
	for _, row := range fragments {
		for col, cell := range row {
			text := strings.TrimSpace(cell.Text)
			if text != "" {
				if col != marked || rowContinued.MatchString(text) == seen || recordStart(markerBody(text), ordinal) {
					return false
				}
				seen = true
				following = append(following, subitemNumbers(text)...)
			}
		}
	}
	return seen && (!ordinal || len(following) == 0 || consecutiveSubitems(source, marked, following))
}
