//go:build !cgo

package parser

import "context"

// soMarkPDFiumPageSizes reports nil because PDFium needs cgo; SoMark then
// omits positions for a PDF the pure-Go reader cannot open.
func soMarkPDFiumPageSizes(context.Context, []byte) [][2]float64 {
	return nil
}
