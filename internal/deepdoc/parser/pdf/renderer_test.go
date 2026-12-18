package pdf

import (
	"errors"
	"image"
	"sync/atomic"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func TestOpenPageRenderer_FallbackAndTypedNilGuard(t *testing.T) {
	if _, err := OpenPageRenderer(nil); !errors.Is(err, ErrNoPDFData) {
		t.Fatalf("OpenPageRenderer(nil) err = %v, want ErrNoPDFData", err)
	}

	var gotPage int
	var gotDPI float64
	eng := &MockEngine{
		RenderPageImageFunc: func(pg int, dpi float64) (image.Image, error) {
			gotPage = pg
			gotDPI = dpi
			return image.NewRGBA(image.Rect(0, 0, 64, 48)), nil
		},
	}

	r, err := OpenPageRenderer(eng)
	if err != nil {
		t.Fatalf("OpenPageRenderer: %v", err)
	}
	defer r.Close()

	img, err := r.RenderPage(3, 144)
	if err != nil {
		t.Fatalf("RenderPage: %v", err)
	}
	if gotPage != 3 || gotDPI != 144 {
		t.Fatalf("forwarded (page=%d, dpi=%v), want (3, 144)", gotPage, gotDPI)
	}
	if img.Bounds().Dx() != 64 || img.Bounds().Dy() != 48 {
		t.Fatalf("bounds = %v, want 64x48", img.Bounds())
	}

	// Guard against typed-nil (*image.RGBA)(nil) returned via image.Image.
	typedNilEng := &MockEngine{
		RenderPageImageFunc: func(int, float64) (image.Image, error) {
			var nilRGBA *image.RGBA
			return nilRGBA, nil
		},
	}
	rNil, err := OpenPageRenderer(typedNilEng)
	if err != nil {
		t.Fatalf("OpenPageRenderer(typedNil): %v", err)
	}
	defer rNil.Close()
	if img, err := rNil.RenderPage(0, 216); img != nil || !errors.Is(err, ErrNoPDFData) {
		t.Fatalf("typed-nil RenderPage = (%v, %v), want (nil, ErrNoPDFData)", img, err)
	}
}

type trackingPageRenderer struct {
	renderCalls atomic.Int32
	closeCalls  atomic.Int32
}

func (r *trackingPageRenderer) RenderPage(_ int, _ float64) (image.Image, error) {
	r.renderCalls.Add(1)
	return image.NewRGBA(image.Rect(0, 0, 90, 120)), nil
}

func (r *trackingPageRenderer) Close() error {
	r.closeCalls.Add(1)
	return nil
}

func TestRunPageWorkers_ReusesSinglePageRendererAndCloses(t *testing.T) {
	origOpen := openPageRendererFn
	t.Cleanup(func() { openPageRendererFn = origOpen })

	var openCalls atomic.Int32
	tracker := &trackingPageRenderer{}
	openPageRendererFn = func(_ pdf.PDFEngine) (PageRenderer, error) {
		openCalls.Add(1)
		return tracker, nil
	}

	const numPages = 5
	chars := make(map[int][]pdf.TextChar, numPages)
	pages := make([]int, numPages)
	for pg := 0; pg < numPages; pg++ {
		pages[pg] = pg
		chars[pg] = []pdf.TextChar{
			{X0: 10, X1: 40, Top: 10, Bottom: 22, Text: "Hello", PageNumber: pg},
		}
	}
	eng := &MockEngine{
		NumPages: numPages,
		Chars:    chars,
	}
	mock := &MockDocAnalyzer{Healthy: false}
	p := NewParser(pdf.DefaultParserConfig())

	results, err := p.runPageWorkers(t.Context(), eng, pages, mock, NewTableBuilderFor(mock))
	if err != nil {
		t.Fatalf("runPageWorkers: %v", err)
	}
	if len(results) != numPages {
		t.Fatalf("results = %d, want %d", len(results), numPages)
	}
	if openCalls.Load() != 1 {
		t.Fatalf("OpenPageRenderer calls = %d, want 1 across %d pages", openCalls.Load(), numPages)
	}
	if tracker.renderCalls.Load() != numPages {
		t.Fatalf("RenderPage calls = %d, want %d", tracker.renderCalls.Load(), numPages)
	}
	if tracker.closeCalls.Load() != 1 {
		t.Fatalf("Close calls = %d, want 1 after runPageWorkers finishes", tracker.closeCalls.Load())
	}
}
