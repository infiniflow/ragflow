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
)

// MockEngine is a minimal pdf.PDFEngine stub for unit/integration tests.
type MockEngine struct {
	Chars               map[int][]pdf.TextChar
	NumPages            int
	RenderW             int
	RenderH             int
	RenderPageImageFunc func(pg int, dpi float64) (image.Image, error)
}

func (m *MockEngine) ExtractChars(pg int) ([]pdf.TextChar, error) {
	return m.Chars[pg], nil
}
func (m *MockEngine) RenderPage(pg int, dpi float64) ([]byte, error) {
	return nil, ErrNoPDFData
}
func (m *MockEngine) RenderPageImage(pg int, dpi float64) (image.Image, error) {
	if m.RenderPageImageFunc != nil {
		return m.RenderPageImageFunc(pg, dpi)
	}
	w, h := m.RenderW, m.RenderH
	if w <= 0 {
		w = 100
	}
	if h <= 0 {
		h = 100
	}
	return image.NewRGBA(image.Rect(0, 0, w, h)), nil
}
func (m *MockEngine) PageCount() (int, error) {
	if m.NumPages <= 0 {
		return 1, nil
	}
	return m.NumPages, nil
}
func (m *MockEngine) RawData() []byte                  { return nil }
func (m *MockEngine) Close() error                     { return nil }
func (m *MockEngine) Outlines() ([]pdf.Outline, error) { return nil, nil }
