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
	"time"
	"unicode"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/entity"
)

const outgoingRowMarker = `(?:(?:comment\s+response\s+)?continued\s+` + nextPageQualifier + `|续下页|下页续)`
const incomingRowMarker = `(?:continued\s+from\s+(?:the\s+)?previous\s+page|` + fromPreviousPageChinese + `|续上页)`

var (
	// A leading enumerated heading is independent even when no numeric
	// sequence can be established (e.g. "B. New record").
	recordIDLetters    = regexp.MustCompile(`[A-Za-z]+`)
	standaloneRecordID = regexp.MustCompile(`^(?:[A-Z]{1,3}|[A-Za-z]+[-./_\x{2011}]?[0-9０-９]+(?:[-./_\x{2011}][0-9０-９]+)*|[（(]?[0-9０-９]+(?:[.-][0-9０-９]+)*)[.．)）]?$`)
	prefixedRecordID   = regexp.MustCompile(`^(?:[A-Z]|[0-9０-９]+)[.)）．] +\S`)
	completeAmount     = regexp.MustCompile(`^(?:(?:[A-Z]{3}|人民币)\s*|\p{Sc}\s*)?[−+－-]?\s*(?:[0-9０-９]+|[0-9０-９]{1,3}(?:[,，][0-9０-９]{3})+)(?:[.．][0-9０-９]+)?\s*(?:[A-Z]{3}|\p{Sc}|人民币|亿元|万元|千元|元)?$`)
)

var (
	parentRowNumber = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
	rowSubitem      = regexp.MustCompile(`(?:^|[；;\n])\s*[（(]([1-9][0-9]{0,2})[）)]`)
	rowContinues    = regexp.MustCompile(`(?i)(?:[（(]\s*` + outgoingRowMarker + `\s*[）)]|(?:^|[\s\p{Zs}])` + outgoingRowMarker + `)\s*[.。:：]?$`)
	rowContinued    = regexp.MustCompile(`(?i)^(?:[（(]\s*` + incomingRowMarker + `\s*[）)]|` + incomingRowMarker + `(?:$|[\s\p{Zs}.。:：]))`)
)

// pageRowContinuation runs only after the ordinary cross-page table gate.
// Physical rows establish the candidate band; existing TableData owners
// supply the record values and cell boundaries.
func pageRowContinuation(left, right pdf.TableItem, leftGrid, rightGrid [][]pdf.TSRCell,
	leftData, rightData *entity.TableData, ar, br pdf.Position, previousConsumed, recordIndependent bool,
	record []entity.TableCell, recordParts, history [][]entity.TableCell, headers []string, numbering map[int]numberPattern) (tail, count int, columns continuationColumns, candidate int) {
	if left.RenderVH || right.RenderVH || len(leftGrid) == 0 || len(rightGrid) == 0 ||
		leftData == nil || rightData == nil || len(leftData.Grid) != len(leftGrid) || len(rightData.Grid) != len(rightGrid) {
		return 0, 0, columns, candidate
	}
	tail = lastDataRow(left, leftGrid)
	if tail < 0 {
		return 0, 0, columns, candidate
	}
	count = headRowCount(right, rightGrid, rightData.Grid)
	if count == 0 || (right.HeaderRows > 0 && len(rightGrid) == len(right.Grid)) {
		return tail, 0, columns, candidate
	}
	fragments := rightData.Grid[:count]
	remaining := rightData.Grid[count:]
	tailGroup := leftData.Grid[tail : tail+1]
	if previousConsumed {
		tailGroup = leftData.Grid[:tail+1]
	}
	if len(record) == 0 {
		record = tailGroup[0]
	}
	if len(recordParts) == 0 {
		recordParts = tailGroup
	}
	// The actual page-head group is a possible continuation before the owner
	// plan is checked. Its unresolved identity cannot train a later seam.
	if hasPotentialRowContinuation(tailGroup, recordParts, fragments) {
		candidate = count
	}
	ld, rd := logicalPageColumnDividers(left, ar), logicalPageColumnDividers(right, br)
	if ld == nil || rd == nil || len(ld) != len(rd) || !rowFitsColumns(left, leftGrid[tail], ar, ld) {
		return tail, 0, columns, candidate
	}
	for _, row := range rightGrid[:count] {
		if !rowFitsColumns(right, row, br, rd) {
			return tail, 0, columns, candidate
		}
	}
	marked := hasPairedRowMarkers(tailGroup, fragments)
	width := len(ld) + 1
	sameWidth := func(rows [][]entity.TableCell) bool {
		return !slices.ContainsFunc(rows, func(row []entity.TableCell) bool { return len(row) != width })
	}
	if len(record) != width || !sameWidth(tailGroup) || !sameWidth(recordParts) || !sameWidth(fragments) {
		return tail, 0, columns, candidate
	}
	// The boundary probe uses confirmed records before the break and the first
	// separately retained record after it. Candidate fragments never train it.
	learnNumbering(numbering, headers, history)
	nextRecord := len(remaining) > 0 && len(remaining[0]) == width && rowFitsColumns(right, rightGrid[count], br, rd) && independentRecordRows(right, rightGrid, rightData.Grid)[count]
	var next []entity.TableCell
	if nextRecord {
		next = remaining[0]
		if recordIndependent {
			learnNumbering(numbering, headers, [][]entity.TableCell{record, next})
		}
	}
	activeNumbering := numbering
	// An already confirmed horizontal span may supply the owner when the
	// other page only sees one covered slot. Use precisely the same
	// correspondence for semantic evidence and the eventual owner plan.
	columns, compatible := matchContinuationColumns(record, fragments)
	if !compatible {
		return tail, 0, columns, candidate
	}
	if slices.ContainsFunc(columns.width, func(n int) bool { return n > 1 }) {
		alignedTail := columns.alignEvidence(tailGroup)
		alignedParts := columns.alignEvidence(recordParts)
		if alignedTail == nil || alignedParts == nil {
			return tail, 0, columns, candidate
		}
		alignedRecord := columns.alignEvidence([][]entity.TableCell{record})
		alignedFragments := columns.alignEvidence(fragments)
		if alignedRecord == nil || alignedFragments == nil {
			return tail, 0, columns, candidate
		}
		record, fragments, recordParts = alignedRecord[0], alignedFragments, alignedParts
		marked = hasPairedRowMarkers(alignedTail, fragments)
		headers = columns.alignHeaders(headers)
		activeNumbering = make(map[int]numberPattern)
		ambiguous := make(map[int]bool)
		for c, pattern := range numbering {
			if c >= len(columns.owner) {
				continue
			}
			origin := columns.owner[c]
			if prior, exists := activeNumbering[origin]; exists && prior != pattern {
				ambiguous[origin] = true
			}
			activeNumbering[origin] = pattern
		}
		for c := range ambiguous {
			delete(activeNumbering, c)
		}
		if nextRecord {
			alignedNext := columns.alignEvidence([][]entity.TableCell{next})
			nextRecord = alignedNext != nil
			if nextRecord {
				next = alignedNext[0]
				if recordIndependent {
					learnNumbering(activeNumbering, headers, [][]entity.TableCell{record, next})
				}
			}
		}
	}
	numbered := nextRecord && hasNumberedRowContinuation(record, recordParts, fragments, next, activeNumbering)
	if !numbered && !marked {
		return tail, 0, columns, candidate
	}
	candidate = count
	if hasIndependentAmounts([][]entity.TableCell{record}, fragments, headers) ||
		hasIndependentRecord(record, fragments, headers, activeNumbering, marked) {
		return tail, 0, columns, candidate
	}
	return tail, count, columns, candidate
}

// Independent records occupy a detected TSR row band without another Grid
// fragment of that band. Use the same text/owner membership as headRowCount.
func independentRecordRows(item pdf.TableItem, rows [][]pdf.TSRCell, logical [][]entity.TableCell) map[int]bool {
	membership := make(map[int]int)
	shared := make(map[int]bool)
	for _, band := range GridRowBands(item.Cells) {
		var members []int
		for r, row := range rows {
			inside, outside := textInBand(row, logical, r, band)
			if inside {
				members = append(members, r)
				if outside {
					shared[r] = true
				}
			}
		}
		for _, r := range members {
			membership[r]++
			if len(members) != 1 {
				shared[r] = true
			}
		}
	}
	out := make(map[int]bool)
	for r, n := range membership {
		out[r] = n == 1 && !shared[r]
	}
	return out
}

func appendRowFragments(grid [][]pdf.TSRCell, tail int, fragments [][]pdf.TSRCell, item pdf.TableItem, region pdf.Position) [][]pdf.TSRCell {
	merged := slices.Clone(grid)
	target := slices.Clone(grid[tail])
	merged[tail] = target
	dividers := logicalPageColumnDividers(item, region)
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
	if len(rows) == len(item.Grid) && last < item.HeaderRows {
		return -1
	}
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
		if physicalCol != col && !strings.Contains(cell.Label, "spanning") {
			return false
		}
	}
	return true
}

// headRowCount identifies a whole physical row at the beginning of the
// continuation. Conflicting row hypotheses are left as separate grid rows.
func headRowCount(item pdf.TableItem, rows [][]pdf.TSRCell, logical [][]entity.TableCell) int {
	type hypothesis struct {
		band  pdf.TSRCell
		count int
	}
	var choices []hypothesis
	for _, band := range item.Cells {
		if band.Label != "table row" || band.Y1 <= band.Y0 {
			continue
		}
		n := 0
		for r, row := range rows {
			inside, outside := textInBand(row, logical, r, band)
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
		for _, other := range item.Cells {
			switch other.Label {
			case "table projected row header":
				for r, row := range rows[:n] {
					if inside, _ := textInBand(row, logical, r, other); inside {
						return 0
					}
				}
			case "table row":
				if other.Y0 <= band.Y0 || other.Y0 >= band.Y1 {
					continue
				}
				for r, row := range rows[1:n] {
					if inside, outside := textInBand(row, logical, r+1, other); inside && !outside {
						return 0
					}
				}
			}
		}
		choices = append(choices, hypothesis{band, n})
	}
	if len(choices) == 0 {
		return 0
	}
	best := choices[0]
	for _, choice := range choices {
		if choice.count > best.count {
			best = choice
		}
	}
	for _, choice := range choices {
		if choice.count == best.count {
			continue
		}
		// A shorter overlapping detection is redundant if a common owner
		// explicitly covers the additional fragments of the longer detection.
		commonOwner := false
		for _, c := range logical[0] {
			if !c.Covered && c.RowSpan >= best.count {
				commonOwner = true
				break
			}
		}
		if !commonOwner || choice.band.Y0 > best.band.Y0 || choice.band.Y1 >= best.band.Y1 {
			return 0
		}
	}
	return best.count
}

func textInBand(row []pdf.TSRCell, logical [][]entity.TableCell, r int, band pdf.TSRCell) (inside, outside bool) {
	// Horizontal merged owners are row-local evidence. A vertically shared
	// owner can cover later independent records, so its full bounds cannot
	// determine the physical row of the originating text.
	shared := func(col int) bool {
		if col >= len(logical[r]) {
			return false
		}
		cell := logical[r][col]
		if cell.Covered {
			cell = logical[cell.OriginRow][cell.OriginCol]
		}
		return cell.RowSpan > 1
	}
	local := false
	for c, cell := range row {
		if strings.TrimSpace(cell.Text) != "" && !shared(c) {
			local = true
			break
		}
	}
	for c, cell := range row {
		if strings.TrimSpace(cell.Text) == "" || (local && shared(c)) {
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

func hasNumberedRowContinuation(record []entity.TableCell, recordParts, fragments [][]entity.TableCell, nextRow []entity.TableCell, numbering map[int]numberPattern) bool {
	keyCol := numberingColumn(numbering)
	if keyCol < 0 || keyCol >= len(record) || keyCol >= len(nextRow) || !numbering[keyCol].follows(record[keyCol].Text, nextRow[keyCol].Text) {
		return false
	}
	for _, row := range fragments {
		if recordBody(row[keyCol].Text) != "" {
			return false
		}
	}
	for col := range record {
		if col == keyCol {
			continue
		}
		var prior []int
		for i := len(recordParts) - 1; i >= 0 && len(prior) == 0; i-- {
			if col < len(recordParts[i]) {
				prior = subitemNumbers(recordParts[i][col].Text)
			}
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

func recordColumnHeaders(td *entity.TableData, detected int) []string {
	if td == nil || detected <= 0 || detected > len(td.Grid) {
		return nil
	}
	var headers []string
	for _, row := range td.Grid[:detected] {
		for len(headers) < len(row) {
			headers = append(headers, "")
		}
		for col, cell := range row {
			if cell.Covered {
				continue
			}
			value := normalizeTableHeaderCell(cell.Text)
			if value == "" {
				continue
			}
			for c := col; c < min(len(row), col+max(1, cell.ColSpan)); c++ {
				if !isRecordIDHeader(headers[c]) && !isAmountHeader(headers[c]) {
					headers[c] = value
				}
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

func hasIndependentAmounts(record, fragments [][]entity.TableCell, headers []string) bool {
	for col := range record[0] {
		header := columnHeader(headers, col)
		if !isAmountHeader(header) {
			continue
		}
		hasAmount := func(row []entity.TableCell) bool {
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

func firstPopulatedColumn(row []entity.TableCell) int {
	return slices.IndexFunc(row, func(cell entity.TableCell) bool { return strings.TrimSpace(cell.Text) != "" })
}

func hasIndependentRecord(tail []entity.TableCell, fragments [][]entity.TableCell, headers []string, numbering map[int]numberPattern, markedContinuation bool) bool {
	firstField := firstPopulatedColumn(tail)
	knownIDColumn := slices.ContainsFunc(headers, isRecordIDHeader)
	selected := numberingColumn(numbering)
	for col, cell := range tail {
		header := columnHeader(headers, col)
		leading := !knownIDColumn && col <= firstField && (selected < 0 || col <= selected)
		seenMarker := false
		for _, row := range fragments {
			text, marked := splitIncomingMarker(row[col].Text)
			afterMarker := seenMarker && !marked
			seenMarker = seenMarker || marked
			text = recordBody(text)
			if text == "" {
				continue
			}
			if isRecordIDHeader(header) {
				return true
			}
			if pattern, learned := numbering[col]; learned {
				// A confirmed ID column uses its format to recognize a new
				// value, including a skipped or restarted sequence. It does
				// not establish a new pattern from candidate text.
				if _, compatible := pattern.value(text); compatible || sameCompactIDStructure(cell.Text, text, false) {
					return true
				}
			}
			if !knownIDColumn && (len(numbering) == 0 || leading) && header == "" {
				// This is a local candidate boundary check, not a training sample.
				// Only a complete field with the same advancing ID structure can veto.
				if _, ok := independentNumberPattern(cell.Text, text, col == firstField, false); ok {
					return true
				}
				// Matching compact ID fields also protect skipped
				// identifiers. This is a veto, not +1 evidence.
				if sameCompactIDStructure(cell.Text, text, markedContinuation && leading && col == firstField) {
					return true
				}
			}
			if !leading {
				continue
			}
			if (col == firstField && afterMarker && standaloneRecordID.MatchString(text)) || col < firstField || (markedContinuation && ((!seenMarker && !rowContinues.MatchString(strings.TrimSpace(cell.Text))) || prefixedRecordID.MatchString(text))) {
				return true
			}
		}
	}
	return false
}

// sameCompactIDStructure recognizes a complete record boundary without
// learning a sequence. Unlabelled numeric IDs require a leading field;
// ordinary decimal amounts and dates still lack that identity evidence.
func sameCompactIDStructure(previous, next string, allowNumeric bool) bool {
	previous, next = recordBody(previous), recordBody(next)
	if !standaloneRecordID.MatchString(previous) || !standaloneRecordID.MatchString(next) {
		return false
	}
	if !strings.ContainsFunc(previous, unicode.IsLetter) || !strings.ContainsFunc(next, unicode.IsLetter) {
		if !allowNumeric || !atomicRecordNumber(previous) || !atomicRecordNumber(next) {
			return false
		}
	}
	if completeAmount.MatchString(previous) && completeAmount.MatchString(next) &&
		(!allowNumeric || strings.Trim(previous, "0123456789") != "" || strings.Trim(next, "0123456789") != "") {
		return false
	}
	return slices.Equal(digitRuns.Split(recordIDLetters.ReplaceAllString(previous, "A"), -1), digitRuns.Split(recordIDLetters.ReplaceAllString(next, "A"), -1))
}

// numberPattern retains the actual invariant prefix/suffix of a sequence.
// It is learned from two independent values in the same logical column.
type numberPattern struct {
	prefix, suffix string
}

func numberingColumn(numbering map[int]numberPattern) int {
	selected := -1
	for col := range numbering {
		if selected < 0 || col < selected {
			selected = col
		}
	}
	return selected
}

var digitRuns = regexp.MustCompile(`[0-9]+`)

func recordBody(text string) string {
	text, _ = splitIncomingMarker(text)
	text = strings.TrimSpace(rowContinues.ReplaceAllString(text, ""))
	return strings.Map(func(r rune) rune {
		if r >= '０' && r <= '９' {
			return '0' + r - '０'
		}
		switch r {
		case '\u2011', '－':
			return '-'
		case '＋':
			return '+'
		case '．':
			return '.'
		case '，':
			return ','
		}
		return r
	}, text)
}

func (p numberPattern) value(text string) (int64, bool) {
	text = recordBody(text)
	if !strings.HasPrefix(text, p.prefix) || !strings.HasSuffix(text, p.suffix) ||
		len(text) <= len(p.prefix)+len(p.suffix) {
		return 0, false
	}
	digits := text[len(p.prefix) : len(text)-len(p.suffix)]
	if strings.Trim(digits, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	return n, err == nil
}

func (p numberPattern) follows(previous, next string) bool {
	a, aok := p.value(previous)
	b, bok := p.value(next)
	return aok && bok && b > a && b-a == 1
}

func inferNumberPattern(previous, next string) (numberPattern, bool) {
	previous = recordBody(previous)
	for _, digits := range digitRuns.FindAllStringIndex(previous, -1) {
		pattern := numberPattern{prefix: previous[:digits[0]], suffix: previous[digits[1]:]}
		if pattern.follows(previous, next) {
			return pattern, true
		}
	}
	return numberPattern{}, false
}

// atomicRecordNumber accepts compact whole-field identifiers, excluding
// dates and whitespace-delimited narrative. The advancing digit run is
// established from the two actual field values.
func atomicRecordNumber(text string) bool {
	text = recordBody(text)
	if text == "" || strings.IndexFunc(text, unicode.IsSpace) >= 0 || !digitRuns.MatchString(text) {
		return false
	}
	if _, err := time.Parse("2006-1-2", strings.ReplaceAll(text, "/", "-")); err == nil {
		return false
	}
	return true
}

func independentNumberPattern(previous, next string, allowNumeric, explicitID bool) (numberPattern, bool) {
	if !atomicRecordNumber(previous) || !atomicRecordNumber(next) {
		return numberPattern{}, false
	}
	p, ok := inferNumberPattern(previous, next)
	if !ok {
		return p, false
	}
	// A candidate value alone cannot establish a later numeric ID. In the
	// learning path, both sampled values are independent records. A compound
	// record number may advance its final numerical component.
	body := recordBody(previous)
	if strings.HasPrefix(body, "(") || strings.HasPrefix(body, "（") {
		return p, false
	}
	amountDecoration := strings.ContainsFunc(body, func(r rune) bool { return unicode.IsLetter(r) || unicode.Is(unicode.Sc, r) }) ||
		strings.ContainsRune(body, ',') || strings.ContainsRune("+-−", []rune(body)[0])
	decoratedAmount := completeAmount.MatchString(body) && completeAmount.MatchString(recordBody(next)) && amountDecoration
	_, percentErr := strconv.ParseFloat(strings.TrimSuffix(body, "%"), 64)
	percent := strings.HasSuffix(body, "%") && percentErr == nil
	if (!explicitID && (decoratedAmount || percent)) || (!allowNumeric && !strings.ContainsFunc(body, unicode.IsLetter)) {
		return p, false
	}
	if digitRuns.MatchString(p.suffix) {
		return p, false
	}
	return p, true
}

// Learn only from complete record rows of the same table. The latest
// confirmed pair can establish a changed prefix or new section of numbering.
func learnNumbering(numbering map[int]numberPattern, headers []string, rows [][]entity.TableCell) {
	previous := make(map[int]string)
	knownIDColumn := slices.ContainsFunc(headers, isRecordIDHeader)
	// A table has one inferred numbering column. An explicit ID field takes
	// precedence; among independently supported columns use the earliest one.
	for col := range numbering {
		if knownIDColumn && !isRecordIDHeader(columnHeader(headers, col)) {
			delete(numbering, col)
		}
	}
	selected := numberingColumn(numbering)
	for col := range numbering {
		if col != selected {
			delete(numbering, col)
		}
	}
	for _, row := range rows {
		for col, cell := range row {
			header := columnHeader(headers, col)
			explicit := isRecordIDHeader(header)
			if !explicit && (knownIDColumn || header != "") {
				continue
			}
			body := recordBody(cell.Text)
			if body == "" {
				continue
			}
			if pattern, ok := independentNumberPattern(previous[col], body, true, explicit); ok {
				if selected < 0 || col <= selected {
					if col != selected {
						clear(numbering)
						selected = col
					}
					numbering[col] = pattern
				}
			}
			previous[col] = body
		}
	}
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

func hasPairedRowMarkers(tailGroup, fragments [][]entity.TableCell) bool {
	var outgoing, incoming []int
	seenText := make(map[int]bool)
	for i := len(tailGroup) - 1; i >= 0; i-- {
		for col, cell := range tailGroup[i] {
			text := strings.TrimSpace(cell.Text)
			if text == "" || seenText[col] {
				continue
			}
			if rowContinues.MatchString(text) {
				outgoing = append(outgoing, col)
			}
			seenText[col] = true
		}
	}
	clear(seenText)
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
