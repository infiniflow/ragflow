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

package pdf

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
)

type failedDetect struct{ recordingAnalyzer }

func (*failedDetect) OCRDetect(context.Context, image.Image) ([]pdf.OCRBox, error) {
	return nil, errors.New("detection unavailable")
}

func TestFailedDetectionNotEmptySuccess(t *testing.T) {
	p := NewParser(pdf.DefaultParserConfig())
	eng := &MockEngine{NumPages: 1}
	// A single page with no usable output fails loudly via the document-level
	// "no usable output" guard; adding a healthy page below must still succeed.
	if _, err := p.ParseRawViaPageClient(t.Context(), eng, &failedDetect{}); err == nil {
		t.Fatal("single page with no usable output should report an error")
	}
	eng.NumPages = 2
	eng.Chars = makeMultiPageEngine(1).Chars
	res, err := p.ParseRawViaPageClient(t.Context(), eng, &failedDetect{})
	if err != nil || len(res.Sections) == 0 {
		t.Fatal("lost page with text", err)
	}
}

func TestOversizeWindows(t *testing.T) {
	for _, s := range [][2]int{{30445, 3655}, {3655, 30445}, {11000, 10000}} {
		w, h := s[0], s[1]
		if fitsInference(float64(w), float64(h)) {
			t.Fatal(s)
		}
		tiles, err := pageWindows(w, h)
		if err != nil || len(tiles) > 96 {
			t.Fatal(tiles, err)
		}
		area := 0
		for _, r := range tiles {
			if r.clip.Dx() > 2048 || r.clip.Dy() > 2048 || !r.core.In(r.clip) {
				t.Fatal(r)
			}
			area += r.core.Dx() * r.core.Dy()
		}
		if area != w*h {
			t.Fatal(area)
		}
	}
	if _, err := pageWindows(99999999, 99999999); err == nil {
		t.Fatal("unbounded page")
	}
}

func TestOversizePreview(t *testing.T) {
	eng := wideEngine{MockEngine: &MockEngine{NumPages: 1}}
	out, err := CropLargePage(&eng, []pdf.Position{{PageNumbers: []int{0}, Left: 8500, Right: 8600, Top: 20, Bottom: 60}}, nil)
	if err != nil || out == nil || eng.clip.Min.X < 25000 || eng.clip.Dx() > 310 {
		t.Fatal("preview did not directly crop region", eng.clip)
	}
	pos := pdf.Position{PageNumbers: []int{0}, Left: 8500, Right: 8600, Top: 200, Bottom: 240}
	out, err = CropLargePage(&eng, nil, []util.TextRegion{{Position: pos}})
	if err != nil || out == nil || out.Bounds().Size() != image.Pt(300, 120) || eng.clip.Dy() != 192 {
		t.Fatal("unused search rows leaked into the preview or were not rendered", eng.clip, err)
	}

	// At 2 px/pt the search extends 24 px above, but the next table is only 10 px below.
	pos.Left, pos.Right = 0, 2048
	out, err = CropLargePage(&eng, []pdf.Position{pos}, []util.TextRegion{{Position: pos, MaxBottom: 245}})
	if err != nil || out == nil || out.Bounds().Size() != image.Pt(4096, 80) || eng.clip != image.Rect(0, 376, 4096, 490) {
		t.Fatal("scaled preview exceeded the search or table boundary", eng.clip, err)
	}
}

func TestOversizeTextPixelBudget(t *testing.T) {
	eng := &wideEngine{MockEngine: &MockEngine{NumPages: 1}}
	// A 3984 x 3984 body fits at 3 px/pt until the search rows are added.
	var text []util.TextRegion
	for _, x := range []float64{0, 2000} {
		text = append(text, util.TextRegion{Position: pdf.Position{PageNumbers: []int{0}, Left: x, Right: x + 1328, Top: 496, Bottom: 1824}})
		plan, crops, err := planLargePage(eng, nil, text)
		if err != nil || len(plan) != len(text) {
			t.Fatalf("expected %d renders, got %v, %v", len(text), plan, err)
		}
		pixels := 0
		for i, r := range plan {
			pixels += r.clip.Dx() * r.clip.Dy()
			if r.scale != plan[0].scale || r.scale < 2 || r.clip.Dy() <= crops[i].Body.Dy() {
				t.Errorf("lost resolution or correction rows: %v", r)
			}
		}
		if pixels > 16_000_000 {
			t.Errorf("planned %d pixels", pixels)
		}
	}
}

func TestOversizeTextCanvasBudget(t *testing.T) {
	eng := &wideEngine{MockEngine: &MockEngine{NumPages: 1}}
	// The windows are small individually, but each tall field adds a row
	// as wide as the heading to the stitched canvas.
	text := []util.TextRegion{{Position: pdf.Position{PageNumbers: []int{0}, Left: 96, Right: 1304, Top: 46, Bottom: 74}}}
	for _, x := range []float64{194, 494, 794} {
		text = append(text, util.TextRegion{Position: pdf.Position{PageNumbers: []int{0}, Left: x, Right: x + 32, Top: 296, Bottom: 1604}})
	}
	plan, _, err := planLargePage(eng, nil, text)
	if err != nil || len(plan) != len(text) {
		t.Fatalf("expected four regions, got %v, %v", plan, err)
	}
	height := 6 * (len(plan) - 1)
	for _, r := range plan {
		height += r.clip.Dy()
	}
	if width := plan[0].clip.Dx(); width*height > MaxCropPixels || width < 3000 {
		t.Fatalf("unexpected stitched canvas %dx%d", width, height)
	}
}

func TestCropLargePageMixedAndLimits(t *testing.T) {
	eng := &wideEngine{MockEngine: &MockEngine{NumPages: 2}}
	small := pdf.Position{PageNumbers: []int{1}, Right: 10, Bottom: 10}
	large := pdf.Position{PageNumbers: []int{0}, Right: 10, Bottom: 10}
	if img, err := CropLargePage(eng, []pdf.Position{small}, nil); img != nil || err != nil {
		t.Fatal("normal page skipped the cache", err)
	}
	if img, err := CropLargePage(eng, []pdf.Position{large, small}, nil); err != nil || img == nil || img.Bounds().Dy() < 60 {
		t.Fatal("mixed page crop", img, err)
	}
	for _, tc := range []struct {
		pos    pdf.Position
		reason string
	}{
		{pdf.Position{PageNumbers: make([]int, 33), Right: 10, Bottom: 10}, "32 regions"},
		{pdf.Position{PageNumbers: []int{0}, Right: 1600, Bottom: 1600}, "pixels"},
		{pdf.Position{PageNumbers: []int{1}, Left: 800, Right: 810, Bottom: 10}, "invalid"},
	} {
		if img, err := CropLargePage(eng, []pdf.Position{large, tc.pos}, nil); img != nil || err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("expected %s, got %v", tc.reason, err)
		}
	}
	eng.err = errors.New("render failure")
	if img, err := CropLargePage(eng, []pdf.Position{large}, nil); img != nil || !errors.Is(err, eng.err) {
		t.Fatal(err)
	}
}

type wideEngine struct {
	*MockEngine
	clip image.Rectangle
	err  error
}

func (*wideEngine) PageSize(page int) (float64, float64, error) {
	if page == 1 {
		return 600, 800, nil
	}
	return 10148.39, 2000, nil
}
func (w *wideEngine) RenderRegion(pg int, dpi float64, clip image.Rectangle) (*image.RGBA, error) {
	if w.err != nil {
		return nil, w.err
	}
	w.clip = clip
	return image.NewRGBA(image.Rectangle{Max: clip.Size()}), nil
}

func TestPageRenderFailureKeepsOtherPages(t *testing.T) {
	eng := makeMultiPageEngine(2)
	eng.RenderPageImageFunc = func(pg int, _ float64) (image.Image, error) {
		if pg == 1 {
			return nil, errors.New("damaged page")
		}
		return image.NewRGBA(image.Rect(0, 0, 120, 120)), nil
	}
	delete(eng.Chars, 1)
	p := NewParser(pdf.DefaultParserConfig())
	// A damaged page degrades to a warning while the undamaged page stays
	// parseable and the whole document succeeds.
	result, err := p.ParseRawViaPageClient(t.Context(), eng, &MockDocAnalyzer{Healthy: true})
	if err != nil || result == nil || len(result.Sections) == 0 || len(result.Warnings) == 0 {
		t.Fatal("expected partial output with a render-failure warning", err)
	}
	eng.Chars = nil
	if _, err := p.ParseRawViaPageClient(t.Context(), eng, &MockDocAnalyzer{Healthy: true}); err == nil {
		t.Fatal("failed page without any useful output")
	}
}
