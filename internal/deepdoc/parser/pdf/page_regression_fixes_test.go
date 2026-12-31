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

	doctype "ragflow/internal/deepdoc/parser/type"
)

// regressionPageParser is a controllable PageParser for regression behavior tests.
type regressionPageParser struct {
	calls     int
	parseFunc func(context.Context, doctype.PageInput) (doctype.PageParseResult, error)
}

func (r *regressionPageParser) ParsePage(ctx context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
	r.calls++
	if r.parseFunc != nil {
		return r.parseFunc(ctx, in)
	}
	return doctype.PageParseResult{PageNumber: in.PageNumber}, nil
}

func oversizedRegressionSetup(ocr, layout func(context.Context, doctype.PageInput) (doctype.PageParseResult, error)) (*wideEngine, *regressionPageParser) {
	eng := &wideEngine{MockEngine: &MockEngine{NumPages: 1, RenderW: 100, RenderH: 100}}
	fp := &regressionPageParser{}
	fp.parseFunc = func(ctx context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
		for _, f := range in.Features {
			if f == doctype.PageFeatureOCR {
				return ocr(ctx, in)
			}
		}
		return layout(ctx, in)
	}
	return eng, fp
}

func TestParsePageFromRenderOCROnlyReturnsBoxes(t *testing.T) {
	analyzer := &MockDocAnalyzer{
		Healthy:  true,
		OCRBoxes: []doctype.OCRBox{{X0: 20, Y0: 20, X1: 280, Y1: 80, X2: 280, Y2: 20, X3: 20, Y3: 80}},
		OCRTexts: []doctype.OCRText{{Text: "SCANNED", Confidence: 0.9}},
	}
	img := image.NewRGBA(image.Rect(0, 0, 300, 300))
	res := NewParser(doctype.DefaultParserConfig()).ParsePageFromRender(
		t.Context(), img, nil, 0, doctype.DlaScale, analyzer,
		[]doctype.PageFeature{doctype.PageFeatureOCR}, nil)
	if len(res.Boxes) == 0 {
		t.Fatal("features=[ocr] produced no boxes; OCR stage output must be written back to res.Boxes")
	}
	if !strings.Contains(res.Boxes[0].Text, "SCANNED") {
		t.Errorf("box text = %q, want OCR text", res.Boxes[0].Text)
	}
}

func TestParsePageFromRenderRejectsUnknownFeatures(t *testing.T) {
	analyzer := &MockDocAnalyzer{Healthy: true}
	res := NewParser(doctype.DefaultParserConfig()).ParsePageFromRender(
		t.Context(), image.NewRGBA(image.Rect(0, 0, 100, 100)), nil, 0, 3,
		analyzer, []doctype.PageFeature{"bogus"}, nil)
	if res.Err == "" {
		t.Fatal("unknown feature was silently ignored; ParsePageFromRender must reuse ValidatePageRequest")
	}
}

func TestParsePageFromRenderUnhealthyAnalyzerFailsLoud(t *testing.T) {
	res := NewParser(doctype.DefaultParserConfig()).ParsePageFromRender(
		t.Context(), image.NewRGBA(image.Rect(0, 0, 100, 100)), nil, 0, 3,
		&MockDocAnalyzer{Healthy: false},
		[]doctype.PageFeature{doctype.PageFeatureOCR, doctype.PageFeatureLayout}, nil)
	if res.Err == "" {
		t.Fatal("unhealthy analyzer returned an empty page with no error; must fail explicitly")
	}
}

func TestParsePageViaParserRenderFailureFallsBackToChars(t *testing.T) {
	eng := &MockEngine{
		NumPages: 1,
		Chars: map[int][]doctype.TextChar{0: {
			{Text: "K", X0: 1, X1: 8, Top: 2, Bottom: 10, PageNumber: 0},
		}},
		RenderPageImageFunc: func(int, float64) (image.Image, error) {
			return nil, errors.New("damaged page render")
		},
	}
	r := NewParser(doctype.DefaultParserConfig()).parsePageViaParser(
		t.Context(), eng, 0, doctype.DlaScale, &regressionPageParser{})
	if r.Err != "" {
		t.Fatalf("render failure must degrade per page, got Err=%q", r.Err)
	}
	if len(r.Boxes) == 0 {
		t.Error("render failure did not fall back to chars-derived boxes")
	}
	if len(r.Warnings) == 0 {
		t.Error("render failure did not record a warning")
	}
}

func TestParsePageViaParserRemoteHTTPErrorNoRetry(t *testing.T) {
	fp := &regressionPageParser{
		parseFunc: func(context.Context, doctype.PageInput) (doctype.PageParseResult, error) {
			return doctype.PageParseResult{}, errors.New("http 500")
		},
	}
	eng := &MockEngine{NumPages: 1, RenderW: 300, RenderH: 300}
	r := NewParser(doctype.DefaultParserConfig()).parsePageViaParser(
		t.Context(), eng, 0, doctype.DlaScale, fp)
	if fp.calls != 1 {
		t.Fatalf("ParsePage called %d times on a transport error; want 1 (no retry)", fp.calls)
	}
	if r.Err != "" {
		t.Fatalf("transport error must degrade to a warning, got Err=%q", r.Err)
	}
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "http 500") {
		t.Errorf("warnings = %v, want the transport error", r.Warnings)
	}
}

func TestParseOversizedViaParserForwardsPerCallWarnings(t *testing.T) {
	eng, fp := oversizedRegressionSetup(
		func(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
			// perr != nil means pr is a zero-value PageParseResult.
			return doctype.PageParseResult{}, errors.New("tile oom")
		},
		func(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
			return doctype.PageParseResult{
				Boxes:    []doctype.TextBox{{Text: "overview"}},
				Warnings: []string{"overview warn"},
			}, nil
		},
	)
	r := NewParser(doctype.DefaultParserConfig()).parseOversizedViaParser(
		t.Context(), eng, 0, doctype.DlaScale, fp, 10148.39, 2000)
	joined := strings.Join(r.Warnings, " | ")
	if !strings.Contains(joined, "tile oom") || !strings.Contains(joined, "overview warn") {
		t.Errorf("warnings = %q, want both tile perr and overview pr.Warnings", joined)
	}
}

func TestParseWithPageClientAllWarningsInError(t *testing.T) {
	fp := &regressionPageParser{
		parseFunc: func(context.Context, doctype.PageInput) (doctype.PageParseResult, error) {
			return doctype.PageParseResult{
				PageHeight: 100, PageWidth: 100,
				Warnings: []string{"warn-A", "warn-B"},
			}, nil
		},
	}
	eng := &MockEngine{NumPages: 1, RenderW: 300, RenderH: 300}
	_, err := NewParser(doctype.DefaultParserConfig()).ParseWithPageClient(t.Context(), eng, fp)
	if err == nil {
		t.Fatal("all-page degradation with no usable output must return an error")
	}
	if !strings.Contains(err.Error(), "warn-A") || !strings.Contains(err.Error(), "warn-B") {
		t.Errorf("error = %q, want all warnings carried", err.Error())
	}
}

func redTestChars() []doctype.TextChar {
	return []doctype.TextChar{
		{Text: "abcdefghijklmnopqrstuvwxyz0123456789", X0: 1, X1: 200, Top: 10, Bottom: 20, PageNumber: 0},
		{Text: "second", X0: 1, X1: 60, Top: 30, Bottom: 50, PageNumber: 0},
	}
}

func assertStatsMatch(t *testing.T, got, want doctype.PageParseResult) {
	t.Helper()
	if got.MedianH != want.MedianH || got.MedianW != want.MedianW ||
		got.IsEnglish != want.IsEnglish || got.IsScanNoise != want.IsScanNoise {
		t.Errorf("stats = (H=%v W=%v en=%v noise=%v), want (H=%v W=%v en=%v noise=%v)",
			got.MedianH, got.MedianW, got.IsEnglish, got.IsScanNoise,
			want.MedianH, want.MedianW, want.IsEnglish, want.IsScanNoise)
	}
}

// T1: a render failure must keep the page's char-derived stats, matching the
// normal ParsePageFromRender path on the same chars.
func TestParsePageViaParserRenderFailureKeepsStats(t *testing.T) {
	chars := redTestChars()
	want := NewParser(doctype.DefaultParserConfig()).ParsePageFromRender(
		t.Context(), nil, chars, 0, doctype.DlaScale, nil, nil, nil)
	eng := &MockEngine{
		NumPages: 1,
		Chars:    map[int][]doctype.TextChar{0: chars},
		RenderPageImageFunc: func(int, float64) (image.Image, error) {
			return nil, errors.New("damaged page render")
		},
	}
	r := NewParser(doctype.DefaultParserConfig()).parsePageViaParser(
		t.Context(), eng, 0, doctype.DlaScale, &regressionPageParser{})
	assertStatsMatch(t, r, want)
	if r.PageNumber != 0 || r.Err != "" || len(r.Warnings) == 0 || len(r.Boxes) == 0 {
		t.Fatalf("render fallback = %+v, want degraded page with boxes and warning", r)
	}
}

// T2: a render failure with no chars must still use the util fallback stats
// (median height 10, width 5) instead of zero values.
func TestParsePageViaParserRenderFailureEmptyCharsStats(t *testing.T) {
	eng := &MockEngine{
		NumPages: 1,
		RenderPageImageFunc: func(int, float64) (image.Image, error) {
			return nil, errors.New("damaged page render")
		},
	}
	r := NewParser(doctype.DefaultParserConfig()).parsePageViaParser(
		t.Context(), eng, 0, doctype.DlaScale, &regressionPageParser{})
	if r.MedianH != 10 || r.MedianW != 5 || r.IsEnglish || len(r.Boxes) != 0 || len(r.Warnings) == 0 {
		t.Fatalf("empty-chars fallback = %+v, want median 10/5, no boxes, one warning", r)
	}
}

// T3: a transport error on the primary page request must degrade with the
// page's stats intact rather than returning the zero-value wire result.
func TestParsePageViaParserTransportErrorKeepsStats(t *testing.T) {
	chars := redTestChars()
	want := NewParser(doctype.DefaultParserConfig()).ParsePageFromRender(
		t.Context(), nil, chars, 0, doctype.DlaScale, nil, nil, nil)
	fp := &regressionPageParser{
		parseFunc: func(context.Context, doctype.PageInput) (doctype.PageParseResult, error) {
			return doctype.PageParseResult{}, errors.New("http 500")
		},
	}
	eng := &MockEngine{NumPages: 1, Chars: map[int][]doctype.TextChar{0: chars}, RenderW: 300, RenderH: 300}
	r := NewParser(doctype.DefaultParserConfig()).parsePageViaParser(
		t.Context(), eng, 0, doctype.DlaScale, fp)
	assertStatsMatch(t, r, want)
	if fp.calls != 1 || r.PageNumber != 0 || r.Err != "" ||
		len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "http 500") {
		t.Fatalf("transport fallback = %+v, calls=%d; want one call, warning, no Err", r, fp.calls)
	}
}

// T4: a transport error during the zoom retry must likewise keep the page's
// stats and the retried result's warnings.
func TestParsePageViaParserRetryTransportErrorKeepsStats(t *testing.T) {
	chars := redTestChars()
	want := NewParser(doctype.DefaultParserConfig()).ParsePageFromRender(
		t.Context(), nil, chars, 0, doctype.DlaScale, nil, nil, nil)
	fp := &regressionPageParser{}
	fp.parseFunc = func(context.Context, doctype.PageInput) (doctype.PageParseResult, error) {
		if fp.calls == 1 {
			return doctype.PageParseResult{PageNumber: 0}, nil // no boxes -> triggers retry
		}
		return doctype.PageParseResult{}, errors.New("retry 503")
	}
	eng := &MockEngine{NumPages: 1, Chars: map[int][]doctype.TextChar{0: chars}, RenderW: 300, RenderH: 300}
	r := NewParser(doctype.DefaultParserConfig()).parsePageViaParser(
		t.Context(), eng, 0, doctype.DlaScale, fp)
	assertStatsMatch(t, r, want)
	if fp.calls != 2 || r.Err != "" || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "retry 503") {
		t.Fatalf("retry fallback = %+v, calls=%d; want stats + retry 503 warning", r, fp.calls)
	}
}

// T5: successful primary and retry renders must derive page size from the
// winning image and zoom, even when the page parser omits dimensions.
func TestParsePageViaParserPageSizeFromWinningRender(t *testing.T) {
	eng := &MockEngine{NumPages: 1, RenderW: 300, RenderH: 400}
	box := []doctype.TextBox{{Text: "x", X0: 1, X1: 20, Top: 1, Bottom: 8}}
	primary := &regressionPageParser{
		parseFunc: func(context.Context, doctype.PageInput) (doctype.PageParseResult, error) {
			return doctype.PageParseResult{PageNumber: 0, Boxes: box}, nil
		},
	}
	r := NewParser(doctype.DefaultParserConfig()).parsePageViaParser(
		t.Context(), eng, 0, doctype.DlaScale, primary)
	if r.PageHeight != 400/doctype.DlaScale || r.PageWidth != 300/doctype.DlaScale {
		t.Errorf("primary size = %v/%v, want %v/%v",
			r.PageHeight, r.PageWidth, 400/doctype.DlaScale, 300/doctype.DlaScale)
	}

	retry := &regressionPageParser{}
	retry.parseFunc = func(context.Context, doctype.PageInput) (doctype.PageParseResult, error) {
		if retry.calls == 1 {
			return doctype.PageParseResult{PageNumber: 0}, nil
		}
		return doctype.PageParseResult{PageNumber: 0, Boxes: box}, nil
	}
	r2 := NewParser(doctype.DefaultParserConfig()).parsePageViaParser(
		t.Context(), eng, 0, doctype.DlaScale, retry)
	const retryZoom = 9.0
	if r2.PageHeight != 400/retryZoom || r2.PageWidth != 300/retryZoom {
		t.Errorf("retry size = %v/%v, want %v/%v",
			r2.PageHeight, r2.PageWidth, 400/retryZoom, 300/retryZoom)
	}
}

// T8 regression guard: OCR-synthesised chars must survive assembly so median
// stats are recomputed from the same chars the page service returned.
func TestParseWithPageClientOCRUsedCharsSurvive(t *testing.T) {
	fp := &regressionPageParser{
		parseFunc: func(context.Context, doctype.PageInput) (doctype.PageParseResult, error) {
			return doctype.PageParseResult{
				PageNumber: 0, PageHeight: 100, PageWidth: 100,
				OCRUsed: true,
				Chars: []doctype.TextChar{
					{Text: "ocr-text", X0: 1, X1: 40, Top: 10, Bottom: 20, PageNumber: 0},
				},
				Boxes: []doctype.TextBox{{Text: "ocr-text", X0: 1, X1: 40, Top: 10, Bottom: 20, PageNumber: 0}},
			}, nil
		},
	}
	eng := &MockEngine{NumPages: 1, RenderW: 300, RenderH: 300}
	res, err := NewParser(doctype.DefaultParserConfig()).ParseWithPageClient(t.Context(), eng, fp)
	if err != nil {
		t.Fatalf("ParseWithPageClient: %v", err)
	}
	if len(res.Sections) == 0 || !strings.Contains(res.Sections[0].Text, "ocr-text") {
		t.Fatalf("OCR text lost in assembly: %+v", res.Sections)
	}
}

// T7a: an oversized page whose tile reports an explicit Err must fold it into
// Warnings and keep usable content from the overview (O6=A two-level contract).
func TestParseWithPageClientOversizedTileErrDegrades(t *testing.T) {
	eng, fp := oversizedRegressionSetup(
		func(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
			return doctype.PageParseResult{PageNumber: in.PageNumber, Err: "tile explicit failure"}, nil
		},
		func(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
			return doctype.PageParseResult{
				PageNumber: in.PageNumber,
				Boxes:      []doctype.TextBox{{Text: "overview-content", X0: 1, X1: 40, Top: 1, Bottom: 8, PageNumber: in.PageNumber}},
			}, nil
		},
	)
	res, err := NewParser(doctype.DefaultParserConfig()).ParseWithPageClient(t.Context(), eng, fp)
	if err != nil {
		t.Fatalf("ParseWithPageClient: %v, want degradation without fatal error", err)
	}
	if res == nil || len(res.Sections) == 0 || !strings.Contains(res.Sections[0].Text, "overview-content") {
		t.Fatalf("usable overview content lost: %+v", res)
	}
	if !strings.Contains(strings.Join(res.Warnings, " | "), "tile explicit failure") {
		t.Errorf("warnings = %v, want tile explicit failure folded in", res.Warnings)
	}
}

// T7b: when every oversized sub-call fails, the document-level no-usable-output
// guard must report an error carrying all folded warnings.
func TestParseWithPageClientOversizedAllFailedReportsWarnings(t *testing.T) {
	eng := &wideEngine{MockEngine: &MockEngine{NumPages: 1, RenderW: 100, RenderH: 100}}
	fp := &regressionPageParser{
		parseFunc: func(_ context.Context, in doctype.PageInput) (doctype.PageParseResult, error) {
			return doctype.PageParseResult{PageNumber: in.PageNumber, Err: "service down"}, nil
		},
	}
	_, err := NewParser(doctype.DefaultParserConfig()).ParseWithPageClient(t.Context(), eng, fp)
	if err == nil {
		t.Fatal("all oversized sub-calls failed with no usable output; want an error")
	}
	if !strings.Contains(err.Error(), "PDF inference failed without usable output") ||
		!strings.Contains(err.Error(), "service down") {
		t.Errorf("error = %q, want no-usable-output error carrying folded warnings", err.Error())
	}
}

type budgetEngine struct{ *MockEngine }

func (*budgetEngine) PageSize(int) (float64, float64, error) { return 70000, 2000, nil }

type nonRegionEngine struct{ *MockEngine }

func (*nonRegionEngine) PageSize(int) (float64, float64, error) { return 12000, 2000, nil }

func TestParseOversizedViaParserWindowBudgetRefusalSkipsOverview(t *testing.T) {
	eng := &budgetEngine{MockEngine: &MockEngine{NumPages: 1, RenderW: 100, RenderH: 100}}
	fp := &regressionPageParser{}
	r := NewParser(doctype.DefaultParserConfig()).parseOversizedViaParser(
		t.Context(), eng, 0, doctype.DlaScale, fp, 70000, 2000)
	if r.Err != "" {
		t.Fatalf("Err = %q, want empty", r.Err)
	}
	if !strings.Contains(strings.Join(r.Warnings, " | "), "exceeds OCR window budget") {
		t.Errorf("warnings = %v, want OCR window budget error", r.Warnings)
	}
	if fp.calls != 0 {
		t.Fatalf("ParsePage called %d times after budget refusal, want 0", fp.calls)
	}
}

func TestParseOversizedViaParserNonRegionRendererSkipsOverview(t *testing.T) {
	eng := &nonRegionEngine{MockEngine: &MockEngine{NumPages: 1, RenderW: 100, RenderH: 100}}
	fp := &regressionPageParser{}
	r := NewParser(doctype.DefaultParserConfig()).parseOversizedViaParser(
		t.Context(), eng, 0, doctype.DlaScale, fp, 12000, 2000)
	if r.Err != "" {
		t.Fatalf("Err = %q, want empty", r.Err)
	}
	if !strings.Contains(strings.Join(r.Warnings, " | "), "no region renderer") {
		t.Errorf("warnings = %v, want no region renderer", r.Warnings)
	}
	if fp.calls != 0 {
		t.Fatalf("ParsePage called %d times without region renderer, want 0", fp.calls)
	}
}
