//go:build cgo

package pdfium

import (
	"sync"
	"testing"
)

func TestDocument_OpenRenderAndClose(t *testing.T) {
	if _, err := OpenDocument(nil); err == nil {
		t.Fatal("expected error for nil PDF data")
	}
	if _, err := OpenDocument([]byte("not a pdf")); err == nil {
		t.Fatal("expected error for invalid PDF data")
	}

	var nilDoc *Document
	if _, err := nilDoc.RenderPage(0, 72); err == nil {
		t.Fatal("expected error rendering from nil Document")
	}

	data := makeMultiPagePDF(3)
	doc, err := OpenDocument(data)
	if err != nil {
		t.Fatalf("OpenDocument failed: %v", err)
	}

	// Render all pages sequentially and concurrently across goroutines.
	var wg sync.WaitGroup
	for pg := 0; pg < 3; pg++ {
		pg := pg
		wg.Add(1)
		go func() {
			defer wg.Done()
			img, rerr := doc.RenderPage(pg, 72)
			if rerr != nil {
				t.Errorf("RenderPage(%d) failed: %v", pg, rerr)
				return
			}
			if img == nil || img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
				t.Errorf("RenderPage(%d) returned invalid image: %v", pg, img)
			}
		}()
	}
	wg.Wait()

	if _, err := doc.RenderPage(-1, 72); err == nil {
		t.Error("expected error for negative page index")
	}
	if _, err := doc.RenderPage(99, 72); err == nil {
		t.Error("expected error for out-of-range page index")
	}
	if _, err := doc.RenderPage(0, 0); err == nil {
		t.Error("expected error for non-positive dpi")
	}

	// Close must be idempotent and subsequent renders must fail cleanly.
	doc.Close()
	doc.Close()
	if _, err := doc.RenderPage(0, 72); err == nil {
		t.Fatal("expected error rendering from closed Document")
	}
}
