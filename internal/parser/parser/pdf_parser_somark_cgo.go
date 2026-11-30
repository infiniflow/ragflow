//go:build cgo

package parser

import (
	"context"

	"ragflow/internal/deepdoc/parser/pdf/pdfium"
)

// soMarkPDFiumPageSizes measures pages with PDFium for PDFs the pure-Go reader
// cannot open. PDFium reports the CropBox clipped to the MediaBox, with a
// quarter-turn /Rotate applied, which is what soMarkPagePointSizes computes;
// it does not apply /UserUnit. Pages PDFium cannot load stay zero.
func soMarkPDFiumPageSizes(ctx context.Context, data []byte) [][2]float64 {
	_, count, err := pdfium.PageSizes(ctx, data, nil)
	if err != nil || count <= 0 || count > maxSoMarkPageCount {
		return nil
	}
	indexes := make([]int, count)
	for i := range indexes {
		indexes[i] = i
	}
	measured, _ := pdfium.PageSizes(ctx, data, indexes)
	if ctx.Err() != nil || len(measured) == 0 {
		return nil
	}
	sizes := make([][2]float64, count)
	for i, size := range measured {
		sizes[i] = size
	}
	return sizes
}
