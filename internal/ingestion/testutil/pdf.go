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

package testutil

import (
	"testing"

	"github.com/signintech/gopdf"
	"golang.org/x/image/font/gofont/goregular"
)

// NewTextPDF renders a title and one line of text per page using an embedded font.
func NewTextPDF(t *testing.T, title string, pages ...string) []byte {
	t.Helper()
	pdf := &gopdf.GoPdf{}
	pdf.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4})
	if err := pdf.AddTTFFontData("fixture", goregular.TTF); err != nil {
		t.Fatalf("load PDF fixture font: %v", err)
	}
	for _, body := range pages {
		pdf.AddPage()
		if err := pdf.SetFont("fixture", "", 16); err != nil {
			t.Fatalf("set PDF title font: %v", err)
		}
		pdf.SetXY(56, 72)
		if err := pdf.Text(title); err != nil {
			t.Fatalf("write PDF title: %v", err)
		}
		if err := pdf.SetFont("fixture", "", 12); err != nil {
			t.Fatalf("set PDF body font: %v", err)
		}
		pdf.SetXY(56, 104)
		if err := pdf.Text(body); err != nil {
			t.Fatalf("write PDF body: %v", err)
		}
	}
	data, err := pdf.GetBytesPdfReturnErr()
	if err != nil {
		t.Fatalf("generate PDF fixture: %v", err)
	}
	return data
}
