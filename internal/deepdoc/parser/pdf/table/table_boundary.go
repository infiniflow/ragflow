package table

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func pageEdgeTablesMatch(a, b pdf.Position, pageHeights, medianHeights map[int]float64) bool {
	width := max(a.Right-a.Left, b.Right-b.Left)
	overlap := min(a.Right, b.Right) - max(a.Left, b.Left)
	if width <= 0 || overlap < .75*width {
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

func isContinuationCaption(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if marker := reEnglishTableCaptionPrefix.FindStringIndex(text); marker != nil {
		return reCaptionContinuation.MatchString(strings.TrimSpace(text[marker[1]:]))
	}
	return text == "续表" || text == "continued" || reCaptionContinuation.MatchString(text) ||
		strings.HasSuffix(text, "（续）") || strings.HasSuffix(text, "(continued)")
}

func continuationCaptionAbove(boxes []pdf.TextBox, region pdf.Position) bool {
	for _, box := range boxes {
		if box.X1 > region.Left && box.X0 < region.Right &&
			box.Bottom >= region.Top-45 && box.Bottom <= region.Top+3 && isContinuationCaption(box.Text) {
			return true
		}
	}
	return false
}

// Without inferred header metadata, only an explicit continuation caption and
// at least three matching labels justify tolerating a one-letter OCR error.
func sameLeadingHeader(a, b []pdf.TSRCell) bool {
	if len(a) != len(b) || len(a) < 3 {
		return false
	}
	exact, substitutions := 0, 0
	for i := range a {
		left := normalizeTableHeaderCell(a[i].Text)
		right := normalizeTableHeaderCell(b[i].Text)
		if left == "" || right == "" {
			return false
		}
		if left == right {
			exact++
			continue
		}
		l, r := []rune(left), []rune(right)
		if len(l) < 5 || len(l) != len(r) {
			return false
		}
		for j := range l {
			if l[j] != r[j] {
				if !unicode.IsLetter(l[j]) || !unicode.IsLetter(r[j]) || substitutions > 0 {
					return false
				}
				substitutions++
			}
		}
	}
	return exact >= 3
}

func pageColumnsMatch(a, b pdf.TableItem, ar, br pdf.Position) bool {
	if a.RenderVH || a.RegionRight <= a.RegionLeft || b.RegionRight <= b.RegionLeft {
		return true
	}
	width := func(grid [][]pdf.TSRCell) int {
		n := 0
		for _, row := range grid {
			n = max(n, len(row))
		}
		return n
	}
	if width(a.Grid) != width(b.Grid) {
		return false
	}
	left, right := pageColumnDividers(a, ar), pageColumnDividers(b, br)
	if len(left) == 0 && len(right) == 0 {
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
