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

package parser

import (
	"encoding/base64"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestXLSXParser_ExtractsFloatingImages(t *testing.T) {
	const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M8AAAMBAQDJ/pLvAAAAAElFTkSuQmCC"

	data := newTestXLSX(t, func(f *excelize.File) {
		mustSetCell(t, f, "Sheet1", "A1", "table content")
		if err := f.AddPictureFromBytes("Sheet1", "C3", &excelize.Picture{
			Extension: ".png",
			File:      mustDecodeBase64(t, pngBase64),
			Format:    &excelize.GraphicOptions{AltText: "sheet image"},
		}); err != nil {
			t.Fatalf("AddPictureFromBytes: %v", err)
		}
	})

	p, err := NewXLSXParser("")
	if err != nil {
		t.Fatalf("NewXLSXParser: %v", err)
	}
	ctx, cache := officeMediaTestContext()
	res := p.ParseWithResult(ctx, "with-image.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if len(res.JSON) != 2 {
		t.Fatalf("JSON item count = %d, want table and image", len(res.JSON))
	}
	image := res.JSON[1].ToMap()
	if image["text"] != "sheet image" || image["doc_type_kwd"] != "image" {
		t.Fatalf("unexpected image item: %#v", image)
	}
	ref := requireOfficeMediaRef(t, image)
	if ref.Format != officeMediaFormatXLSX || ref.MIME != "image/png" {
		t.Fatalf("media_ref = %+v, want xlsx image/png", ref)
	}
	if len(cache.puts) != 1 || string(cache.puts[0].data) != string(mustDecodeBase64(t, pngBase64)) {
		t.Fatalf("cache writes = %+v, want the picture bytes", cache.puts)
	}
	if image["sheet_index"] != 1 || image["row_start"] != 3 || image["row_end"] != 3 || image["col_start"] != 3 || image["col_end"] != 3 {
		t.Fatalf("image coordinates = %#v, want Sheet1!C3", image)
	}
	if image["sheet"] != "Sheet1" || image["cell"] != "C3" {
		t.Fatalf("image identity = %#v, want Sheet1!C3", image)
	}
}

func TestXLSXParser_ImageWithoutAltTextUsesAnchorCell(t *testing.T) {
	const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+M8AAAMBAQDJ/pLvAAAAAElFTkSuQmCC"

	data := newTestXLSX(t, func(f *excelize.File) {
		if err := f.AddPictureFromBytes("Sheet1", "C3", &excelize.Picture{
			Extension: ".png",
			File:      mustDecodeBase64(t, pngBase64),
		}); err != nil {
			t.Fatalf("AddPictureFromBytes: %v", err)
		}
	})

	p, err := NewXLSXParser("")
	if err != nil {
		t.Fatalf("NewXLSXParser: %v", err)
	}
	ctx, _ := officeMediaTestContext()
	res := p.ParseWithResult(ctx, "without-alt.xlsx", data)
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if len(res.JSON) != 1 || res.JSON[0].ToMap()["text"] != "C3" {
		t.Fatalf("image item = %#v, want anchor-cell text C3", res.JSON)
	}
	requireOfficeMediaRef(t, res.JSON[0].ToMap())
}

func mustDecodeBase64(t *testing.T, encoded string) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("DecodeString: %v", err)
	}
	return data
}
