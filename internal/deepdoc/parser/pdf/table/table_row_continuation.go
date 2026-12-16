package table

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

const outgoingRowMarker = `(?:(?:comment\s+response\s+)?continued\s+on\s+next\s+page|续下页|下页续)`
const incomingRowMarker = `(?:continued\s+from\s+(?:the\s+)?previous\s+page|接上页|续上页)`

var (
	parentRowNumber = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
	rowSubitem      = regexp.MustCompile(`(?:^|[；;\n])\s*[（(]([1-9][0-9]{0,2})[）)]`)
	rowContinues    = regexp.MustCompile(`(?i)(?:[（(]\s*` + outgoingRowMarker + `\s*[）)]|(?:^|[\s\p{Zs}])` + outgoingRowMarker + `)\s*[.。:：]?$`)
	rowContinued    = regexp.MustCompile(`(?i)^(?:[（(]\s*` + incomingRowMarker + `\s*[）)]|` + incomingRowMarker + `(?:$|[\s\p{Zs}.。:：]))`)
)

// pageRowContinuation returns the source tail index and the number of rows to consume.
func pageRowContinuation(left, right pdf.TableItem, leftGrid, rightGrid [][]pdf.TSRCell, ar, br pdf.Position, leftGroupConsumed bool) (int, int) {
	if left.RenderVH || right.RenderVH || len(leftGrid) == 0 || len(rightGrid) == 0 {
		return 0, 0
	}
	ld, rd := pageColumnDividers(left, ar), pageColumnDividers(right, br)
	if ld == nil || rd == nil || len(ld) != len(rd) {
		return 0, 0
	}
	tail := lastDataRow(left, leftGrid)
	count := headRowCount(right, rightGrid)
	if tail < 0 || count == 0 || !rowFitsColumns(left, leftGrid[tail], ar, ld) {
		return 0, 0
	}
	for _, row := range rightGrid[:count] {
		if !rowFitsColumns(right, row, br, rd) {
			return 0, 0
		}
	}
	fragments := rightGrid[:count]
	remaining := rightGrid[count:]
	tailGroup := leftGrid[tail : tail+1]
	if leftGroupConsumed {
		// Every row on the previous page belonged to the same physical group.
		tailGroup = leftGrid
	}
	numbered := !leftGroupConsumed && len(remaining) > 0 && rowFitsColumns(right, remaining[0], br, rd) &&
		hasNumberedRowContinuation(leftGrid[tail], fragments, remaining[0])
	if !numbered && !hasPairedRowMarkers(tailGroup, fragments) {
		return 0, 0
	}

	return tail, count
}

func appendRowFragments(grid [][]pdf.TSRCell, tail int, fragments [][]pdf.TSRCell) [][]pdf.TSRCell {
	merged := slices.Clone(grid)
	merged[tail] = slices.Clone(grid[tail])
	for _, fragment := range fragments {
		for col, cell := range fragment {
			if value := strings.TrimSpace(cell.Text); value != "" {
				dst := &merged[tail][col]
				dst.Text = strings.TrimSpace(dst.Text + " " + value)
			}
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

func hasNumberedRowContinuation(tail []pdf.TSRCell, fragments [][]pdf.TSRCell, nextRow []pdf.TSRCell) bool {
	key := strings.TrimSpace(tail[0].Text)
	next := strings.TrimSpace(nextRow[0].Text)
	if !parentRowNumber.MatchString(key) || !parentRowNumber.MatchString(next) {
		return false
	}
	id, _ := strconv.Atoi(key)
	nextID, _ := strconv.Atoi(next)
	if nextID != id+1 {
		return false
	}
	for _, row := range fragments {
		if strings.TrimSpace(row[0].Text) != "" {
			return false
		}
	}
	for col := 1; col < len(tail); col++ {
		prior := subitemNumbers(tail[col].Text)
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

func subitemNumbers(text string) []int {
	var out []int
	for _, match := range rowSubitem.FindAllStringSubmatch(strings.TrimSpace(text), -1) {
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
			} else if col == 0 && !seenText[col] {
				// Protect independent records unless the first column starts
				// with a marker in this physical row group.
				return false
			}
			seenText[col] = true
		}
	}
	return len(outgoing) == 1 && slices.Equal(outgoing, incoming)
}
