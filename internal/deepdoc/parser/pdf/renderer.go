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
	"image"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"reflect"
)

// PageRenderer renders pages for a single PDF document, reusing any native
// document handle across pages until Close is called.
type PageRenderer interface {
	RenderPage(pageNum int, dpi float64) (image.Image, error)
	Close() error
}

// renderFn is the active page-rendering function.  It defaults to
// fallbackRender (pure Go, engine-provided RenderPageImage).  When
// pdfium is available (*_cgo build), renderer_pdfium.go replaces it
// with pdfiumRender via its init().
var renderFn = fallbackRender

// openPageRendererFn opens a document-scoped PageRenderer. When pdfium is
// available (cgo build), renderer_pdfium.go replaces it with
// openPDFiumPageRenderer via its init().
var openPageRendererFn = openFallbackPageRenderer

// RenderPageToImage renders a page at 216 DPI for downstream DLA/TSR/OCR.
func RenderPageToImage(engine pdf.PDFEngine, pageNum int) (image.Image, error) {
	return renderFn(engine, pageNum)
}

// OpenPageRenderer opens a reusable PageRenderer for engine. Callers must call
// Close when done rendering pages for the document.
func OpenPageRenderer(engine pdf.PDFEngine) (PageRenderer, error) {
	return openPageRendererFn(engine)
}

type fallbackPageRenderer struct {
	engine pdf.PDFEngine
}

func openFallbackPageRenderer(engine pdf.PDFEngine) (PageRenderer, error) {
	if engine == nil {
		return nil, ErrNoPDFData
	}
	return &fallbackPageRenderer{engine: engine}, nil
}

func (r *fallbackPageRenderer) RenderPage(pageNum int, dpi float64) (image.Image, error) {
	return fallbackRenderAtDPI(r.engine, pageNum, dpi)
}

func (r *fallbackPageRenderer) Close() error { return nil }

// fallbackRender uses the engine's own RenderPageImage (no C dependency).
func fallbackRender(engine pdf.PDFEngine, pageNum int) (image.Image, error) {
	return fallbackRenderAtDPI(engine, pageNum, pdf.DlaDPI)
}

func fallbackRenderAtDPI(engine pdf.PDFEngine, pageNum int, dpi float64) (image.Image, error) {
	if engine == nil {
		return nil, ErrNoPDFData
	}
	img, err := engine.RenderPageImage(pageNum, dpi)
	if err != nil {
		return nil, err
	}
	// Guard against typed-nil (e.g. (*image.RGBA)(nil) returned as non-nil
	// interface).  The plain img==nil check misses that case.
	if img == nil {
		return nil, ErrNoPDFData
	}
	if rv := reflect.ValueOf(img); rv.Kind() == reflect.Ptr && rv.IsNil() {
		return nil, ErrNoPDFData
	}
	return img, nil
}

// ErrNoPDFData is returned when the engine has no raw PDF bytes to render.
var ErrNoPDFData = &pdfError{"engine has no raw PDF data"}

type pdfError struct{ msg string }

func (e *pdfError) Error() string { return e.msg }
