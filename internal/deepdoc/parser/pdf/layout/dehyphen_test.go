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

package layout

import (
	"strings"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// mkHyphenBox builds a TextBox with the given text on a single line at the given
// top, with an approximate 10pt height.
func mkHyphenBox(text string, top, colID, page int) pdf.TextBox {
	return pdf.TextBox{
		Text:       text,
		Top:        float64(top),
		Bottom:     float64(top) + 10,
		X0:         100,
		X1:         100 + float64(len(text)*5),
		ColID:      colID,
		PageNumber: page,
	}
}

func TestDehyphenateFFFD(t *testing.T) {
	// "pre" + U+FFFD at line end, "cipitation" continues on next line.
	in := []pdf.TextBox{
		mkHyphenBox("pre\ufffd", 100, 1, 1),
		mkHyphenBox("cipitation", 112, 1, 1),
	}
	out := Dehyphenate(in)
	if len(out) != 1 {
		t.Fatalf("expected 1 box, got %d: %+v", len(out), out)
	}
	if out[0].Text != "precipitation" {
		t.Errorf("expected \"precipitation\", got %q", out[0].Text)
	}
}

func TestDehyphenateSoftHyphen(t *testing.T) {
	in := []pdf.TextBox{
		mkHyphenBox("sepa\u00ad", 100, 1, 1),
		mkHyphenBox("ration", 112, 1, 1),
	}
	out := Dehyphenate(in)
	if len(out) != 1 || out[0].Text != "separation" {
		t.Errorf("expected rejoined \"separation\", got %+v", out)
	}
}

func TestDehyphenateASCIIHyphen(t *testing.T) {
	in := []pdf.TextBox{
		mkHyphenBox("re-", 100, 1, 1),
		mkHyphenBox("covery", 112, 1, 1),
	}
	out := Dehyphenate(in)
	if len(out) != 1 || out[0].Text != "recovery" {
		t.Errorf("expected rejoined \"recovery\", got %+v", out)
	}
}

func TestDehyphenateNoMergeUppercaseContinuation(t *testing.T) {
	// Line ends with '-' but the next line starts with a capital → new
	// sentence / dash, not a hyphenated word. Must NOT merge.
	in := []pdf.TextBox{
		mkHyphenBox("word-", 100, 1, 1),
		mkHyphenBox("Word", 112, 1, 1),
	}
	out := Dehyphenate(in)
	if len(out) != 2 {
		t.Fatalf("expected 2 boxes (no merge), got %d: %+v", len(out), out)
	}
	if out[0].Text != "word-" || out[1].Text != "Word" {
		t.Errorf("boxes changed unexpectedly: %q / %q", out[0].Text, out[1].Text)
	}
}

func TestDehyphenateNoMergeDifferentColumn(t *testing.T) {
	in := []pdf.TextBox{
		mkHyphenBox("pre\ufffd", 100, 1, 1),
		mkHyphenBox("cipitation", 112, 2, 1), // different column
	}
	out := Dehyphenate(in)
	if len(out) != 2 {
		t.Errorf("expected 2 boxes (different columns), got %d", len(out))
	}
}

func TestDehyphenateNoMergeSideBySideLines(t *testing.T) {
	// Two page columns can share a ColID; the next box is then a neighbour.
	right := mkHyphenBox("top-5 err.", 112, 1, 1)
	right.X0, right.X1 = 320, 370
	out := Dehyphenate([]pdf.TextBox{mkHyphenBox("(B) projec-", 100, 1, 1), right})
	if len(out) != 2 || out[0].Text != "(B) projec-" {
		t.Errorf("expected 2 boxes (no horizontal overlap), got %+v", out)
	}
}

func TestDehyphenateKeepsFigureAndTableBoxes(t *testing.T) {
	for _, tc := range []struct {
		prev, curr string
		want       int
	}{
		{pdf.LayoutTypeText, pdf.LayoutTypeFigure, 2},
		{pdf.LayoutTypeText, pdf.LayoutTypeTable, 2},
		{pdf.LayoutTypeFigure, pdf.LayoutTypeText, 2},
		{pdf.LayoutTypeTable, pdf.LayoutTypeTable, 1},
		{pdf.LayoutTypeText, "", 1}, // a line the layout model left unlabelled
	} {
		prev, curr := mkHyphenBox("we com-", 100, 1, 1), mkHyphenBox("pare speed", 112, 1, 1)
		prev.LayoutType, curr.LayoutType = tc.prev, tc.curr
		if out := Dehyphenate([]pdf.TextBox{prev, curr}); len(out) != tc.want {
			t.Errorf("%q then %q: got %d boxes, want %d", tc.prev, tc.curr, len(out), tc.want)
		}
	}
}

func TestDehyphenateNoMergeDifferentPage(t *testing.T) {
	in := []pdf.TextBox{
		mkHyphenBox("pre\ufffd", 100, 1, 1),
		mkHyphenBox("cipitation", 112, 1, 2), // different page
	}
	out := Dehyphenate(in)
	if len(out) != 2 {
		t.Errorf("expected 2 boxes (different pages), got %d", len(out))
	}
}

func TestDehyphenateNoMergeNonAdjacentLines(t *testing.T) {
	// Marker present and lowercase continuation, but lines are far apart.
	in := []pdf.TextBox{
		mkHyphenBox("pre\ufffd", 100, 1, 1),
		mkHyphenBox("cipitation", 300, 1, 1), // huge vertical gap
	}
	out := Dehyphenate(in)
	if len(out) != 2 {
		t.Errorf("expected 2 boxes (non-adjacent lines), got %d", len(out))
	}
}

func TestDehyphenateConsecutiveLines(t *testing.T) {
	// The middle line ends one split word and starts the next.
	out := Dehyphenate([]pdf.TextBox{
		mkHyphenBox("the extrac-", 100, 1, 1),
		mkHyphenBox("tion of sepa-", 112, 1, 1),
		mkHyphenBox("ration units", 124, 1, 1),
	})
	if len(out) != 1 || out[0].Text != "the extraction of separation units" {
		t.Errorf("expected one fully rejoined box, got %+v", out)
	}
}

func TestDehyphenateConsecutiveLinesKeepsDistantLine(t *testing.T) {
	// The gap limit scales with the last line, not with the taller joined box.
	out := Dehyphenate([]pdf.TextBox{
		mkHyphenBox("extrac-", 100, 1, 1),
		mkHyphenBox("tion of sepa-", 112, 1, 1),
		mkHyphenBox("ration", 160, 1, 1),
	})
	if len(out) != 2 || out[0].Text != "extraction of sepa-" || out[1].Text != "ration" {
		t.Errorf("expected the distant line to stay separate, got %+v", out)
	}
}

func TestDehyphenateCleanIntraWordGarbage(t *testing.T) {
	// A replacement char embedded between two letters inside one box.
	in := []pdf.TextBox{
		mkHyphenBox("a\ufffdb", 100, 1, 1),
	}
	out := Dehyphenate(in)
	if len(out) != 1 || out[0].Text != "ab" {
		t.Errorf("expected \"ab\", got %q", out[0].Text)
	}
}

func TestDehyphenatePreservesRealHyphen(t *testing.T) {
	// A literal hyphen inside a single word ("lithium-ion") must survive.
	in := []pdf.TextBox{
		mkHyphenBox("lithium-ion", 100, 1, 1),
	}
	out := Dehyphenate(in)
	if len(out) != 1 || out[0].Text != "lithium-ion" {
		t.Errorf("expected \"lithium-ion\" preserved, got %q", out[0].Text)
	}
}

func TestDehyphenateWellKnownPreserved(t *testing.T) {
	// "well-known" has a real in-word hyphen with no following space.
	in := []pdf.TextBox{
		mkHyphenBox("well-known", 100, 1, 1),
	}
	out := Dehyphenate(in)
	if len(out) != 1 || out[0].Text != "well-known" {
		t.Errorf("expected \"well-known\" preserved, got %q", out[0].Text)
	}
}

func TestDehyphenateMidBoxFFFDWithSpace(t *testing.T) {
	// Real-PDF shape: FFFD mid-box followed by the line-break space, then the
	// continuation word (e.g. "devel� inorganic").
	in := []pdf.TextBox{
		mkHyphenBox("devel\ufffd inorganic", 100, 1, 1),
	}
	out := Dehyphenate(in)
	if len(out) != 1 || out[0].Text != "develinorganic" {
		t.Errorf("expected \"develinorganic\", got %q", out[0].Text)
	}
}

func TestDehyphenateLineBreakASCIIHyphenWithSpace(t *testing.T) {
	// "re-" at a line break followed by the line-break space and "covery".
	in := []pdf.TextBox{
		mkHyphenBox("re- covery", 100, 1, 1),
	}
	out := Dehyphenate(in)
	if len(out) != 1 || out[0].Text != "recovery" {
		t.Errorf("expected \"recovery\", got %q", out[0].Text)
	}
}

func TestDehyphenateWholePageAssembly(t *testing.T) {
	// Two independent hyphenated breaks plus an unrelated line.
	in := []pdf.TextBox{
		mkHyphenBox("pre\ufffd", 100, 1, 1),
		mkHyphenBox("cipitation", 112, 1, 1),
		mkHyphenBox("sepa\ufffd", 130, 1, 1),
		mkHyphenBox("ration", 142, 1, 1),
		mkHyphenBox("lithium-ion", 160, 1, 1),
	}
	out := Dehyphenate(in)
	var sb strings.Builder
	for _, b := range out {
		sb.WriteString(b.Text)
		sb.WriteString(" ")
	}
	got := sb.String()
	for _, want := range []string{"precipitation", "separation", "lithium-ion"} {
		if !strings.Contains(got, want) {
			t.Errorf("assembled text %q missing %q", got, want)
		}
	}
	if strings.Contains(got, "\ufffd") {
		t.Errorf("assembled text still contains U+FFFD: %q", got)
	}
}
