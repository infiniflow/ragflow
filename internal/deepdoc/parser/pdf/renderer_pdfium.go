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

package pdf

import (
	"image"

	"ragflow/internal/deepdoc/parser/pdf/pdfium"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// pdfiumRender uses the pdfium C library for higher-quality rasterisation
// (AA, hinting) which is essential for downstream OCR/DLA accuracy on
// scanned or low-quality PDFs.
func pdfiumRender(engine pdf.PDFEngine, pageNum int) (image.Image, error) {
	raw := engine.RawData()
	if raw == nil {
		// PythonCharEngine and mocks don't carry PDF bytes —
		// fall back to the engine's own RenderPageImage.
		return fallbackRender(engine, pageNum)
	}
	// Guard against typed nil: (*image.RGBA)(nil) wrapped as non-nil interface
	// would panic on downstream .Bounds() / .At() calls.
	img, err := pdfium.RenderPage(raw, pageNum, pdf.DlaDPI)
	if err != nil {
		return nil, err
	}
	if img == nil {
		return nil, ErrNoPDFData
	}
	return img, nil
}

type pdfiumPageRenderer struct {
	doc *pdfium.Document
}

func openPDFiumPageRenderer(engine pdf.PDFEngine) (PageRenderer, error) {
	if engine == nil {
		return nil, ErrNoPDFData
	}
	raw := engine.RawData()
	if len(raw) == 0 {
		// PythonCharEngine and mocks don't carry PDF bytes —
		// fall back to the engine's own RenderPageImage.
		return openFallbackPageRenderer(engine)
	}
	doc, err := pdfium.OpenDocument(raw)
	if err != nil {
		return nil, err
	}
	return &pdfiumPageRenderer{doc: doc}, nil
}

func (r *pdfiumPageRenderer) RenderPage(pageNum int, dpi float64) (image.Image, error) {
	img, err := r.doc.RenderPage(pageNum, dpi)
	if err != nil {
		return nil, err
	}
	if img == nil {
		return nil, ErrNoPDFData
	}
	return img, nil
}

func (r *pdfiumPageRenderer) Close() error {
	if r == nil || r.doc == nil {
		return nil
	}
	r.doc.Close()
	return nil
}

func init() {
	renderFn = pdfiumRender
	openPageRendererFn = openPDFiumPageRenderer
}
