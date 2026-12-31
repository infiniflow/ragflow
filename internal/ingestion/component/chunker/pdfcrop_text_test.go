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

//go:build cgo

package chunker

import (
	"image"
	"image/color"
	"image/draw"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/deepdoc/parser/pdf/util"
	pdf "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/ingestion/component/schema"
)

type textCropEngine struct {
	mockCropEngine
	page image.Image
}

func (e textCropEngine) RenderPageImage(int, float64) (image.Image, error) {
	return e.page, nil
}

func textPreviewPage(width, height int, ink ...image.Rectangle) *image.RGBA {
	page := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(page, page.Bounds(), image.White, image.Point{}, draw.Src)
	for _, r := range ink {
		draw.Draw(page, r, image.Black, image.Point{}, draw.Src)
	}
	return page
}

func TestCropImageChunksPreservesCompleteTextLines(t *testing.T) {
	page := textPreviewPage(240, 400, image.Rect(40, 100, 100, 124), image.Rect(40, 200, 100, 224))
	pos := jsonPositions(t, []float64{1, 10, 60, 112.0 / 3, 212.0 / 3})
	for _, tc := range []struct {
		name     string
		ck       schema.ChunkDoc
		wantRows int
	}{
		{"text", schema.ChunkDoc{Text: "two lines", PDFPositions: pos}, 48},
		{"text fallback", schema.ChunkDoc{Text: "two lines", DocType: "text", Positions: pos}, 48},
		{"image", schema.ChunkDoc{Text: "figure", DocType: "image", PDFPositions: pos}, 24},
		{"table", schema.ChunkDoc{Text: "table", DocType: "table", PDFPositions: pos}, 24},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := cropImageChunks(t.Context(), textCropEngine{page: page}, []schema.ChunkDoc{tc.ck})
			if out[0].Text != tc.ck.Text || !reflect.DeepEqual(out[0].PDFPositions, tc.ck.PDFPositions) || !reflect.DeepEqual(out[0].Positions, tc.ck.Positions) {
				t.Fatal("preview correction changed text or source coordinates")
			}
			img, err := util.DecodeBase64PNG(strings.TrimPrefix(out[0].Image, "data:image/png;base64,"))
			if err != nil {
				t.Fatal(err)
			}
			rows := 0
			for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
				// Sample inside the glyphs, allowing for the text preview margin.
				if color.RGBAModel.Convert(img.At(0, y)) == (color.RGBA{255, 255, 255, 255}) &&
					color.RGBAModel.Convert(img.At(40, y)) == (color.RGBA{0, 0, 0, 255}) {
					rows++
				}
			}
			if rows != tc.wantRows {
				t.Fatalf("visible text rows = %d, want %d", rows, tc.wantRows)
			}
		})
	}
}

func TestCropImageChunksKeepsSeparateMediaBoxes(t *testing.T) {
	page := textPreviewPage(240, 400)
	for _, typ := range []string{"image", "table"} {
		t.Run(typ, func(t *testing.T) {
			pos := jsonPositions(t,
				[]float64{1, 10, 60, 112.0 / 3, 162.0 / 3},
				[]float64{1, 10, 60, 162.0 / 3, 212.0 / 3})
			out := cropImageChunks(t.Context(), textCropEngine{page: page}, []schema.ChunkDoc{{Text: typ, DocType: typ, PDFPositions: pos}})
			img, err := util.DecodeBase64PNG(strings.TrimPrefix(out[0].Image, "data:image/png;base64,"))
			if err != nil {
				t.Fatal(err)
			}
			// Media layout (Python cropout): two 50px boxes and two 6px
			// stitch gaps, no context bands. Touching media boxes remain
			// separate; the gap between them stays gray.
			if img.Bounds().Dy() != 112 {
				t.Fatalf("media height = %d, want 112", img.Bounds().Dy())
			}
			if got := color.RGBAModel.Convert(img.At(0, 52)); got != (color.RGBA{245, 245, 245, 255}) {
				t.Fatalf("media box separator = %v, want original gap", got)
			}
		})
	}
}

func previewImage(t *testing.T, doc schema.ChunkDoc) image.Image {
	t.Helper()
	img, err := util.DecodeBase64PNG(strings.TrimPrefix(doc.Image, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func previewMarks(img image.Image) map[color.RGBA]image.Rectangle {
	marks := make(map[color.RGBA]image.Rectangle)
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
			if c != (color.RGBA{255, 255, 255, 255}) {
				marks[c] = marks[c].Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return marks
}

func TestTextPreviewPreservesPageLayout(t *testing.T) {
	page := textPreviewPage(600, 600)
	title, rule, signature, name := color.RGBA{0, 60, 0, 255}, color.RGBA{0, 128, 0, 255}, color.RGBA{0, 0, 0, 255}, color.RGBA{0, 0, 100, 255}
	// The rule and signature have no text boxes.
	want := map[color.RGBA]image.Rectangle{
		title: image.Rect(90, 150, 510, 180), rule: image.Rect(63, 195, 537, 197),
		signature: image.Rect(150, 266, 206, 320), name: image.Rect(420, 300, 480, 330),
	}
	for c, r := range want {
		draw.Draw(page, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	text := schema.ChunkDoc{Text: "标题 签发 核稿 人名", PDFPositions: jsonPositions(t,
		[]float64{1, 30, 170, 50, 60}, []float64{1, 25, 45, 90, 100},
		[]float64{1, 100, 135, 100, 110}, []float64{1, 140, 160, 100, 110})}
	for _, tc := range []struct {
		name     string
		neighbor []float64
	}{
		{"standalone", nil},
		{"table below", []float64{1, 20, 180, 112, 160}},
		{"distant footer", []float64{1, 5, 195, 180, 190}},
		{"distant right", []float64{1, 195, 200, 50, 60}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chunks := []schema.ChunkDoc{text}
			if n := tc.neighbor; n != nil {
				chunks = append(chunks, schema.ChunkDoc{DocType: "table", ImgID: "cached", Positions: jsonPositions(t, n)})
				rect := image.Rect(int(n[1]*3), int(n[3]*3), int(n[2]*3), int(n[4]*3))
				draw.Draw(page, rect, image.NewUniform(color.RGBA{255, 0, 0, 255}), image.Point{}, draw.Src)
				defer draw.Draw(page, rect, image.White, image.Point{}, draw.Src)
			}
			out := cropImageChunks(t.Context(), textCropEngine{page: page}, chunks)
			img := previewImage(t, out[0])
			got := previewMarks(img)
			if len(got) != len(want) || img.Bounds().Dy() > 216 {
				t.Fatalf("unexpected layout %v, marks %v", img.Bounds(), got)
			}
			origin := want[title].Min.Sub(got[title].Min)
			for c, r := range want {
				if got[c].Add(origin) != r {
					t.Errorf("mark %v moved or clipped: got %v, want %v", c, got[c].Add(origin), r)
				}
			}
		})
	}
}

func TestTextPreviewPositionFields(t *testing.T) {
	ck := schema.ChunkDoc{
		PDFPositions: []byte("[[[1],10,60,20,30],[1,10,60,40,50]]"),
		Positions:    []byte("[1,10,60,20,30,1,10,60,40,50,1,10,60,60,70]"),
	}
	positions, pages := indexPreviewPositions([]schema.ChunkDoc{ck})
	if len(positions[0]) != 3 || len(pages[0]) != 3 {
		t.Fatalf("expected three distinct boxes in both indexes, got %v and %v", positions, pages)
	}
	for i, p := range positions[0] {
		if p.Top != float64(20+20*i) || p.Bottom != p.Top+10 {
			t.Fatalf("box %d = %v", i, p)
		}
	}
}

func TestTextPreviewGapLimit(t *testing.T) {
	for _, tc := range []struct {
		gap  float64
		want int
	}{{71.9, 1}, {72, 1}, {72.1, 2}} {
		ck := schema.ChunkDoc{Positions: jsonPositions(t, []float64{1, 10, 60, 10, 20}, []float64{1, 10, 60, 20 + tc.gap, 30 + tc.gap})}
		positions, pages := indexPreviewPositions([]schema.ChunkDoc{ck})
		if n := len(textPreviewRegions(positions[0], pages, 0)); n != tc.want {
			t.Errorf("gap %gpt produced %d regions, want %d", tc.gap, n, tc.want)
		}
	}
}

func TestTextPreviewFieldsAboveWideRow(t *testing.T) {
	for _, tc := range []struct {
		name    string
		left    float64
		blocked bool
		want    int
	}{
		{"covers left field", 25, false, 1},
		{"overlaps left field", 40, false, 1},
		{"table below left field", 40, true, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chunks := []schema.ChunkDoc{{Text: "form", Positions: jsonPositions(t,
				[]float64{1, 25, 60, 50, 60}, []float64{1, 100, 160, 50, 60}, []float64{1, tc.left, 170, 70, 80})}}
			if tc.blocked {
				chunks = append(chunks, schema.ChunkDoc{DocType: "table", Positions: jsonPositions(t, []float64{1, 25, 35, 62, 68})})
			}
			pos, pages := indexPreviewPositions(chunks)
			regions := textPreviewRegions(pos[0], pages, 0)
			if len(regions) != tc.want {
				t.Fatalf("got %v, want %d regions", regions, tc.want)
			}
			// A marker in the shared area must appear exactly once in the PNG.
			marker := image.Rect(120, 156, 132, 174)
			page := textPreviewPage(600, 300, marker)
			out := cropImageChunks(t.Context(), textCropEngine{page: page}, chunks)
			if got := previewMarks(previewImage(t, out[0]))[color.RGBA{A: 255}]; got.Size() != marker.Size() {
				t.Errorf("left field repeated or clipped: %v", got)
			}
		})
	}
}

func TestTextPreviewCloseFieldsAppearOnce(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		page := textPreviewPage(600, 300, image.Rect(75, 120, 180, 144))
		rows := [][]float64{{1, 25, 60, 40, 48}, {1, 100, 160, 50, 60}, {1, 25, 170, 70, 80}}
		chunks := []schema.ChunkDoc{{Text: "form"}}
		if blocked {
			// A table beside the first field forces the wide row to stay separate.
			rows = [][]float64{rows[0], {1, 25, 170, 50, 60}}
			chunks = append(chunks, schema.ChunkDoc{DocType: "table", ImgID: "cached", Positions: jsonPositions(t, []float64{1, 75, 90, 40, 48})})
			draw.Draw(page, image.Rect(225, 120, 270, 144), image.Black, image.Point{}, draw.Src)
		}
		chunks[0].Positions = jsonPositions(t, rows...)
		blue := color.RGBA{B: 255, A: 255}
		draw.Draw(page, image.Rect(int(rows[1][1]*3), 150, 480, 180), image.NewUniform(blue), image.Point{}, draw.Src)
		out := cropImageChunks(t.Context(), textCropEngine{page: page}, chunks)
		marks := previewMarks(previewImage(t, out[0]))
		if marks[color.RGBA{A: 255}].Size() != image.Pt(105, 24) || marks[blue].Dy() != 30 {
			t.Errorf("blocked=%v: fields repeated or clipped: %v", blocked, marks)
		}
	}
}

func TestTextPreviewBlockedOverlap(t *testing.T) {
	page := textPreviewPage(300, 300, image.Rect(151, 36, 152, 45))
	// Both boxes own the center. Each also has a narrow strip on its own
	// side of the overlap, so splitting across a row would lose pixels.
	markers := map[color.RGBA]image.Rectangle{
		{R: 255, A: 255}: image.Rect(60, 66, 90, 84),
		{G: 255, A: 255}: image.Rect(30, 78, 33, 87),
		{B: 255, A: 255}: image.Rect(150, 63, 153, 72),
	}
	for c, r := range markers {
		draw.Draw(page, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	chunks := []schema.ChunkDoc{
		{Text: "fields", Positions: jsonPositions(t, []float64{1, 10, 50, 10, 30}, []float64{1, 11, 51, 20, 40})},
		{Text: "neighbor", Positions: jsonPositions(t, []float64{1, 50.5, 50.8, 12, 15})},
	}
	for _, engine := range []pdf.PDFEngine{textCropEngine{page: page}, sparsePreviewEngine{page: page}} {
		out := cropImageChunks(t.Context(), engine, chunks)
		got := previewMarks(previewImage(t, out[0]))
		if len(got) != len(markers) {
			t.Errorf("%T unexpected marks: %v", engine, got)
		}
		for c, r := range markers {
			if got[c].Size() != r.Size() {
				t.Errorf("%T mark %v has size %v, want %v", engine, c, got[c].Size(), r.Size())
			}
		}
	}
}

func TestTextPreviewOverlapKeepsDetachedFieldSeparate(t *testing.T) {
	// The top-right field is inside the bounding rectangle of the other
	// two fields, but touches neither of their visible parts.
	chunks := []schema.ChunkDoc{
		{Text: "fields", Positions: jsonPositions(t,
			[]float64{1, 85, 95, 12, 14}, []float64{1, 10, 50, 18, 35}, []float64{1, 11, 91, 25, 45})},
		{Text: "neighbor", Positions: jsonPositions(t, []float64{1, 50.5, 51, 20, 21})},
	}
	pos, pages := indexPreviewPositions(chunks)
	regions := textPreviewRegions(pos[0], pages, 0)
	if len(regions) != 2 || len(regions[1].Parts) != 2 {
		t.Fatalf("expected one separate field and two overlapping fields, got %v", regions)
	}
}

func TestTextPreviewNeighborOrder(t *testing.T) {
	body := schema.ChunkDoc{Text: "body", Positions: jsonPositions(t, []float64{1, 50, 100, 50, 60})}
	side := schema.ChunkDoc{Text: "side", Positions: jsonPositions(t, []float64{1, 103, 130, 50, 60})}
	tables := schema.ChunkDoc{DocType: "table", Positions: jsonPositions(t, []float64{1, 101, 108, 35, 49}, []float64{1, 101, 108, 61, 70})}
	page := textPreviewPage(450, 300, image.Rect(180, 132, 240, 198))
	for _, chunks := range [][]schema.ChunkDoc{{body, tables, side}, {body, side, tables}} {
		out := cropImageChunks(t.Context(), textCropEngine{page: page}, chunks)
		if h := previewMarks(previewImage(t, out[0]))[color.RGBA{A: 255}].Dy(); h != 66 {
			t.Errorf("first neighbor %q: kept %d of 66 rows", chunks[1].DocType, h)
		}
	}
}

func TestTextPreviewIncludesOnlyOwnedFigures(t *testing.T) {
	page := textPreviewPage(300, 600)
	colors := []color.RGBA{{1, 0, 0, 255}, {2, 0, 0, 255}, {3, 0, 0, 255}, {4, 0, 0, 255}, {5, 0, 0, 255}}
	var figures []schema.ChunkFigure
	for i, c := range colors {
		top := 20 + 30*i
		draw.Draw(page, image.Rect(60, 3*top, 210, 3*top+30), image.NewUniform(c), image.Point{}, draw.Src)
		if i%2 == 0 {
			figures = append(figures, schema.ChunkFigure{Index: i + 1, Offset: i / 2, Leading: i == 0, Source: &schema.ChunkDoc{
				DocType: "image", Positions: jsonPositions(t, []float64{1, 20, 70, float64(top), float64(top + 10)}),
			}})
		}
	}
	text := schema.ChunkDoc{Text: "甲乙", PDFPositions: jsonPositions(t, []float64{1, 20, 70, 50, 60}, []float64{1, 20, 70, 110, 120})}
	for _, typ := range []string{"image", "table", "text"} {
		t.Run(typ, func(t *testing.T) {
			middle := *figures[1].Source
			middle.DocType, middle.ImgID = typ, "cached"
			out := cropImageChunks(t.Context(), textCropEngine{page: page}, []schema.ChunkDoc{text, middle})
			img := previewImage(t, out[0])
			marks := previewMarks(img)
			if len(marks) != 2 || marks[colors[1]].Dy() != 30 || marks[colors[3]].Dy() != 30 || img.Bounds().Dy() >= 180 {
				t.Fatalf("independent %s wasn't skipped: bounds %v, marks %v", typ, img.Bounds(), marks)
			}
		})
	}
	text.Figures = append(figures, schema.ChunkFigure{Index: 6, Offset: 2, Source: &schema.ChunkDoc{DocType: "image"}})
	for _, pos := range [][]byte{nil, jsonPositions(t, []float64{0, 20, 70, 50, 60})} {
		if needsCrop(schema.ChunkDoc{Text: "no usable text coordinates", Positions: pos, Figures: text.Figures}) {
			t.Fatalf("figure coordinates alone must not trigger a PDF read with text positions %s", pos)
		}
	}
	text.Mom = "existing parent"
	t.Run("references", func(t *testing.T) {
		out := cropImageChunks(t.Context(), textCropEngine{page: page}, []schema.ChunkDoc{text})
		marks := previewMarks(previewImage(t, out[0]))
		for i, c := range colors {
			if marks[c].Dy() != 30 || marks[c].Min.Y-marks[colors[0]].Min.Y != 90*i {
				t.Fatalf("lost or repeated reference: %v", marks)
			}
		}
		if !reflect.DeepEqual(out[0].Figures, text.Figures) {
			t.Fatal("crop changed upload references")
		}
	})
}

func TestTextPreviewStopsAtTouchingTable(t *testing.T) {
	page := textPreviewPage(300, 300, image.Rect(60, 120, 210, 180))
	draw.Draw(page, image.Rect(60, 105, 210, 120), image.NewUniform(color.RGBA{255, 0, 0, 255}), image.Point{}, draw.Src)
	draw.Draw(page, image.Rect(60, 180, 210, 195), image.NewUniform(color.RGBA{255, 0, 0, 255}), image.Point{}, draw.Src)
	// A layout box may extend a point beyond the table's visible border.
	for _, top := range []float64{60, 59} {
		chunks := []schema.ChunkDoc{
			{Text: "heading", Positions: jsonPositions(t, []float64{1, 20, 70, 40, 60})},
			{DocType: "table", ImgID: "table", Positions: jsonPositions(t, []float64{1, 20, 70, 35, 40}, []float64{1, 20, 70, top, 65})},
		}
		for _, engine := range []pdf.PDFEngine{textCropEngine{page: page}, sparsePreviewEngine{page: page}} {
			out := cropImageChunks(t.Context(), engine, chunks)
			marks := previewMarks(previewImage(t, out[0]))
			if len(marks) != 1 || marks[color.RGBA{A: 255}].Dy() != 60 {
				t.Fatalf("%T glyph expansion crossed table at %v: %v", engine, top, marks)
			}
		}
	}
}

func TestTextPreviewSplitsPageSpan(t *testing.T) {
	page := textPreviewPage(300, 300)
	first, second := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	draw.Draw(page, image.Rect(30, 240, 120, 300), image.NewUniform(first), image.Point{}, draw.Src)
	draw.Draw(page, image.Rect(30, 0, 120, 90), image.NewUniform(second), image.Point{}, draw.Src)
	chunk := schema.ChunkDoc{Text: "page break", PDFPositions: []byte("[[[1,2],10,40,80,30]]")}
	out := cropImageChunks(t.Context(), textCropEngine{page: page}, []schema.ChunkDoc{chunk})
	img := previewImage(t, out[0])
	marks := previewMarks(img)
	if len(marks) != 2 || marks[first].Dy() != 60 || marks[second].Dy() != 90 || marks[second].Min.Y-marks[first].Max.Y != 6 {
		t.Fatalf("incorrect page split: %v", marks)
	}
}

func TestTextPreviewKeepsLinesAcrossSiblingCuts(t *testing.T) {
	page := textPreviewPage(300, 300, image.Rect(60, 120, 210, 180))
	// A proportional split at 50pt crosses the middle of a 20pt line.
	parts := childSplit{parts: []childPart{{"甲", 0, 3}, {"乙", 3, 6}}}
	for _, tc := range []struct {
		name   string
		engine pdf.PDFEngine
		pn     float64
	}{
		{"normal", textCropEngine{page: page}, 1},
		{"oversized", sparsePreviewEngine{page: page}, 1},
		{"mixed", sparsePreviewEngine{page: page}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := schema.ChunkDoc{Text: "甲乙", PDFPositions: jsonPositions(t, []float64{tc.pn, 20, 70, 40, 60})}
			siblings := parts.appendTo(nil, parent, nil)
			if tc.pn == 2 {
				// The first child also spans the oversized page, forcing local rendering for both pages.
				siblings[0].Positions = jsonPositions(t, []float64{1, 20, 70, 200, 210})
			}
			for i, ck := range cropImageChunks(t.Context(), tc.engine, siblings) {
				marks := previewMarks(previewImage(t, ck))
				if h := marks[color.RGBA{A: 255}].Dy(); h != 60 {
					t.Errorf("child %d has %d of 60 rows", i, h)
				}
			}
		})
	}
}

func TestTextPreviewKeepsSeparateRegions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		second  []float64
		foreign image.Rectangle
		table   [][]float64
	}{
		{"large vertical gap", []float64{1, 10, 70, 700, 710}, image.Rect(40, 900, 80, 930), nil},
		{"disjoint sides", []float64{1, 80, 100, 30, 40}, image.Rect(225, 90, 230, 120), nil},
		{"touching padded edges", []float64{1, 10, 72, 43, 53}, image.Rect(210, 90, 216, 120), [][]float64{{1, 70, 72, 30, 40}, {1, 72, 74, 43, 53}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := textPreviewPage(360, 2200, tc.foreign)
			first, second := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
			marker := image.Rect(0, 0, 12, 18)
			draw.Draw(page, marker.Add(image.Pt(36, 96)), image.NewUniform(first), image.Point{}, draw.Src)
			draw.Draw(page, marker.Add(image.Pt(int(tc.second[1]*3)+6, int(tc.second[3]*3)+6)), image.NewUniform(second), image.Point{}, draw.Src)
			chunks := []schema.ChunkDoc{{Text: "body", PDFPositions: jsonPositions(t, []float64{1, 10, 70, 30, 40}, tc.second)}}
			if tc.table != nil {
				chunks = append(chunks, schema.ChunkDoc{DocType: "table", ImgID: "cached", PDFPositions: jsonPositions(t, tc.table...)})
			}
			out := cropImageChunks(t.Context(), textCropEngine{page: page}, chunks)
			img := previewImage(t, out[0])
			marks := previewMarks(img)
			if len(marks) != 2 || marks[first].Size() != marker.Size() || marks[second].Size() != marker.Size() ||
				marks[first].Max.Y >= marks[second].Min.Y || img.Bounds().Dy() > 120 {
				t.Fatalf("expected only the two complete markers in order: %v %v", img.Bounds(), marks)
			}
		})
	}
}

type sparsePreviewEngine struct {
	mockCropEngine
	page image.Image
}

func (e sparsePreviewEngine) PageSize(pn int) (float64, float64, error) {
	if pn == 1 {
		return 100, 100, nil
	}
	return 5000, 5000, nil
}
func (e sparsePreviewEngine) RenderPageImage(int, float64) (image.Image, error) { return e.page, nil }
func (e sparsePreviewEngine) RenderRegion(_ int, _ float64, clip image.Rectangle) (*image.RGBA, error) {
	img := image.NewRGBA(image.Rectangle{Max: clip.Size()})
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	if e.page != nil {
		draw.Draw(img, img.Bounds(), e.page, clip.Min, draw.Src)
	}
	return img, nil
}

func TestTextPreviewKeepsUnresolvedCutsOnLargePage(t *testing.T) {
	// Solid ink extends beyond both edges of the local render.
	ck := schema.ChunkDoc{Text: "solid", Positions: jsonPositions(t, []float64{1, 20, 70, 40, 60})}
	out := cropImageChunks(t.Context(), sparsePreviewEngine{page: image.Black}, []schema.ChunkDoc{ck})
	if h := previewImage(t, out[0]).Bounds().Dy(); h != (20+2*4)*3 {
		t.Fatalf("search rows leaked into an unresolved crop: got %d rows, want 84", h)
	}
}

func TestTextPreviewSparseLargePage(t *testing.T) {
	pos := jsonPositions(t, []float64{1, 50, 100, 50, 70}, []float64{1, 4800, 4850, 4830, 4850})
	out := cropImageChunks(t.Context(), sparsePreviewEngine{}, []schema.ChunkDoc{{Text: "two labels", PDFPositions: pos}})
	if img := previewImage(t, out[0]); img.Bounds().Dy() < 120 || img.Bounds().Dy() > 200 {
		t.Fatalf("expected two small crops, got %v", img.Bounds())
	}
}

// The chunker owns merging. Rasterization must see each source row once.
func TestTextPreviewKeepsContinuousRows(t *testing.T) {
	page := image.NewRGBA(image.Rect(0, 0, 300, 300))
	for y := 0; y < 300; y++ {
		draw.Draw(page, image.Rect(0, y, 300, y+1), image.NewUniform(color.RGBA{R: uint8(y), A: 255}), image.Point{}, draw.Src)
	}
	for _, tc := range []struct {
		name            string
		end, top, drift float64
	}{
		{"touching", 45, 45, 0}, {"overlap", 60, 40, 0}, {"cut inside line", 47, 51, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos := jsonPositions(t, []float64{1, 10, 90, 0, tc.end}, []float64{1, 10 + tc.drift, 90 + tc.drift, tc.top, 100})
			out := cropImageChunks(t.Context(), textCropEngine{page: page}, []schema.ChunkDoc{{Text: "body", PDFPositions: pos}})
			got := previewImage(t, out[0])
			if got.Bounds().Dy() != 300 {
				t.Fatalf("height = %d, want 300", got.Bounds().Dy())
			}
			for y := 0; y < 300; y++ {
				if got.At(40, y) != page.At(40, y) {
					t.Fatalf("row %d repeated or skipped", y)
				}
			}
		})
	}
}
