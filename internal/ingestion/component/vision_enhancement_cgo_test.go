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

package component

import (
	"context"
	"image"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/deepdoc/parser/pdf/util"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

// mockVisionEngine returns a fixed image for any rendered page so the
// on-demand cropper can exercise section cropping without a real PDF.
type mockVisionEngine struct {
	closed      *bool
	pageWidth   float64
	pageHeight  float64
	renderCalls *int
}

func (m mockVisionEngine) ExtractChars(int) ([]deepdoctype.TextChar, error) {
	return nil, nil
}
func (m mockVisionEngine) RenderPage(int, float64) ([]byte, error) { return nil, nil }
func (m mockVisionEngine) RenderPageImage(int, float64) (image.Image, error) {
	if m.renderCalls != nil {
		*m.renderCalls++
	}
	return image.NewRGBA(image.Rect(0, 0, 1000, 1000)), nil
}
func (m mockVisionEngine) PageSize(int) (float64, float64, error) {
	width, height := m.pageWidth, m.pageHeight
	if width == 0 {
		width = 333
	}
	if height == 0 {
		height = 333
	}
	return width, height, nil
}
func (m mockVisionEngine) RawData() []byte                          { return nil }
func (m mockVisionEngine) PageCount() (int, error)                  { return 1, nil }
func (m mockVisionEngine) Outlines() ([]deepdoctype.Outline, error) { return nil, nil }
func (m mockVisionEngine) Close() error {
	if m.closed != nil {
		*m.closed = true
	}
	return nil
}

func cgoPositions() map[string]any {
	// 1-based page 1 region; PositionsFromMatrix shifts to 0-based.
	return map[string]any{
		"_pdf_positions": [][]any{{1, 10.0, 100.0, 10.0, 100.0}},
	}
}

// expiringContext expires on demand instead of on a wall clock, so a test can
// expire an item budget at a chosen point in the sequence. Done closes on that
// expiry or when the parent is done, keeping Done and Err consistent.
type expiringContext struct {
	context.Context
	done    chan struct{}
	once    sync.Once
	expired atomic.Bool
}

func newExpiringContext(parent context.Context) (*expiringContext, func()) {
	ctx := &expiringContext{Context: parent, done: make(chan struct{})}
	stopParent := context.AfterFunc(parent, func() { ctx.close() })
	expire := func() {
		ctx.expired.Store(true)
		ctx.close()
		stopParent()
	}
	return ctx, expire
}

func (c *expiringContext) close() { c.once.Do(func() { close(c.done) }) }

func (c *expiringContext) Done() <-chan struct{} { return c.done }

func (c *expiringContext) Err() error {
	if err := c.Context.Err(); err != nil {
		return err
	}
	if c.expired.Load() {
		return context.DeadlineExceeded
	}
	return nil
}

// TestVisionCropImage_OnDemandFromPositions verifies the core fix: a parsed
// item that carries PDF positions but no inlined image is cropped on demand
// by re-acquiring the source PDF from storage and rendering the region.
func TestVisionCropImage_OnDemandFromPositions(t *testing.T) {
	closed := false
	oldFetcher := visionSourceFetcher
	oldOpener := visionEngineOpener
	defer func() {
		visionSourceFetcher = oldFetcher
		visionEngineOpener = oldOpener
	}()
	visionSourceFetcher = func(ctx context.Context, bucket, path string) ([]byte, error) {
		return []byte("%PDF-fake-engine-bytes"), nil
	}
	visionEngineOpener = func(data []byte) (deepdoctype.PDFEngine, error) {
		return mockVisionEngine{closed: &closed}, nil
	}

	cropper, err := newVisionImageCropper(context.Background(), nil, map[string]any{"bucket": "b", "path": "p"})
	if err != nil {
		t.Fatalf("newVisionImageCropper: %v", err)
	}
	defer cropper.Close()

	img, err := cropper.Crop(context.Background(), cgoPositions())
	if err != nil {
		t.Fatalf("Crop: %v", err)
	}
	if img == nil || img.Raster == nil {
		t.Fatal("Crop returned no raster; expected an on-demand cropped image")
	}
	if img.Raster.Bounds().Empty() {
		t.Fatal("Crop returned an empty raster")
	}
	if closed {
		t.Fatal("engine closed before use completed")
	}
}

func TestVisionCropImage_RejectsOversizedPageBeforeRendering(t *testing.T) {
	renderCalls := 0
	oldFetcher := visionSourceFetcher
	oldOpener := visionEngineOpener
	defer func() {
		visionSourceFetcher = oldFetcher
		visionEngineOpener = oldOpener
	}()
	visionSourceFetcher = func(context.Context, string, string) ([]byte, error) {
		return []byte("%PDF-fake-engine-bytes"), nil
	}
	visionEngineOpener = func([]byte) (deepdoctype.PDFEngine, error) {
		return mockVisionEngine{pageWidth: 5000, pageHeight: 1000, renderCalls: &renderCalls}, nil
	}

	cropper, err := newVisionImageCropper(context.Background(), nil, map[string]any{"bucket": "b", "path": "p"})
	if err != nil {
		t.Fatalf("newVisionImageCropper: %v", err)
	}
	defer cropper.Close()

	img, err := cropper.Crop(context.Background(), cgoPositions())
	if err != nil {
		t.Fatalf("Crop: %v", err)
	}
	if img != nil {
		t.Fatalf("Crop = %#v, want nil for an oversized page", img)
	}
	if renderCalls != 0 {
		t.Fatalf("render calls = %d, want page rejected before raster allocation", renderCalls)
	}
}

func TestVisionCropImage_RejectsAggregatePagePixelsBeforeRendering(t *testing.T) {
	renderCalls := 0
	oldFetcher := visionSourceFetcher
	oldOpener := visionEngineOpener
	defer func() {
		visionSourceFetcher = oldFetcher
		visionEngineOpener = oldOpener
	}()
	visionSourceFetcher = func(context.Context, string, string) ([]byte, error) {
		return []byte("%PDF-fake-engine-bytes"), nil
	}
	visionEngineOpener = func([]byte) (deepdoctype.PDFEngine, error) {
		return mockVisionEngine{pageWidth: 2000, pageHeight: 2000, renderCalls: &renderCalls}, nil
	}

	item := map[string]any{
		"_pdf_positions": [][]any{{[]any{1, 2}, 10.0, 100.0, 10.0, 100.0}},
	}
	cropper, err := newVisionImageCropper(context.Background(), nil, map[string]any{"bucket": "b", "path": "p"})
	if err != nil {
		t.Fatalf("newVisionImageCropper: %v", err)
	}
	defer cropper.Close()

	img, err := cropper.Crop(context.Background(), item)
	if err != nil {
		t.Fatalf("Crop: %v", err)
	}
	if img != nil {
		t.Fatalf("Crop = %#v, want nil when combined page pixels exceed the vision budget", img)
	}
	if renderCalls != 0 {
		t.Fatalf("render calls = %d, want pages rejected before raster allocation", renderCalls)
	}
}

// TestVisionCropImage_PassthroughInline proves that when the item already
// carries an inlined image (docx/markdown, or any pre-inlined source), the
// cropper returns it directly without touching storage.
func TestVisionCropImage_PassthroughInline(t *testing.T) {
	fetchCalled := false
	oldFetcher := visionSourceFetcher
	defer func() { visionSourceFetcher = oldFetcher }()
	visionSourceFetcher = func(ctx context.Context, bucket, path string) ([]byte, error) {
		fetchCalled = true
		return nil, nil
	}

	cropper, err := newVisionImageCropper(context.Background(), nil, map[string]any{})
	if err != nil {
		t.Fatalf("newVisionImageCropper: %v", err)
	}
	defer cropper.Close()

	const inline = "data:image/png;base64,preinlined"
	img, err := cropper.Crop(context.Background(), map[string]any{"image": inline})
	if err != nil {
		t.Fatalf("Crop: %v", err)
	}
	if img == nil || img.VLMData != inline {
		t.Fatalf("Crop = %#v, want VLM payload %q", img, inline)
	}
	if fetchCalled {
		t.Fatal("storage fetch must not be called for an inlined image")
	}
}

// TestVisionCropImage_NoImageNoPositions proves an item with neither an image
// nor positions yields no crop (no spurious storage access, no error).
func TestVisionCropImage_NoImageNoPositions(t *testing.T) {
	fetchCalled := false
	oldFetcher := visionSourceFetcher
	defer func() { visionSourceFetcher = oldFetcher }()
	visionSourceFetcher = func(ctx context.Context, bucket, path string) ([]byte, error) {
		fetchCalled = true
		return nil, nil
	}

	cropper, err := newVisionImageCropper(context.Background(), nil, map[string]any{})
	if err != nil {
		t.Fatalf("newVisionImageCropper: %v", err)
	}
	defer cropper.Close()

	img, err := cropper.Crop(context.Background(), map[string]any{"doc_type_kwd": "image"})
	if err != nil {
		t.Fatalf("Crop: %v", err)
	}
	if img != nil {
		t.Fatalf("Crop = %#v, want nil (no image, no positions)", img)
	}
	if fetchCalled {
		t.Fatal("storage fetch must not be called without positions")
	}
}

// TestVisionCropImage_NonPDFBytesIsNoOp proves the %PDF- guard: if storage
// returns non-PDF bytes (e.g. a docx/markdown mislabeled, or a lookup miss),
// the cropper does not attempt to open an engine and returns no crop.
func TestVisionCropImage_NonPDFBytesIsNoOp(t *testing.T) {
	oldFetcher := visionSourceFetcher
	oldOpener := visionEngineOpener
	defer func() {
		visionSourceFetcher = oldFetcher
		visionEngineOpener = oldOpener
	}()
	visionSourceFetcher = func(ctx context.Context, bucket, path string) ([]byte, error) {
		return []byte("this is not a pdf"), nil
	}
	openerCalled := false
	visionEngineOpener = func(data []byte) (deepdoctype.PDFEngine, error) {
		openerCalled = true
		return mockVisionEngine{}, nil
	}

	cropper, err := newVisionImageCropper(context.Background(), nil, map[string]any{"bucket": "b", "path": "p"})
	if err != nil {
		t.Fatalf("newVisionImageCropper: %v", err)
	}
	defer cropper.Close()

	img, err := cropper.Crop(context.Background(), cgoPositions())
	if err != nil {
		t.Fatalf("Crop: %v", err)
	}
	if img != nil {
		t.Fatalf("Crop = %#v, want nil for non-PDF bytes", img)
	}
	if openerCalled {
		t.Fatal("engine opener must not run on non-PDF bytes")
	}
}

// TestVisionCropImage_EngineClosedAfterUse proves the re-acquired engine is
// released (no native handle leak) once cropping is done.
func TestVisionCropImage_EngineClosedAfterUse(t *testing.T) {
	closed := false
	oldFetcher := visionSourceFetcher
	oldOpener := visionEngineOpener
	defer func() {
		visionSourceFetcher = oldFetcher
		visionEngineOpener = oldOpener
	}()
	visionSourceFetcher = func(ctx context.Context, bucket, path string) ([]byte, error) {
		return []byte("%PDF-fake"), nil
	}
	visionEngineOpener = func(data []byte) (deepdoctype.PDFEngine, error) {
		return mockVisionEngine{closed: &closed}, nil
	}

	cropper, err := newVisionImageCropper(context.Background(), nil, map[string]any{"bucket": "b", "path": "p"})
	if err != nil {
		t.Fatalf("newVisionImageCropper: %v", err)
	}
	if _, err := cropper.Crop(context.Background(), cgoPositions()); err != nil {
		t.Fatalf("Crop: %v", err)
	}
	if err := cropper.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !closed {
		t.Fatal("engine should be closed after use")
	}
}

func TestVisionCropImage_RetriesAfterTransientSourceFailure(t *testing.T) {
	oldFetcher := visionSourceFetcher
	oldOpener := visionEngineOpener
	t.Cleanup(func() {
		visionSourceFetcher = oldFetcher
		visionEngineOpener = oldOpener
	})

	fetchCalls := 0
	visionSourceFetcher = func(context.Context, string, string) ([]byte, error) {
		fetchCalls++
		if fetchCalls == 1 {
			return nil, context.DeadlineExceeded
		}
		return []byte("%PDF-fake-engine-bytes"), nil
	}
	visionEngineOpener = func([]byte) (deepdoctype.PDFEngine, error) {
		return mockVisionEngine{}, nil
	}

	cropper, err := newVisionImageCropper(context.Background(), nil, map[string]any{"bucket": "b", "path": "p"})
	if err != nil {
		t.Fatalf("newVisionImageCropper: %v", err)
	}
	t.Cleanup(func() { _ = cropper.Close() })

	if _, err := cropper.Crop(context.Background(), cgoPositions()); err != nil {
		t.Fatalf("first Crop: %v", err)
	}
	img, err := cropper.Crop(context.Background(), cgoPositions())
	if err != nil {
		t.Fatalf("second Crop: %v", err)
	}
	if img == nil || img.Raster == nil {
		t.Fatal("second Crop returned no raster after the source fetch recovered")
	}
	if fetchCalls != 2 {
		t.Fatalf("source fetch calls = %d, want 2 after transient failure", fetchCalls)
	}
}

func TestVisionCropImage_ReusesSourceAfterItemContextExpires(t *testing.T) {
	oldFetcher := visionSourceFetcher
	oldOpener := visionEngineOpener
	t.Cleanup(func() {
		visionSourceFetcher = oldFetcher
		visionEngineOpener = oldOpener
	})

	// Buffered: the fetcher signals with a non-blocking send, so an unbuffered
	// channel drops the signal whenever this goroutine is not parked on the
	// receive yet, and the test then blocks there forever.
	fetchStarted := make(chan struct{}, 1)
	finishFetch := make(chan struct{})
	fetchCalls := 0
	visionSourceFetcher = func(ctx context.Context, bucket, path string) ([]byte, error) {
		fetchCalls++
		select {
		case fetchStarted <- struct{}{}:
		default:
		}
		select {
		case <-finishFetch:
			return []byte("%PDF-fake-engine-bytes"), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	visionEngineOpener = func([]byte) (deepdoctype.PDFEngine, error) {
		return mockVisionEngine{}, nil
	}

	invocationCtx, cancelInvocation := context.WithCancel(context.Background())
	defer cancelInvocation()
	cropper, err := newVisionImageCropper(invocationCtx, nil, map[string]any{"bucket": "b", "path": "p"})
	if err != nil {
		t.Fatalf("newVisionImageCropper: %v", err)
	}
	t.Cleanup(func() { _ = cropper.Close() })

	// Expire the item context exactly when the shared fetch is in flight. A
	// wall-clock deadline races Crop's entry check on a loaded runner: when the
	// 20ms elapsed first, Crop returned before fetching and the test waited for
	// a fetch that never started.
	firstItemCtx, expireFirstItem := newExpiringContext(invocationCtx)
	firstResult := make(chan struct {
		img *visionImage
		err error
	}, 1)
	go func() {
		img, err := cropper.Crop(firstItemCtx, cgoPositions())
		firstResult <- struct {
			img *visionImage
			err error
		}{img: img, err: err}
	}()
	// Bound the wait: an unbounded receive turns a missing fetch into a
	// package-wide 10m timeout instead of a local failure.
	select {
	case <-fetchStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("source fetch did not start")
	}
	expireFirstItem()
	close(finishFetch)
	first := <-firstResult
	if first.err != nil {
		t.Fatalf("first Crop: %v", first.err)
	}
	if first.img == nil || first.img.Raster == nil {
		t.Fatal("first Crop returned no raster after the shared source fetch completed")
	}

	secondItemCtx, cancelSecondItem := context.WithCancel(invocationCtx)
	defer cancelSecondItem()
	second, err := cropper.Crop(secondItemCtx, cgoPositions())
	if err != nil {
		t.Fatalf("second Crop: %v", err)
	}
	if second == nil || second.Raster == nil {
		t.Fatal("second Crop returned no raster after the shared source fetch completed")
	}
	if fetchCalls != 1 {
		t.Fatalf("source fetch calls = %d, want 1 across item contexts", fetchCalls)
	}
}

func TestVisionCropImage_CanceledParentDoesNotRetrySource(t *testing.T) {
	oldFetcher := visionSourceFetcher
	t.Cleanup(func() { visionSourceFetcher = oldFetcher })

	ctx, cancel := context.WithCancel(context.Background())
	fetchCalls := 0
	visionSourceFetcher = func(context.Context, string, string) ([]byte, error) {
		fetchCalls++
		cancel()
		return nil, context.Canceled
	}

	cropper, err := newVisionImageCropper(ctx, nil, map[string]any{"bucket": "b", "path": "p"})
	if err != nil {
		t.Fatalf("newVisionImageCropper: %v", err)
	}
	t.Cleanup(func() { _ = cropper.Close() })

	if img, err := cropper.Crop(ctx, cgoPositions()); err != nil || img != nil {
		t.Fatalf("first Crop = (%#v, %v), want best-effort no result after cancellation", img, err)
	}
	if _, err := cropper.Crop(ctx, cgoPositions()); err == nil {
		t.Fatal("subsequent Crop with a canceled parent context should return its cancellation")
	}
	if fetchCalls != 1 {
		t.Fatalf("source fetch calls = %d, want one; canceled parent must prevent retries", fetchCalls)
	}
}

type regionVisionEngine struct{ mockVisionEngine }

func (e regionVisionEngine) RenderRegion(_ int, _ float64, clip image.Rectangle) (*image.RGBA, error) {
	return image.NewRGBA(clip.Sub(clip.Min)), nil
}

func TestVisionCropImage_RegionOnOversizedPDF(t *testing.T) {
	calls := 0
	engine := regionVisionEngine{mockVisionEngine{pageWidth: 10148, pageHeight: 1218, renderCalls: &calls}}
	c := &visionPDFCropper{invocationCtx: t.Context(), initialized: true, engine: engine}
	result, err := c.Crop(t.Context(), cgoPositions())
	if err != nil || result == nil || result.Raster == nil || result.Raster.Bounds().Dx() > 300 || calls != 0 {
		t.Fatalf("expected a local PDF crop, calls=%d err=%v", calls, err)
	}
	f := pdfFigureCropper{engine: engine, pages: util.NewPageCache(1)}
	pos, _ := pdfSourcePositions(cgoPositions())
	if b, err := f.crop(t.Context(), nil, pos); err != nil || len(b) == 0 || calls != 0 {
		t.Fatalf("missing figure, calls=%d err=%v", calls, err)
	}
}
