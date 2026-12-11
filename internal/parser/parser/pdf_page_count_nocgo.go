//go:build !cgo

package parser

import "context"

// pdfiumPageCount reports 0 because PDFium needs cgo; callers fall back to
// the pure-Go reader.
func pdfiumPageCount(context.Context, []byte) int {
	return 0
}
