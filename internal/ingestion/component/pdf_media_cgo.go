//go:build cgo

package component

import (
	"context"
	"fmt"
	"image"

	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	"ragflow/internal/deepdoc/parser/pdf/util"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/parser/parser"
)

// One engine per parser invocation. Sequential reading needs only the last
// page between figures. Pages of a multi-page figure remain pinned until cropped.
type pdfFigureCropper struct {
	engine deepdoctype.PDFEngine
	pages  *util.PageCache
}

func (c *pdfFigureCropper) close() {
	if c.engine != nil {
		c.engine.Close()
	}
}

func (c *pdfFigureCropper) crop(ctx context.Context, source []byte, positions []deepdoctype.Position) ([]byte, error) {
	if c.pages == nil {
		c.pages = util.NewPageCache(1)
		var err error
		c.engine, err = deepdocpdf.NewEngine(source)
		if err != nil {
			return nil, fmt.Errorf("PDF figure rendering unavailable: %w", err)
		}
	}
	if c.engine == nil {
		return nil, fmt.Errorf("PDF engine unavailable")
	}
	release, err := parser.AcquireImageMedia(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	pages := pdfCropPages(c.engine, positions)
	if len(pages) == 0 {
		return nil, fmt.Errorf("invalid page or raster limit exceeded")
	}
	render := func(pn int) (image.Image, bool) {
		img, err := deepdocpdf.RenderPageToImage(c.engine, pn)
		return img, err == nil && img != nil
	}
	images := make(map[int]image.Image, len(pages))
	for pn := range pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		img, ok := c.pages.Acquire(render, pn)
		if !ok {
			return nil, fmt.Errorf("could not render page %d", pn+1)
		}
		defer c.pages.Release(pn)
		images[pn] = img
	}
	crop := util.CropMediaSectionRaster(positions, images, deepdoctype.DlaScale)
	if crop == nil {
		return nil, fmt.Errorf("invalid or oversized crop")
	}
	return util.EncodePNG(crop)
}
