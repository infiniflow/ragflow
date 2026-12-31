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

package util

import (
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"reflect"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func TestCropTextSectionPositionsKeepsUnresolvableCrop(t *testing.T) {
	positions := []TextRegion{{Position: pdf.Position{PageNumbers: []int{0}, Left: 10, Right: 90, Top: 150, Bottom: 200}}}
	pages := map[int]image.Image{0: makeTestPageImage(100, 400, color.RGBA{80, 80, 80, 255})}
	b64 := CropTextSectionPositions(positions, pages, 1)
	if b64 == "" {
		t.Fatal("expected non-empty result")
	}
	decoded, _ := base64.StdEncoding.DecodeString(b64)
	img := decodePNG(t, decoded)
	// A solid page has no clear rows. Keep just the requested rectangle.
	if bounds := img.Bounds(); bounds.Dx() != 80 || bounds.Dy() != 50 {
		t.Fatalf("unresolvable crop bounds = %v, want 80x50", bounds)
	}
}

func TestTextCropRespectsBothNeighbors(t *testing.T) {
	page := makeTestPageImage(100, 100, color.RGBA{255, 255, 255, 255}).(*image.RGBA)
	for y := 35; y < 65; y++ {
		page.Set(20, y, image.Black)
	}
	r := TextRegion{Position: pdf.Position{PageNumbers: []int{0}, Right: 50, Top: 40, Bottom: 60}, MinTop: 38, MaxBottom: 62}
	crop := r.PixelCrop(1, page.Bounds())
	got := CropTextSectionRaster([]TextCrop{crop}, map[int]image.Image{0: page}, 10_000)
	if got == nil || got.Bounds().Dy() != 20 {
		t.Fatal("line correction crossed a neighbor")
	}
}

func TestPixelCropKeepsBodyInsideWindow(t *testing.T) {
	r := TextRegion{Position: pdf.Position{PageNumbers: []int{0}, Right: 50, Top: 40, Bottom: 60}, MinTop: 42, MaxBottom: 58}
	crop := r.PixelCrop(1, image.Rect(0, 0, 100, 100))
	if crop.Body != image.Rect(0, 40, 50, 60) || crop.Window != crop.Body {
		t.Fatalf("overlapping neighbors clipped the source rectangle: %+v", crop)
	}
}

func TestSnapTextBoundary(t *testing.T) {
	// Use a non-zero origin and a second column with no whitespace, proving
	// that the search stays inside both the page and the selected column.
	page := image.NewRGBA(image.Rect(10, 20, 110, 120))
	for y := 20; y < 120; y++ {
		for x := 10; x < 110; x++ {
			c := color.RGBA{255, 255, 255, 255}
			if x >= 70 || (x >= 30 && x < 50 && y >= 50 && y < 70) {
				c = color.RGBA{0, 0, 0, 255}
			}
			page.SetRGBA(x, y, c)
		}
	}
	for _, tc := range []struct {
		name                               string
		x0, x1, y, direction, radius, want int
	}{
		{"top inside line", 20, 60, 60, -1, 15, 49},
		{"bottom inside line", 20, 60, 60, 1, 15, 71},
		{"top already safe", 20, 60, 50, -1, 15, 50},
		{"bottom already safe", 20, 60, 70, 1, 15, 70},
		{"white cut", 20, 60, 40, -1, 15, 40},
		{"search limit", 20, 60, 60, -1, 5, 60},
		{"no whitespace", 70, 100, 60, -1, 15, 60},
		{"page top", 20, 60, 20, -1, 15, 20},
		{"page bottom", 20, 60, 120, 1, 15, 120},
		{"outside column", 120, 130, 60, -1, 15, 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := snapTextBoundary(page, tc.x0, tc.x1, tc.y, tc.direction, tc.radius, true)
			if got != tc.want {
				t.Fatalf("boundary = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestCropTextSectionPositionsExcludesNeighboringLines(t *testing.T) {
	for _, wide := range []bool{false, true} {
		t.Run(fmt.Sprintf("wider second region %v", wide), func(t *testing.T) {
			page := makeTestPageImage(100, 500, color.RGBA{255, 255, 255, 255}).(*image.RGBA)
			for i, top := range []int{20, 100, 140, 240, 300, 360} {
				for y := top; y < top+20; y++ {
					for x := 20; x < 40; x++ {
						page.SetRGBA(x, y, color.RGBA{uint8(40 + 20*i), 0, 0, 255})
					}
				}
			}
			positions := []TextRegion{{Position: pdf.Position{PageNumbers: []int{0}, Left: 10, Right: 90, Top: 150, Bottom: 250}}}
			if wide {
				positions = []TextRegion{
					{Position: pdf.Position{PageNumbers: []int{0}, Left: 10, Right: 50, Top: 150, Bottom: 210}},
					{Position: pdf.Position{PageNumbers: []int{0}, Left: 10, Right: 90, Top: 210, Bottom: 250}},
				}
				// Only the second region extends into the adjacent column.
				for y := 130; y < 145; y++ {
					for x := 70; x < 80; x++ {
						page.SetRGBA(x, y, color.RGBA{0, 0, 200, 255})
					}
				}
			}
			img, err := DecodeBase64PNG(CropTextSectionPositions(positions, map[int]image.Image{0: page}, 1))
			if err != nil {
				t.Fatal(err)
			}
			counts := make(map[uint8]int)
			for y := 0; y < img.Bounds().Dy(); y++ {
				p := color.RGBAModel.Convert(img.At(10, y)).(color.RGBA)
				if p.G == 0 && p.B == 0 && p.A == 255 {
					counts[p.R]++
				}
				if wide {
					p = color.RGBAModel.Convert(img.At(60, y)).(color.RGBA)
					if p.R == 0 && p.G == 0 && p.B > 0 {
						t.Fatal("preview includes part of the adjacent column")
					}
				}
			}
			want := map[uint8]int{80: 20, 100: 20}
			if !reflect.DeepEqual(counts, want) {
				t.Fatalf("source line rows = %v, want %v", counts, want)
			}
		})
	}
}

func TestCropTextSectionPositionsKeepsLinesAtPageEdges(t *testing.T) {
	page := makeTestPageImage(100, 100, color.RGBA{255, 255, 255, 255}).(*image.RGBA)
	for _, top := range []int{0, 80} {
		for y := top; y < top+20; y++ {
			for x := 20; x < 40; x++ {
				page.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
			}
		}
	}
	for _, tc := range []struct {
		name      string
		positions []TextRegion
	}{
		{"page edges", []TextRegion{{Position: pdf.Position{PageNumbers: []int{0}, Left: 10, Right: 90, Top: 10, Bottom: 90}}}},
		{"cross page", []TextRegion{
			{Position: pdf.Position{PageNumbers: []int{0}, Left: 10, Right: 90, Top: 90, Bottom: 100}},
			{Position: pdf.Position{PageNumbers: []int{1}, Left: 10, Right: 90, Top: 0, Bottom: 10}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img, err := DecodeBase64PNG(CropTextSectionPositions(tc.positions, map[int]image.Image{0: page, 1: page}, 1))
			if err != nil {
				t.Fatal(err)
			}
			rows := 0
			for y := 0; y < img.Bounds().Dy(); y++ {
				if color.RGBAModel.Convert(img.At(0, y)) == (color.RGBA{255, 255, 255, 255}) &&
					color.RGBAModel.Convert(img.At(10, y)) == (color.RGBA{0, 0, 0, 255}) {
					rows++
				}
			}
			if rows != 40 {
				t.Fatalf("whole body lines = %d rows, want 40", rows)
			}
		})
	}
}

func TestCropTextSectionPositionsKeepsColumnsSeparate(t *testing.T) {
	page := makeTestPageImage(100, 400, color.RGBA{255, 255, 255, 255}).(*image.RGBA)
	for i, left := range []int{20, 70} {
		for y := 140; y < 158; y++ {
			for x := left; x < left+10; x++ {
				page.SetRGBA(x, y, color.RGBA{uint8(40 + 40*i), 0, 0, 255})
			}
		}
	}
	positions := []TextRegion{
		{Position: pdf.Position{PageNumbers: []int{0}, Left: 10, Right: 50, Top: 130, Bottom: 170}},
		{Position: pdf.Position{PageNumbers: []int{0}, Left: 60, Right: 90, Top: 130, Bottom: 170}},
	}
	img, err := DecodeBase64PNG(CropTextSectionPositions(positions, map[int]image.Image{0: page}, 1))
	if err != nil {
		t.Fatal(err)
	}
	counts := make(map[uint8]int)
	for y := 0; y < img.Bounds().Dy(); y++ {
		p := color.RGBAModel.Convert(img.At(10, y)).(color.RGBA)
		if p.G == 0 && p.B == 0 {
			counts[p.R]++
		}
	}
	if want := (map[uint8]int{40: 18, 80: 18}); !reflect.DeepEqual(counts, want) {
		t.Fatalf("column line rows = %v, want %v", counts, want)
	}
}

func TestCropTextSectionPositionsLimitedRejectsOversizedStitchBeforeCopy(t *testing.T) {
	page := &accessCountingImage{bounds: image.Rect(0, 0, 400, 400)}
	region := TextRegion{Position: pdf.Position{PageNumbers: []int{0}, Right: 200, Bottom: 100}}
	got := CropTextSectionRaster([]TextCrop{region.PixelCrop(1, page.Bounds())}, map[int]image.Image{0: page}, 5_000)
	if got != nil {
		t.Fatalf("limited text crop = %v, want nil when stitched pixels exceed limit", got.Bounds())
	}
	// snapTextBoundary samples a bounded edge strip before final stitch sizing,
	// whereas renderSectionRaster would copy >= 20,000 pixels of the 200x100 body.
	if page.reads >= 20_000 {
		t.Fatalf("source pixel reads = %d, expected < 20000 when skipping oversized stitch copy", page.reads)
	}
}
