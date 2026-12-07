package table

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"ragflow/internal/common"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"

	"go.uber.org/zap"
)

// A detected table keeps its DLA rectangle separate from the boxes supplying
// its text. Prefer that rectangle for page order and boundary tests.
func hasTableRegion(t pdf.TableItem) bool {
	return len(t.RegionPositions) > 0 || (t.RegionRight > t.RegionLeft && t.RegionBottom > t.RegionTop)
}

func tablesTouchPageBreak(a, b pdf.Position, heights map[int]float64) bool {
	ah, bh := heights[a.PageNumbers[0]], heights[b.PageNumbers[0]]
	if (ah > 0 && ah-a.Bottom > min(140, ah*.16)) ||
		(bh > 0 && b.Top > min(140, bh*.16)) {
		return false
	}
	// Ordinary page margins are expected. Reject the link when the
	// trailing and leading whitespace together leave a large gap.
	return ah <= 0 || bh <= 0 || ah-a.Bottom+b.Top <= min(210, .25*min(ah, bh))
}

// Only boxes between the two regions can block this link. A heading after a
// continuation does not stop it from attaching to the preceding page.
func interveningTableBoundary(boxes []pdf.TextBox, a, b pdf.Position) string {
	for _, box := range boxes {
		if box.LayoutType == pdf.LayoutTypeHeader || box.LayoutType == pdf.LayoutTypeFooter {
			continue
		}
		y := (box.Top + box.Bottom) / 2
		between := (box.PageNumber == a.PageNumbers[0] && y > a.Bottom &&
			box.X1 > a.Left && box.X0 < a.Right) ||
			(box.PageNumber == b.PageNumbers[0] && y < b.Top && box.X1 > b.Left && box.X0 < b.Right)
		if !between {
			continue
		}
		if isContinuationCaption(box.Text) {
			continue
		}
		if box.LayoutType == pdf.LayoutTypeTitle || box.LayoutType == pdf.LayoutTypeReference ||
			IsCaptionBox(box.Text, box.LayoutType) {
			return box.LayoutType
		}
	}
	return ""
}

func isContinuationCaption(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	return text == "续表" || text == "continued" || reCaptionContinuation.MatchString(text) ||
		strings.HasSuffix(text, "（续）") || strings.HasSuffix(text, "(continued)")
}

func hasContinuationCaption(boxes []pdf.TextBox, region pdf.Position) bool {
	for _, box := range boxes {
		if box.PageNumber == region.PageNumbers[0] && box.Bottom <= region.Top+3 &&
			box.Bottom >= region.Top-45 && box.X1 > region.Left && box.X0 < region.Right &&
			isContinuationCaption(box.Text) {
			return true
		}
	}
	return false
}

// The centers of consecutive TSR column edges are less sensitive to overlaps
// in the model's column boxes than the edges themselves.
func columnDividers(t pdf.TableItem, region pdf.Position) []float64 {
	if t.Scale <= 0 {
		return nil
	}
	var columns []pdf.TSRCell
	for _, cell := range t.Cells {
		if cell.Label == "table column" {
			columns = append(columns, cell)
		}
	}
	slices.SortFunc(columns, func(a, b pdf.TSRCell) int {
		if a.X0 < b.X0 {
			return -1
		}
		if a.X0 > b.X0 {
			return 1
		}
		return 0
	})
	var structural []pdf.TSRCell
	for _, column := range columns {
		enclosed := 0
		for _, other := range columns {
			if other.X1-other.X0 < (column.X1-column.X0)/2 &&
				(other.X0+other.X1)/2 > column.X0 && (other.X0+other.X1)/2 < column.X1 {
				enclosed++
			}
		}
		if enclosed < 2 {
			structural = append(structural, column)
		}
	}
	columns = structural
	var dividers []float64
	for i := 1; i < len(columns); i++ {
		edge := ((columns[i-1].X1+columns[i].X0)/2 + t.CropOffX) / t.Scale
		dividers = append(dividers, (edge-region.Left)/(region.Right-region.Left))
	}
	return dividers
}

func compatibleTableColumns(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Abs(a[i]-b[i]) > .065 {
			return false
		}
	}
	return true
}

// Repeated headers sometimes occupy several TSR rows on one page and one row
// on the other. Compare the text per column for the leading block before
// removing it from the continuation.
func repeatedHeaderRows(a, b pdf.TableItem) int {
	rows := a.HeaderRows
	if rows == 0 && len(a.Grid) > 1 && len(b.Grid) > 1 && sequenceColumn(a) == 0 {
		// An unlabelled row can be a repeated header when it has the
		// same textual labels and the following records continue.
		labels := headerTextByColumn(a.Grid[:1])
		if len(labels) > 1 && labels[0] != "" && labels[1] != "" &&
			slices.Equal(labels, headerTextByColumn(b.Grid[:1])) &&
			nextRowNumber(rowKey(a.Grid[len(a.Grid)-1]), rowKey(b.Grid[1])) {
			return 1
		}
	}
	if rows <= 0 || rows > len(a.Grid) {
		return 0
	}
	want := headerTextByColumn(a.Grid[:rows])
	for _, value := range want {
		if value != "" {
			for n := 1; n <= min(len(b.Grid), rows+1); n++ {
				if slices.Equal(want, headerTextByColumn(b.Grid[:n])) {
					return n
				}
			}
			break
		}
	}
	return 0
}

func headerTextByColumn(rows [][]pdf.TSRCell) []string {
	var columns []string
	for _, row := range rows {
		for len(columns) < len(row) {
			columns = append(columns, "")
		}
		for col, cell := range row {
			if !strings.Contains(cell.Label, "covered") {
				columns[col] += strings.Join(strings.Fields(strings.ToLower(cell.Text)), "")
			}
		}
	}
	return columns
}

func rowKey(row []pdf.TSRCell) string {
	if len(row) == 0 {
		return ""
	}
	return strings.TrimSpace(row[0].Text)
}

func nextRowNumber(a, b string) bool {
	ap, av, _ := splitRowNumber(a)
	bp, bv, _ := splitRowNumber(b)
	return av > 0 && bv == av+1 && ap == bp
}

func splitRowNumber(value string) (string, int, bool) {
	head, tail, dotted := strings.Cut(value, ".")
	if dotted {
		i := strings.LastIndexByte(value, '.')
		head, tail = value[:i+1], value[i+1:]
	} else {
		head, tail = "", value
	}
	n, err := strconv.Atoi(tail)
	if err != nil || n <= 0 || n > 999 {
		return "", 0, false
	}
	for _, ch := range head {
		if ch != '.' && (ch < '0' || ch > '9') {
			return "", 0, false
		}
	}
	return head, n, dotted
}

func isNumericTableValue(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	_, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
	return err == nil
}

// A label with an embedded identifier can open a new record even when
// the identifier column is empty because of a vertical span.
var tableRecordLabel = regexp.MustCompile(`^[\pL][\pL ]{0,15}\s*\d{1,6}\s*[:：]`)

func hasRowPayload(row []pdf.TSRCell) bool {
	for col := 1; col < len(row); col++ {
		if strings.TrimSpace(row[col].Text) != "" {
			return true
		}
	}
	return false
}

// A split row needs independent evidence of an existing record and a leading
// fragment. A new identifier or amount on a continuation row ends the fragment.
func splitTableRow(a, b [][]pdf.TSRCell, repeated int, leadingKey bool) (int, int, bool) {
	last := len(a) - 1
	// A stray page number detected just below the table can have no payload.
	// Leave it in the grid, but it cannot act as the last record.
	for last >= 0 && !hasRowPayload(a[last]) {
		last--
	}
	if last < 0 || repeated >= len(b) || len(a[last]) != len(b[repeated]) {
		return last, 0, false
	}
	tail := a[last]
	key := rowKey(tail)
	first := b[repeated]
	if leadingKey && nextRowNumber(key, rowKey(first)) {
		return last, 0, true
	}
	if rowKey(first) != "" {
		return last, 0, false
	}
	sharedText, completeValue := 0, false
	for col := 1; col < len(tail); col++ {
		value, fragment := strings.TrimSpace(tail[col].Text), strings.TrimSpace(first[col].Text)
		if isNumericTableValue(fragment) || tableRecordLabel.MatchString(fragment) {
			return last, 0, false
		}
		if isNumericTableValue(value) && len(tail) > 3 {
			completeValue = true
		}
		if utf8.RuneCountInString(value) > 1 && utf8.RuneCountInString(fragment) > 1 {
			sharedText++
		}
	}
	end := repeated
	for ; end < len(b); end++ {
		row := b[end]
		if len(row) != len(tail) || rowKey(row) != "" || !hasRowPayload(row) {
			break
		}
		hasIndependentValue := false
		for col := 1; col < len(row); col++ {
			hasIndependentValue = hasIndependentValue || isNumericTableValue(row[col].Text) ||
				tableRecordLabel.MatchString(strings.TrimSpace(row[col].Text))
		}
		if hasIndependentValue {
			break
		}
	}
	if end == repeated || sharedText == 0 {
		return last, 0, false
	}
	_, n, dotted := splitRowNumber(key)
	if (leadingKey && ((end < len(b) && nextRowNumber(key, rowKey(b[end]))) || (n > 0 && dotted && repeated > 0))) ||
		(completeValue && sharedText >= 2 && end < len(b)) {
		return last, end - repeated, true
	}
	return last, 0, false
}

func appendRowFragments(row []pdf.TSRCell, fragments [][]pdf.TSRCell) []pdf.TSRCell {
	row = slices.Clone(row)
	for _, fragment := range fragments {
		for col, cell := range fragment {
			text := strings.TrimSpace(cell.Text)
			if text == "" || strings.Contains(cell.Label, "covered") {
				continue
			}
			row[col].Text = strings.TrimSpace(row[col].Text + " " + text)
		}
	}
	return row
}

func logTableBoundary(a, b pdf.Position, reason string, joinedRows int) {
	common.Debug("deepdoc cross-page table boundary",
		zap.Ints("pages", []int{a.PageNumbers[0] + 1, b.PageNumbers[0] + 1}),
		zap.Float64s("from", []float64{a.Left, a.Top, a.Right, a.Bottom}),
		zap.Float64s("to", []float64{b.Left, b.Top, b.Right, b.Bottom}),
		zap.String("reason", reason), zap.Int("joined_rows", joinedRows))
}

func legacyTableProximity(b, a pdf.Position, medianHeights, pageHeights map[int]float64) bool {
	if a.Right < b.Left || b.Right < a.Left {
		return false
	}
	page := a.PageNumbers[0]
	mh := medianHeights[page]
	if mh <= 0 {
		mh = 10
	}
	gap := (b.Top+b.Bottom)/2 - a.Bottom
	if gap >= 0 {
		return gap+pageHeights[page] <= mh*23
	}
	return pageHeights[page] <= 0 || a.Bottom >= pageHeights[page]-mh*23
}

func tableContinuation(a, b, header pdf.TableItem, ar, br pdf.Position, explicit bool) (repeated, splitAt, splitRows int, reason string) {
	overlap := min(ar.Right, br.Right) - max(ar.Left, br.Left)
	if overlap < .75*max(ar.Right-ar.Left, br.Right-br.Left) && !explicit {
		return 0, 0, 0, "different horizontal extent"
	}

	repeated = repeatedHeaderRows(header, b)
	ah, aok := tableHeaderOf(&header)
	bh, bok := tableHeaderOf(&b)
	if repeated == 0 && aok && bok && ah.hasText && bh.hasText && !canMergeTableHeader(ah, aok, bh, bok) {
		return 0, 0, 0, "different headers"
	}

	sequenceCol := sequenceColumn(header)
	if sequenceCol < 0 && header.HeaderRows == 0 {
		sequenceCol = inferredSequenceColumn(header.Grid)
		if sequenceCol < 0 {
			sequenceCol = inferredSequenceColumn(a.Grid)
		}
	}
	leadingKey := sequenceCol == 0
	splitAt, splitRows, rowEvidence := splitTableRow(a.Grid, b.Grid, repeated, leadingKey)
	follows, reset := followingRecord(a, b, repeated, splitAt, sequenceCol)
	if reset {
		return 0, 0, 0, "sequence number reset"
	}
	textEvidence := continuesTextColumn(a, b) || continuesHeaderOnlyTable(a, b, ar)
	left, right := columnDividers(a, ar), columnDividers(b, br)
	if !compatibleTableColumns(left, right) && !textEvidence &&
		!repeatedHeaderBridgesMissingDivider(header, b, repeated, len(left), len(right)) {
		return 0, 0, 0, "different column dividers"
	}
	if repeated > 0 || rowEvidence || follows || textEvidence || explicit {
		if splitRows >= len(b.Grid)-repeated {
			splitRows = 0
		}
		return repeated, splitAt, splitRows, ""
	}
	return 0, 0, 0, "missing continuation evidence"
}

// A text-only continuation can have its occupied TSR column shifted when
// neighboring columns are entirely blank. Check the actual text coordinates
// and require the previous line to end in punctuation that opens a fragment.
func continuesTextColumn(a, b pdf.TableItem) bool {
	if len(a.Grid) == 0 || len(b.Grid) == 0 || a.Scale <= 0 || b.Scale <= 0 {
		return false
	}
	tail, ok := singleTextCell(a.Grid[len(a.Grid)-1])
	if !ok || !strings.ContainsRune("，、", lastTableRune(tail.Text)) {
		return false
	}
	head, ok := singleTextCell(b.Grid[0])
	return ok && math.Abs((tail.X0+a.CropOffX)/a.Scale-(head.X0+b.CropOffX)/b.Scale) <= 10
}

func singleTextCell(row []pdf.TSRCell) (pdf.TSRCell, bool) {
	var cell pdf.TSRCell
	for _, candidate := range row {
		if strings.TrimSpace(candidate.Text) == "" {
			continue
		}
		if cell.Text != "" || utf8.RuneCountInString(candidate.Text) < 16 {
			return pdf.TSRCell{}, false
		}
		cell = candidate
	}
	return cell, cell.Text != ""
}

// A repeated multicolumn header plus a consistent assembled grid can
// recover from a missing raw TSR column. Keep rejecting conflicting
// geometry when both pages report the same number of dividers.
func repeatedHeaderBridgesMissingDivider(a, b pdf.TableItem, repeated, left, right int) bool {
	if repeated <= 0 || repeated >= len(b.Grid) || a.HeaderRows <= 0 || a.HeaderRows >= len(a.Grid) ||
		max(left, right)-min(left, right) != 1 {
		return false
	}
	labels := headerTextByColumn(a.Grid[:a.HeaderRows])
	if len(labels) != max(left, right)+1 ||
		len(a.Grid[a.HeaderRows]) != len(labels) || len(b.Grid[repeated]) != len(labels) {
		return false
	}
	for _, label := range labels {
		if label == "" {
			return false
		}
	}
	return true
}

func sequenceColumn(t pdf.TableItem) int {
	for _, row := range t.Grid[:min(len(t.Grid), max(1, t.HeaderRows))] {
		for col, cell := range row {
			switch normalizeTableHeaderCell(cell.Text) {
			case "#", "id", "no", "no.", "item no", "item no.", "row no", "row no.",
				"序号", "编号", "行号", "条款号":
				return col
			}
		}
	}
	return -1
}

// For an unlabelled leading column, look for an index run on that page
// before trusting it across a break. An OCR-merged non-leading column
// also needs a visible index label near the top of the grid.
func inferredSequenceColumn(grid [][]pdf.TSRCell) int {
	if len(grid) == 0 {
		return -1
	}
	hasIndexLabel := false
	for _, row := range grid[:min(3, len(grid))] {
		for _, cell := range row {
			hasIndexLabel = hasIndexLabel || strings.HasPrefix(strings.TrimSpace(cell.Text), "序号")
		}
	}
	previous := make(map[int]string)
	sequenceCol := -1
	for _, row := range grid {
		for col, cell := range row {
			value := strings.TrimSpace(cell.Text)
			if (col == 0 || hasIndexLabel) && previous[col] == "1" && value == "2" {
				if sequenceCol >= 0 && sequenceCol != col {
					return -1
				}
				sequenceCol = col
			}
			if value != "" {
				previous[col] = value
			}
		}
	}
	return sequenceCol
}

// Only a recognized index column may supply cross-page numbering evidence.
// OCR may shift that column by one grid slot, so locate it by its page X
// coordinate on the continuation when there is no repeated header.
func followingRecord(a, b pdf.TableItem, repeated, last, col int) (follows, reset bool) {
	if col < 0 || last < 0 || repeated >= len(b.Grid) || col >= len(a.Grid[last]) {
		return false, false
	}
	left := a.Grid[last][col]
	key := strings.TrimSpace(left.Text)
	_, previous, _ := splitRowNumber(key)
	if previous == 0 {
		return false, false
	}
	row := b.Grid[repeated]
	if repeated > 0 || col == 0 || a.Scale <= 0 || b.Scale <= 0 {
		if col >= len(row) {
			return false, false
		}
		value := strings.TrimSpace(row[col].Text)
		return nextRowNumber(key, value), value == "1"
	}
	ax := ((left.X0+left.X1)/2 + a.CropOffX) / a.Scale
	for _, cell := range row {
		bx := ((cell.X0+cell.X1)/2 + b.CropOffX) / b.Scale
		if math.Abs(ax-bx) <= 12 {
			value := strings.TrimSpace(cell.Text)
			return nextRowNumber(key, value), value == "1"
		}
	}
	return false, false
}

func lastTableRune(s string) rune {
	r, _ := utf8.DecodeLastRuneInString(strings.TrimSpace(s))
	return r
}

// A table may begin with only its header on the preceding page. The main body
// column can be the only column the TSR model detects on the next page.
func continuesHeaderOnlyTable(a, b pdf.TableItem, region pdf.Position) bool {
	if len(a.Grid) < 1 || len(a.Grid) > 4 || len(b.Grid) < 2 ||
		region.Bottom-region.Top > 50 || a.Scale <= 0 || b.Scale <= 0 {
		return false
	}
	body, ok := singleTextCell(b.Grid[0])
	if !ok || (body.X1-body.X0)/b.Scale < .55*(region.Right-region.Left) {
		return false
	}
	start := (body.X0 + b.CropOffX) / b.Scale
	end := (body.X1 + b.CropOffX) / b.Scale
	inside, before := 0, 0
	for _, row := range a.Grid {
		for _, label := range row {
			value := strings.TrimSpace(label.Text)
			if value == "" {
				continue
			}
			if isNumericTableValue(value) || utf8.RuneCountInString(value) > 16 {
				return false
			}
			center := ((label.X0+label.X1)/2 + a.CropOffX) / a.Scale
			if center >= start && center <= end {
				inside++
			} else if center < start {
				before++
			}
		}
	}
	return inside > 0 && before >= 2
}
