//go:build !cgo

package component

import (
	"context"
	"errors"

	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

type pdfFigureCropper struct{}

func (*pdfFigureCropper) close() {}
func (*pdfFigureCropper) crop(context.Context, []byte, []deepdoctype.Position) ([]byte, error) {
	return nil, errors.New("PDF rendering requires cgo")
}
func pdfSourcePositions(map[string]any) ([]deepdoctype.Position, bool) { return nil, false }
