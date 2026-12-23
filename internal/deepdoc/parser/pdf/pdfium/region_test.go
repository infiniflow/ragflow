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

package pdfium

import (
	"image"
	"math"
	"testing"
)

func TestRegionRenderAndPathColors(t *testing.T) {
	for _, rot := range []int{0, 90, 180, 270} {
		src := buildVectorPDF(rot, "/CropBox [10 10 190 90]", "0 1 0 RG 0.5 g 30 30 40 30 re B")
		doc, err := OpenDocument(src)
		if err != nil {
			t.Fatal(err)
		}
		_, _, paths, err := doc.ExtractPageVectorLayout(0)
		doc.Close()
		if err != nil || len(paths) != 1 || paths[0].StrokeColor != "#00ff00" || paths[0].FillColor != "#808080" {
			t.Fatalf("%+v %v", paths, err)
		}
		full, err := RenderPage(src, 0, 144)
		if err != nil {
			t.Fatal(err)
		}
		r := image.Rect(12, 17, 150, 151)
		part, err := RenderRegion(src, 0, 144, r)
		if err != nil {
			t.Fatal(err)
		}
		if part.Bounds().Size() != r.Size() {
			t.Fatal(part.Bounds())
		}
		for y := 0; y < r.Dy(); y++ {
			for x := 0; x < r.Dx(); x++ {
				if part.RGBAAt(x, y) != full.RGBAAt(r.Min.X+x, r.Min.Y+y) {
					t.Fatalf("rotation %d mismatch at %d,%d", rot, x, y)
				}
			}
		}
		for _, dpi := range []float64{-1, 0, math.NaN(), math.Inf(1), 1e20} {
			if _, err := RenderRegion(src, 0, dpi, r); err == nil {
				t.Fatal(dpi)
			}
		}
		if _, err := RenderRegion(src, 0, 144, image.Rect(500, 500, 550, 550)); err == nil {
			t.Fatal("outside region")
		}
	}
}
