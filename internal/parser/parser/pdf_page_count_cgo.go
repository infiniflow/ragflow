//go:build cgo

package parser

import (
	"context"

	"ragflow/internal/deepdoc/parser/pdf/pdfium"
)

// pdfiumPageCount returns the number of pages PDFium reads from the PDF, or 0
// when PDFium cannot open it. PDFium opens every standard security handler,
// AES-256 included, when the user password is empty.
func pdfiumPageCount(ctx context.Context, data []byte) int {
	_, count, err := pdfium.PageSizes(ctx, data, nil)
	if err != nil {
		return 0
	}
	return count
}
