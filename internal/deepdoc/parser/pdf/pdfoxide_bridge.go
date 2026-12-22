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
	"errors"
	"image"
	"strings"
	"sync"

	"ragflow/internal/deepdoc/parser/pdf/pdfium"
	"ragflow/internal/deepdoc/parser/pdf/pdfoxide"
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"ragflow/internal/deepdoc/parser/pdf/util"
)

// pdfoxideEngine adapts pdfoxide.Engine to the pdf.PDFEngine interface.
type PDFOxideEngine struct {
	Inner *pdfoxide.Engine

	fallbackMu   sync.Mutex
	fallbackDoc  *pdfium.Document
	fallbackDone bool
}

// NewEngine returns a pdf.PDFEngine backed by pdf_oxide.
func NewEngine(pdfBytes []byte) (pdf.PDFEngine, error) {
	eng, err := pdfoxide.NewEngine(pdfBytes)
	if err != nil {
		return nil, err
	}
	return &PDFOxideEngine{Inner: eng}, nil
}

func (e *PDFOxideEngine) RawData() []byte         { return e.Inner.RawData() }
func (e *PDFOxideEngine) PageCount() (int, error) { return e.Inner.PageCount() }
func (e *PDFOxideEngine) Close() error {
	e.fallbackMu.Lock()
	doc := e.fallbackDoc
	e.fallbackDoc = nil
	e.fallbackDone = true
	e.fallbackMu.Unlock()
	if doc != nil {
		doc.Close()
	}
	return e.Inner.Close()
}

func (e *PDFOxideEngine) Outlines() ([]pdf.Outline, error) {
	return pdfium.ExtractOutlines(e.Inner.RawData()), nil
}

func (e *PDFOxideEngine) RenderPage(pageNum int, dpi float64) ([]byte, error) {
	return e.Inner.RenderPage(pageNum, dpi)
}

func (e *PDFOxideEngine) RenderRegion(pageNum int, dpi float64, clip image.Rectangle) (*image.RGBA, error) {
	return pdfium.RenderRegion(e.RawData(), pageNum, dpi, clip)
}

func (e *PDFOxideEngine) RenderPageImage(pageNum int, dpi float64) (image.Image, error) {
	return e.Inner.RenderPageImage(pageNum, dpi)
}

// PageSize returns the effective dimensions of a zero-based page in PDF points.
func (e *PDFOxideEngine) PageSize(pageNum int) (float64, float64, error) {
	return e.Inner.PageSize(pageNum)
}

func (e *PDFOxideEngine) ExtractChars(pageNum int) ([]pdf.TextChar, error) {
	chars, err := e.Inner.ExtractChars(pageNum)
	if err != nil {
		return nil, err
	}
	result := make([]pdf.TextChar, len(chars))
	for i, c := range chars {
		result[i] = pdf.TextChar{
			X0: c.X0, X1: c.X1, Top: c.Top, Bottom: c.Bottom,
			Text: c.Text, FontName: c.FontName, FontSize: c.FontSize,
			PageNumber: c.PageNumber,
		}
	}
	if !charsHaveActualTextCorruption(result) {
		return result, nil
	}
	fallback, ferr := e.extractCharsWithPDFium(pageNum)
	if ferr != nil || charsHaveActualTextCorruption(fallback) {
		return result, nil
	}
	return fallback, nil
}

func charsHaveActualTextCorruption(chars []pdf.TextChar) bool {
	var text strings.Builder
	for _, c := range chars {
		text.WriteString(c.Text)
	}
	return util.Latin1InCJKRun(text.String())
}

func (e *PDFOxideEngine) pdfiumDoc() (*pdfium.Document, error) {
	e.fallbackMu.Lock()
	defer e.fallbackMu.Unlock()
	if !e.fallbackDone {
		e.fallbackDone = true
		doc, err := pdfium.OpenDocument(e.Inner.RawData())
		if err != nil {
			return nil, err
		}
		e.fallbackDoc = doc
	}
	if e.fallbackDoc == nil {
		return nil, errors.New("pdfium fallback document unavailable")
	}
	return e.fallbackDoc, nil
}

func (e *PDFOxideEngine) extractCharsWithPDFium(pageNum int) ([]pdf.TextChar, error) {
	doc, err := e.pdfiumDoc()
	if err != nil {
		return nil, err
	}
	chars, err := doc.ExtractChars(pageNum)
	if err != nil {
		return nil, err
	}
	result := make([]pdf.TextChar, len(chars))
	for i, c := range chars {
		result[i] = pdf.TextChar{
			X0: c.X0, X1: c.X1, Top: c.Top, Bottom: c.Bottom,
			Text: c.Text, FontName: c.FontName, FontSize: c.FontSize,
			PageNumber: pageNum,
		}
	}
	return result, nil
}
