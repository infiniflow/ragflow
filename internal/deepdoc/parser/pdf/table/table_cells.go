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
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.uber.org/zap"

	"ragflow/internal/common"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
)

// ── TSR cell grouping ──────────────────────────────────────────────────

// GroupTSRCellsToRows groups TSR cells into rows by Y proximity.
// This is the basic fallback grouping used when model-specific grouping
// (e.g. EE label-aware grouping) is not applicable.
func GroupTSRCellsToRows(cells []pdf.TSRCell) [][]pdf.TSRCell {
	if len(cells) == 0 {
		return nil
	}
	if len(cells) == 1 {
		return [][]pdf.TSRCell{{cells[0]}}
	}
	heights := make([]float64, len(cells))
	for i, c := range cells {
		heights[i] = c.Y1 - c.Y0
	}
	sort.Float64s(heights)
	medianH := heights[len(heights)/2]
	if medianH <= 0 {
		medianH = 10
	}
	rowThreshold := medianH * 0.5

	sort.Slice(cells, func(i, j int) bool {
		if math.Abs(cells[i].Y0-cells[j].Y0) < rowThreshold {
			return cells[i].X0 < cells[j].X0
		}
		return cells[i].Y0 < cells[j].Y0
	})

	var rows [][]pdf.TSRCell
	var curRow []pdf.TSRCell
	curY := 0.0
	for _, c := range cells {
		if len(curRow) == 0 {
			curRow = append(curRow, c)
			curY = c.Y0
			continue
		}
		if c.Y0-curY > rowThreshold {
			rows = append(rows, curRow)
			curRow = []pdf.TSRCell{c}
			curY = c.Y0
		} else {
			curRow = append(curRow, c)
		}
	}
	if len(curRow) > 0 {
		rows = append(rows, curRow)
	}
	for _, row := range rows {
		sort.Slice(row, func(i, j int) bool { return row[i].X0 < row[j].X0 })
	}
	return rows
}

// ── cell text filling ──────────────────────────────────────────────────

// FillCellTextFromBoxes assigns PDF text boxes to TSR grid cells:
//
//  1. For each box, pick the single BEST row by vertical-overlap ratio
//     inter(box,rowStrip)/area(box) >= 0.3, tie-broken by inter/rowArea on the
//     row strip.
//  2. Within that row, pick the TIGHTEST column by horizontal edge/center
//     distance, requiring vertical overlap (NO threshold). The box lands in
//     exactly ONE cell (R,C).
//  3. Multiple boxes mapped to the same (R,C) are concatenated.
//
// This avoids the flaws of a many-to-many 2-D cell-overlap filter
// (inter(box,cell)/area(box) >= 0.3 on every cross-product cell), which
// duplicated straddling boxes into two cells, dropped boxes whose 2-D cell
// overlap was < 0.3 even though their row-vertical overlap was >= 0.3, and
// lacked the inter/cellArea tie-break.
//
// The 0.85 guard (BoxMatchesCell) is retained for PRE-FILLED cells only: if a
// cell already carries text (e.g. per-cell OCR in the rotated path), a
// detected box overrides it only when it sits almost entirely inside the cell
// (>= 0.85). Empty cells accept any box the row/column selection picked.
func FillCellTextFromBoxes(cells []pdf.TSRCell, boxes []pdf.TextBox) {
	FillCellTextFromBoxesWithRows(cells, boxes, nil)
}

// FillCellTextFromBoxesWithRows is FillCellTextFromBoxes with the per-row
// strip X range taken from the original TSR "table row" component bboxes
// instead of the grid column union.
//
// Using the raw TSR row component bbox prevents a col-0 box straddling two
// rows from falsely passing the 0.3 threshold against an artificially widened
// full-width strip when TSR emits a row line that does not cover the table
// edge.
//
// rowStrips are the TSR "table row" components (data rows only — header /
// projrowheader components are excluded by the caller). Each is matched to a
// grid row band by Y coordinate via matchRowStrip, so the override applies to
// every data row regardless of whether the table has a header. Rows with no
// matching TSR row component (e.g. header rows) keep the grid-union strip X.
func FillCellTextFromBoxesWithRows(cells []pdf.TSRCell, boxes []pdf.TextBox, rowStrips []pdf.TSRCell) {
	common.Debug("fillCellTextFromBoxes", zap.Int("cells", len(cells)), zap.Int("boxes", len(boxes)))
	if len(cells) == 0 || len(boxes) == 0 {
		return
	}

	// Group cells into row bands by their top coordinate. The grid is a TSR
	// row×column cross-product, so every cell in a row shares the same Y band.
	// A row band spans the full table width (union of its cells) unless
	// narrowed by a matching TSR "table row" component.
	//
	// Spanning cells are folded into the nearest band by Y0 instead of opening
	// their own band. GroupCells extends a span cell's bbox across the covered
	// region, so its Y0 differs from the sibling cells' Y0; a separate band
	// would span several TSR rows and the top-containment rule would swallow
	// every covered box into it, emptying the real rows. Spanning cells never
	// define a row on their own.
	type rowBand struct {
		y0, y1  float64
		stripX0 float64
		stripX1 float64
		cells   []int // indices into `cells`
	}
	var rows []rowBand
	// Group cells into the same row band by exact top coordinate. A TSR
	// cross-product grid (GroupCells) assigns every cell in a row the SAME
	// Y0 value, and distinct rows differ by at least a row height, so a tiny
	// epsilon is enough and never merges two real rows.
	const yTol = 1e-6
	// Pass 1: build bands from non-spanning cells only.
	for i := range cells {
		c := &cells[i]
		if c.X1 <= c.X0 || c.Y1 <= c.Y0 {
			continue // degenerate / span-covered cell: not a fill target
		}
		if strings.Contains(c.Label, "spanning") {
			continue
		}
		rb := &rowBand{}
		found := false
		for ri := range rows {
			if math.Abs(rows[ri].y0-c.Y0) <= yTol {
				rb = &rows[ri]
				found = true
				break
			}
		}
		if !found {
			rows = append(rows, rowBand{
				y0: c.Y0, y1: c.Y1, stripX0: c.X0, stripX1: c.X1,
			})
			rb = &rows[len(rows)-1]
		}
		if c.X0 < rb.stripX0 {
			rb.stripX0 = c.X0
		}
		if c.X1 > rb.stripX1 {
			rb.stripX1 = c.X1
		}
		if c.Y1 > rb.y1 {
			rb.y1 = c.Y1
		}
		rb.cells = append(rb.cells, i)
	}
	// Pass 2: fold spanning cells into the nearest band by Y0. GroupCells
	// extends a span cell's bbox across the covered region, so its Y0 differs
	// from its own row's other cells; a separate band would span several TSR
	// rows and the top-containment rule would swallow every covered box into
	// it, emptying the real rows. Spanning cells never define a row on their
	// own; the span cell stays a fill target in that band (its covered boxes'
	// R/C labels still point at the span cell's column), but it must NOT
	// extend the band's Y/X geometry — its bbox already covers the span.
	for i := range cells {
		c := &cells[i]
		if c.X1 <= c.X0 || c.Y1 <= c.Y0 {
			continue
		}
		if !strings.Contains(c.Label, "spanning") {
			continue
		}
		best, bestD := -1, math.Inf(1)
		for ri := range rows {
			if d := math.Abs(rows[ri].y0 - c.Y0); d < bestD {
				best, bestD = ri, d
			}
		}
		if best < 0 {
			continue
		}
		rows[best].cells = append(rows[best].cells, i)
	}
	// Stable ordering: rows top-to-bottom, cells left-to-right (first-wins
	// tie-breaking on row/column overlap).
	sort.Slice(rows, func(i, j int) bool { return rows[i].y0 < rows[j].y0 })
	for ri := range rows {
		sort.Slice(rows[ri].cells, func(a, b int) bool {
			return cells[rows[ri].cells[a]].X0 < cells[rows[ri].cells[b]].X0
		})
	}
	// Replace each grid row's strip X with the matching TSR "table row"
	// component's own bbox X (see FillCellTextFromBoxesWithRows doc). Matching
	// is by Y band, not positional index, so the override applies to every
	// data row independently of whether the table has a header: header /
	// projrowheader components are simply absent from rowStrips and fall back
	// to the grid-union strip X, which is correct for header rows. This
	// replaces the former all-or-nothing `len(rowStrips) == len(rows)` guard,
	// which silently disabled the override for any table that had a header.
	for ri := range rows {
		if sx0, sx1, ok := matchRowStrip(rowStrips, rows[ri].y0); ok {
			rows[ri].stripX0 = sx0
			rows[ri].stripX1 = sx1
		}
	}

	// Accumulate box text per target cell so multiple boxes in one cell join.
	cellText := make([]string, len(cells))
	cellFilled := make([]bool, len(cells))
	matched := 0

	for bi := range boxes {
		b := boxes[bi]
		if IsCaptionBox(b.Text, b.LayoutType) {
			continue
		}
		boxArea := util.Area(&b)
		if boxArea <= 0 {
			continue
		}
		// 1. Best row: prefer the row the box BEGINS in.
		//
		// Assigning by TSR row places a box that spans two adjacent data rows
		// into the UPPER row where it starts, rather than picking the lower
		// max-overlap row and duplicating or shifting text downward across
		// seam-repeated cells.
		//
		// We therefore prefer the topmost row band whose Y range CONTAINS the
		// box's TOP edge. Top-containment is a stronger, non-spurious signal
		// than the 0.3 area ratio (a box whose top sits inside a band clearly
		// belongs to that row even when its 2D overlap ratio is below 0.3, as
		// happens for a narrow box whose width gives a small area ratio). Only
		// when no band contains the top edge do we fall back to the
		// max-overlap (ov, ov2) rule, so single-row boxes and genuinely
		// lower-row boxes are unchanged.
		topR := -1
		for ri := range rows {
			rb := &rows[ri]
			if b.Top >= rb.y0 && b.Top <= rb.y1 {
				topR = ri
				break
			}
		}
		bestR := -1
		bestOv, bestOv2 := 0.3, 0.0
		for ri := range rows {
			rb := &rows[ri]
			if math.Min(b.Bottom, rb.y1)-math.Max(b.Top, rb.y0) <= 0 {
				continue // no vertical overlap
			}
			strip := pdf.TSRCell{X0: rb.stripX0, Y0: rb.y0, X1: rb.stripX1, Y1: rb.y1}
			inter := util.OverlapInter(&strip, &b)
			ov := inter / boxArea
			if ov < 0.3 {
				continue
			}
			ov2 := 0.0
			if a := util.Area(&strip); a > 0 {
				ov2 = inter / a
			}
			// Fallback: keep the max-overlap (ov, ov2) best.
			if ov > bestOv || (ov == bestOv && ov2 > bestOv2) {
				bestR, bestOv, bestOv2 = ri, ov, ov2
			}
		}
		if topR >= 0 {
			bestR = topR
		}
		if bestR < 0 {
			continue
		}
		// 2. Tightest column within the matched row (no threshold).
		rb := &rows[bestR]
		bestC := -1
		bestDis := 1e9
		for _, ci := range rb.cells {
			c := &cells[ci]
			if math.Min(b.Bottom, c.Y1)-math.Max(b.Top, c.Y0) <= 0 {
				continue
			}
			if dis := tightestColumnDistance(&b, c); dis < bestDis {
				bestDis, bestC = dis, ci
			}
		}
		if bestC < 0 {
			continue
		}
		// 3. Assign, preserving the 0.85 guard for pre-filled cells only.
		target := &cells[bestC]
		if target.Text != "" && !BoxMatchesCell(*target, b, false) {
			continue
		}
		t := strings.TrimSpace(b.Text)
		if t == "" {
			continue
		}
		if cellFilled[bestC] {
			cellText[bestC] += " " + t
		} else {
			cellText[bestC] = t
			cellFilled[bestC] = true
		}
		matched++
	}

	for i := range cells {
		if cellFilled[i] {
			cells[i].Text = cellText[i]
		}
	}
	common.Debug("fillCellTextFromBoxes done", zap.Int("box_cell_matches", matched), zap.Int("cells_filled", matched))
}

// tightestColumnDistance computes the horizontal distance between a box and a
// column cell: the minimum of the left-edge gap, right-edge gap, and half the
// center gap. Smaller means the box sits tighter against the cell.
func tightestColumnDistance(b *pdf.TextBox, c *pdf.TSRCell) float64 {
	dis := math.Min(math.Abs(b.X0-c.X0), math.Abs(b.X1-c.X1))
	if center := math.Abs((b.X0+b.X1)-(c.X0+c.X1)) / 2; center < dis {
		dis = center
	}
	return dis
}

// BoxMatchesCell reports whether a text box's text may be assigned to a
// TSR cell. The threshold is two-stage:
//   - empty cell:            inter/boxArea >= 0.3  — standard cell-fill overlap.
//   - cell already has text: inter/boxArea >= 0.85 — stricter guard for
//     pre-filled cells (e.g. rotated-table per-cell OCR in table_extract.go),
//     preventing a weakly-overlapping detected box from overriding existing
//     OCR text.
//
// FillCellTextFromBoxes uses only the 0.85 branch (cellIsEmpty=false) as the
// guard for PRE-FILLED cells; for empty cells it relies on the row/column
// selection (which already enforces >= 0.3 vertical overlap).
// BoxMatchesCell remains the canonical "does this box match this exact cell"
// primitive and is directly unit-tested.
func BoxMatchesCell(cell pdf.TSRCell, box pdf.TextBox, cellIsEmpty bool) bool {
	inter := util.OverlapInter(&cell, &box)
	boxArea := util.Area(&box)
	if boxArea <= 0 {
		return false
	}
	if cellIsEmpty {
		return inter/boxArea >= 0.3
	}
	return inter/boxArea >= 0.85
}

// matchRowStrip finds the TSR "table row" component whose Y0 matches the grid
// row band y0 within yTol, returning its X range. A header / projrowheader
// component (not collected into rowStrips by the caller) returns ok=false, so
// that row keeps the grid-union strip X — correct for header rows. Matching by
// Y (not positional index) lets the strip-X override apply to every data row
// even when the table also has a header, instead of the former
// all-or-nothing `len(rowStrips) == len(rows)` guard that silently disabled
// the override for any header-bearing table.
func matchRowStrip(rowStrips []pdf.TSRCell, y0 float64) (float64, float64, bool) {
	const yTol = 1e-6
	for _, rs := range rowStrips {
		if math.Abs(rs.Y0-y0) <= yTol {
			return rs.X0, rs.X1, true
		}
	}
	return 0, 0, false
}

// IsCaptionBox checks if a text box is a table/figure caption. Captions should
// not enter table cells. IsCaptionBox stays pattern-only on purpose: its
// callers fill table cells and strip caption rows, and neither may start
// treating a citing sentence as data. CaptionKind distinguishes standalone
// captions from prose.
func IsCaptionBox(text string, layoutType string) bool {
	if strings.Contains(layoutType, "caption") {
		return true
	}
	return captionMarkerPrefix(strings.TrimSpace(text))
}

// reCJKTableCaptionText/reCJKFigureCaptionText require the 图/表 run to be
// followed by >=2 chars from [ 0-9:：], so a body paragraph that merely STARTS
// with 表/图 (表格是一种…, 表現方法…, 图中所示…) is not misclassified as a
// caption that MergeCaptions would swallow into <caption> or drop. Kind is
// split by the run's first character because findNearestParent needs a
// table/figure kind to pick which parent to search first.
var (
	reCJKTableCaptionText  = regexp.MustCompile(`^表[图表]*[ 0-9:：]{2,}`)
	reCJKFigureCaptionText = regexp.MustCompile(`^图[图表]*[ 0-9:：]{2,}`)
)

// reEnglishTableCaptionPrefix/reEnglishFigureCaptionPrefix are start-anchored
// so a paragraph that merely MENTIONS "Table N" mid-sentence is not a caption.
// Start-anchoring alone still misclassifies a body sentence that BEGINS with a
// cross-reference ("Table 1, we present …", "Table 9 reports …"):
// MergeCaptions then moves the sentence into the table's <caption> and deletes
// it as a standalone section. The English table marker therefore also requires
// a caption boundary. The optional letter suffix keeps numbered captions
// ("Table 1a. Results") that pattern-only detection recognizes.
var (
	reEnglishTableCaptionPrefix  = regexp.MustCompile(`(?i)^Table\s+\d+[A-Za-z]?(?:\.\d+)*`)
	reEnglishFigureCaptionPrefix = regexp.MustCompile(`(?i)^(?:Fig\.?\s*|Figure\s+)\d+`)
)

const nextPageQualifier = `on\s+next\s+page`
const fromPreviousPageChinese = "接上页"
const continuationPhrase = `(?:continued(?:\s+` + nextPageQualifier + `)?|cont(?:['’]?d|\.)?|续表|续|` + fromPreviousPageChinese + `)`
const parenthesizedContinuation = `[(（]\s*` + continuationPhrase + `\s*[)）]`

// reCaptionContinuation matches a parenthesized marker after a table number.
var reCaptionContinuation = regexp.MustCompile(`(?i)^` + parenthesizedContinuation)

// rePanelCaption matches a panel label that introduces the panel's title
// ("Table 2 (a) Confusion matrix", "Table 1 (iv) Confusion matrix",
// "Table 1 (12) Results"). Panels are single letters, Roman numerals, short
// numbers, or a letter+number combination.
var rePanelCaption = regexp.MustCompile(`^\(\s*(?:[A-Za-z]|[ivxlcdmIVXLCDM]{2,4}|\d{1,3}|[A-Za-z]\d{1,2})\s*\)`)

// captionBoundary reports whether the text following an English "Table N"
// marker starts a caption rather than continuing the sentence that cited it.
// A caption continues with a separator (": Revenue", ". Data statistics"), a
// title-like word ("Table 2 Performance comparison"), a parenthesised
// continuation or panel label, or nothing; a citation continues with a comma,
// a possessive/quote, or a lowercase word ("Table 1, we present", "Table 9
// reports"); rejecting those keeps citing sentences as body text.
func captionBoundary(rest string) bool {
	rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	switch r {
	case ':', '：', '.', '．', '。', '|', '-', '–', '—', '“', '‘':
		return true
	case '(':
		return reCaptionContinuation.MatchString(rest) || rePanelCaption.MatchString(rest)
	}
	if unicode.IsUpper(r) || unicode.IsDigit(r) {
		return true
	}
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)
}

// captionMarkerPrefix reports whether text starts with a caption marker. It is
// the pattern-only half of caption detection, shared by IsCaptionBox.
func captionMarkerPrefix(t string) bool {
	return reCJKTableCaptionText.MatchString(t) || reCJKFigureCaptionText.MatchString(t) ||
		reEnglishTableCaptionPrefix.MatchString(t) || reEnglishFigureCaptionPrefix.MatchString(t)
}

// tableCaptionText classifies a standalone line as a table caption. The English
// branch requires captionBoundary; the CJK branch is unchanged.
func tableCaptionText(t string) bool {
	if reCJKTableCaptionText.MatchString(t) {
		return true
	}
	loc := reEnglishTableCaptionPrefix.FindStringIndex(t)
	return loc != nil && captionBoundary(t[loc[1]:])
}

// figureCaptionText classifies a standalone line as a figure caption. Figure
// captions keep the historical pattern-only rule: sentence-style captions
// ("Figure 1 shows the architecture") are common and this issue does not cover
// them.
func figureCaptionText(t string) bool {
	return reCJKFigureCaptionText.MatchString(t) || reEnglishFigureCaptionPrefix.MatchString(t)
}

// tableCaptionProse reports whether text starts with an English "Table N"
// marker whose continuation makes it a sentence that CITES the table rather
// than a caption ("Table 1, we present …").
func tableCaptionProse(t string) bool {
	loc := reEnglishTableCaptionPrefix.FindStringIndex(t)
	return loc != nil && !captionBoundary(t[loc[1]:])
}

// CaptionKind returns "table" if the section is a table caption, "figure" if a
// figure caption, or "" if not a caption. Layout-type hints keep precedence;
// text patterns decide unlabeled boxes.
func CaptionKind(s pdf.Section) string {
	lt := s.LayoutType
	t := strings.TrimSpace(s.Text)
	// A citing sentence stays body text even when the layout labelled it a
	// caption: MergeCaptions would otherwise inject the prose into the nearest
	// table's <caption> (#20672) or delete it when no table is near. The label
	// still decides for real captions, including ones without a marker.
	if tableCaptionProse(t) {
		return ""
	}
	// A layout label decides the kind even when the text does not verify, so
	// MergeCaptions still searches the labeled parent kind first. A
	// non-canonical label such as "table_caption" keeps the kind its name
	// declares instead of falling through to the figure default.
	if strings.Contains(lt, "caption") {
		if lt == pdf.DLALabelFigureCaption || strings.Contains(lt, "figure") {
			return pdf.LayoutTypeFigure
		}
		if lt == pdf.DLALabelTableCaption || strings.Contains(lt, "table") || tableCaptionText(t) {
			return pdf.LayoutTypeTable
		}
		return pdf.LayoutTypeFigure
	}
	// DLA may label captions as "text" or other types — check text patterns.
	if tableCaptionText(t) {
		return pdf.LayoutTypeTable
	}
	if figureCaptionText(t) {
		return pdf.LayoutTypeFigure
	}
	return ""
}

// ── blockType: cell content classification ──

// Compiled once at package init.
var blockTypePatterns = []struct {
	re   *regexp.Regexp
	kind string
}{
	// Dt (date) patterns.
	{regexp.MustCompile(`^(20|19)[0-9]{2}[年/-][0-9]{1,2}[月/-][0-9]{1,2}日*$`), "Dt"},
	{regexp.MustCompile(`^(20|19)[0-9]{2}年$`), "Dt"},
	{regexp.MustCompile(`^(20|19)[0-9]{2}[年-][0-9]{1,2}月*$`), "Dt"},
	{regexp.MustCompile(`^[0-9]{1,2}[月-][0-9]{1,2}日*$`), "Dt"},
	{regexp.MustCompile(`^第*[一二三四1-4]季度$`), "Dt"},
	{regexp.MustCompile(`^(20|19)[0-9]{2}年*[一二三四1-4]季度$`), "Dt"},
	{regexp.MustCompile(`^(20|19)[0-9]{2}[ABCDE]$`), "Dt"},
	// Nu (numeric)
	{regexp.MustCompile(`^[0-9.,+%/ -]+$`), "Nu"},
	// Ca (categorical)
	{regexp.MustCompile(`^[0-9A-Z/\._~-]+$`), "Ca"},
	// En (English)
	{regexp.MustCompile(`^[A-Z]*[a-z' -]+$`), "En"},
	// NE (named entity — mixed alphanumeric)
	{regexp.MustCompile(`^[0-9.,+-]+[0-9A-Za-z/$￥%<>（）()' -]+$`), "NE"},
	// Sg (single character)
	{regexp.MustCompile(`^.{1}$`), "Sg"},
}

// BlockType classifies cell text into one of 9+1 types:
// Dt (date), Nu (numeric), Ca (categorical), En (English), NE (named entity),
// Sg (single char), Tx (short text), Lx (long text), Nr (person name), Ot (other).
func BlockType(text string) string {
	t := strings.TrimSpace(text)
	for _, p := range blockTypePatterns {
		if p.re.MatchString(t) {
			return p.kind
		}
	}
	// Token-based classification: >3 tokens, <12 → Tx, >=12 → Lx.
	// Uses simple token counting (whitespace split + individual CJK chars).
	tkn := simpleTokenCount(t)
	if tkn > 3 {
		if tkn < 12 {
			return "Tx"
		}
		return "Lx"
	}
	// Single token with POS tag "nr" → "Nr" (requires tokenizer — not available).
	// Default: "Ot" (other).
	return "Ot"
}

// simpleTokenCount estimates token count: splits on whitespace and counts
// CJK characters individually (each CJK char ≈ one token in Chinese).
func simpleTokenCount(text string) int {
	count := 0
	for _, r := range text {
		if pdf.IsCJK(r) {
			count++
		} else if r == ' ' || r == '\t' {
			// whitespace tokenizes boundaries already counted via words
		}
	}
	// Also count space-separated words.
	words := strings.FieldsSeq(text)
	for w := range words {
		if !containsCJK(w) {
			count++
		}
	}
	return count
}

func containsCJK(s string) bool {
	for _, r := range s {
		if pdf.IsCJK(r) {
			return true
		}
	}
	return false
}

// HeaderSetWithBlockType returns the set of rows that are header rows. Every
// row is scored independently (no early stop) and, per column, counts the cell
// toward the header when it has a geometric H OR (for numeric-dominant tables)
// the cell is non-numeric; a numeric cell in a numeric-dominant table is
// skipped entirely (it neither helps nor hurts).
//
// Geometric (box.H>0) and blockType signals are folded into ONE per-cell pass
// with that predicate, so a row is a header when more than half of its
// non-empty cells (h/cnt > 0.5, where cnt includes skipped numeric cells)
// satisfy it. box.H is set by AnnotateTableBoxes against the header-labeled
// cells (labels ending in "header"), not grid[0].
//
// A third, additive signal promotes a row via the same >0.5 row-majority when
// TSR cell Labels end with "header". A row is a header if ANY signal flags it.
//
// boxes may be nil (e.g. the test-only cell-grouping path); the geometric signal
// is then skipped and only blockType + label are consulted.
func HeaderSetWithBlockType(rows [][]pdf.TSRCell, boxes []pdf.TextBox) map[int]bool {
	// Compute dominant block type across all cells. Track first-seen order so
	// ties break deterministically (first maximum wins).
	typeCounts := make(map[string]int)
	order := []string{}
	seen := make(map[string]bool)
	for _, row := range rows {
		for _, cell := range row {
			if t := strings.TrimSpace(cell.Text); t != "" {
				bt := BlockType(t)
				if !seen[bt] {
					seen[bt] = true
					order = append(order, bt)
				}
				typeCounts[bt]++
			}
		}
	}
	maxType := ""
	maxCount := -1
	for _, t := range order {
		if typeCounts[t] > maxCount {
			maxType, maxCount = t, typeCounts[t]
		}
	}

	// Geometric H per cell, from boxes overlapping the header region (box.H > 0).
	// colHit[row][col] = true when that column's cell has such a box.
	//
	// The boxes' R/C may have been assigned against the PRE-cleanup grid while
	// `rows` here is POST-cleanup (CleanupOrphanColumns/Rows in ConstructTable
	// removes empty rows/columns). So we re-derive (row, column) from geometry
	// instead of trusting the stale R/C, keeping geometric H keyed to the
	// box's actual coordinates.
	colHit := make(map[int]map[int]bool)
	for i := range boxes {
		b := boxes[i]
		if b.H <= 0 {
			continue
		}
		bestRi, bestCi, bestOv := -1, -1, 0.0
		for ri, row := range rows {
			for ci, cell := range row {
				if tsrBoxOverlap(b, cell) {
					continue // no overlap with this cell
				}
				if ov := util.OverlapInter(&b, &cell); ov > bestOv {
					bestOv, bestRi, bestCi = ov, ri, ci
				}
			}
		}
		if bestRi >= 0 {
			// Geometry resolved the cell against the (post-cleanup) rows.
			if colHit[bestRi] == nil {
				colHit[bestRi] = make(map[int]bool)
			}
			colHit[bestRi][bestCi] = true
		} else if b.R >= 0 && b.R < len(rows) && b.C >= 0 && b.C < len(rows[b.R]) {
			// No geometric overlap (e.g. boxes supplied without coordinates):
			// fall back to the box's own R/C when it is in range, so callers
			// that pre-assigned a correct R/C still work.
			if colHit[b.R] == nil {
				colHit[b.R] = make(map[int]bool)
			}
			colHit[b.R][b.C] = true
		}
	}

	hdrs := make(map[int]bool)

	// Signals 1+2 folded: for a numeric-dominant table, a numeric cell is
	// skipped (continue); otherwise the cell counts when it has H OR is
	// non-numeric. For a non-numeric table, the predicate reduces to H alone.
	if maxType == "Nu" {
		for ri, row := range rows {
			cnt, h := 0, 0
			for ci, cell := range row {
				t := strings.TrimSpace(cell.Text)
				if t == "" {
					continue
				}
				cnt++
				bt := BlockType(t)
				if bt == "Nu" {
					continue // numeric cell in a numeric table: ignored
				}
				if colHit[ri][ci] {
					h++
				}
			}
			if cnt > 0 && float64(h)/float64(cnt) > 0.5 {
				hdrs[ri] = true
			}
		}
	} else {
		for ri, row := range rows {
			cnt, h := 0, 0
			for ci, cell := range row {
				if strings.TrimSpace(cell.Text) == "" {
					continue
				}
				cnt++
				if colHit[ri][ci] {
					h++
				}
			}
			if cnt > 0 && float64(h)/float64(cnt) > 0.5 {
				hdrs[ri] = true
			}
		}
	}

	// Signal 3: TSR label "header" with the same >0.5 row-majority.
	for ri, row := range rows {
		cnt, h := 0, 0
		for _, cell := range row {
			t := strings.TrimSpace(cell.Text)
			if t == "" {
				continue
			}
			cnt++
			if isHeaderLabel(cell.Label) {
				h++
			}
		}
		if cnt > 0 && float64(h)/float64(cnt) > 0.5 {
			hdrs[ri] = true
		}
	}

	return hdrs
}
