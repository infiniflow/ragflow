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

package doctype

import (
	"fmt"
	"image"
)

// PageFeature names one inference stage a page request asks the service to run.
// An explicit list replaces implicit control flow previously inferred from the
// presence of boxes/region fields.
type PageFeature string

const (
	PageFeatureOCR    PageFeature = "ocr"
	PageFeatureLayout PageFeature = "layout"
)

// ValidatePageRequest enforces the explicit-features contract shared by the
// HTTP handler and the local parser: features must be non-empty and known,
// "boxes" and "region" are mutually exclusive, and a request carrying "ocr"
// must not provide boxes (the OCR stage is the box source). A "layout"-only
// request with no boxes is valid: the service
// still runs layout/table recognition on the whole page image.
func ValidatePageRequest(features []PageFeature, boxesPresent, regionPresent bool) error {
	if len(features) == 0 {
		return fmt.Errorf("features required")
	}
	hasOCR := false
	for _, f := range features {
		switch f {
		case PageFeatureOCR:
			hasOCR = true
		case PageFeatureLayout:
		default:
			return fmt.Errorf("unknown feature %q", f)
		}
	}
	if hasOCR && boxesPresent {
		return fmt.Errorf("boxes must not accompany ocr")
	}
	if boxesPresent && regionPresent {
		return fmt.Errorf("boxes and region are mutually exclusive")
	}
	return nil
}

// Region is the tile's origin in whole-page PDF-point space. Nil means the
// image is already a full page and no coordinate shifting is needed.
type Region struct {
	OffsetX float64 `json:"offset_x"`
	OffsetY float64 `json:"offset_y"`
}

// PageParseRequest is the wire request for POST /parse/page.
// This type lives in the dependency-free doctype package so the ragflow client
// and the parser server share one contract; a field drift on either side is
// caught by the cross-layer test in page_wire_test.go.
type PageParseRequest struct {
	DocumentID string        `json:"document_id"`
	PageNumber int           `json:"page_number"`
	Image      string        `json:"image"`
	Zoom       float64       `json:"zoom"`
	TextLayer  []TextChar    `json:"text_layer"`
	Region     *Region       `json:"region,omitempty"`
	Features   []PageFeature `json:"features,omitempty"`
	Boxes      []TextBox     `json:"boxes,omitempty"`
}

// PageParseResult is the wire response for POST /parse/page. It mirrors the
// serializable subset of the pdf package's internal pageResult: boxes and
// tables already carry back-filled text in PDF-point space, so ragflow does no
// further table assembly. Error is a string because Go's error interface is
// not JSON-serializable. Two signal levels are defined across the wire:
//   - Err non-empty means this page explicitly failed inference (or was
//     cancelled). On a single-page path the caller returns an error and may
//     keep the assembled partial document; oversized tile/overview paths only
//     set Err on cancellation and fold service-side Err into Warnings.
//   - Warnings with empty Err means a recoverable degradation (transport or
//     render fallback); the caller keeps the document and reports the warning.
type PageParseResult struct {
	PageNumber int              `json:"page_number"`
	PageHeight float64          `json:"page_height"`
	PageWidth  float64          `json:"page_width"`
	Boxes      []TextBox        `json:"boxes"`
	Tables     []TableItem      `json:"tables"`
	DLARegions []DLAPageRegions `json:"dla_regions"`
	// Chars/MedianH/MedianW/IsEnglish/IsScanNoise are document-assembly stats.
	// Both the in-process path and the page service populate them: Chars carries
	// the (possibly OCR-augmented) text, and assembleDocument recomputes the
	// median/English signal from it when OCR was used. Keeping them here lets
	// pageResult be an alias of this type so both paths feed one assembler.
	Chars       []TextChar `json:"chars"`
	MedianH     float64    `json:"median_h"`
	MedianW     float64    `json:"median_w"`
	IsEnglish   bool       `json:"is_english"`
	IsScanNoise bool       `json:"is_scan_noise"`
	OCRUsed     bool       `json:"ocr_used"`
	Err         string     `json:"err"`
	// Cancelled carries the cancel signal in serializable form, replacing the
	// errors.Is(err, context.Canceled) check that an `error` field allowed.
	Cancelled bool `json:"cancelled"`
	// Warnings carries per-page degradation signals (tile/overview failures,
	// render fallbacks) across the /parse/page wire into document-level Warnings.
	Warnings []string `json:"warnings,omitempty"`
}

// PageInput is the Go-level per-page input for a PageParser implementation.
// It intentionally carries image.Image (not a base64 string) so an in-process
// parser can render straight into inference without a JPEG encode/decode
// round-trip. The HTTP wire form remains PageParseRequest.
type PageInput struct {
	Image      image.Image
	TextLayer  []TextChar
	PageNumber int
	Zoom       float64
	Region     *Region
	Features   []PageFeature
	Boxes      []TextBox
}

// Offset shifts a tile-local page result into whole-page coordinates.
// dx/dy are PDF-point offsets (tile clip origin / render scale). Box and
// region coordinates are already PDF-point, so they take dx/dy directly;
// DLA regions and table CropOff are image-pixel/crop-pixel, so they take
// dx*scale/dy*scale. Cells stay in crop-pixel space (CropOff carries the shift).
func (r *PageParseResult) Offset(dx, dy, scale float64) {
	for i := range r.Boxes {
		b := &r.Boxes[i]
		b.X0 += dx
		b.X1 += dx
		b.Top += dy
		b.Bottom += dy
		if b.FigureBounds != nil {
			b.FigureBounds.Left += dx
			b.FigureBounds.Right += dx
			b.FigureBounds.Top += dy
			b.FigureBounds.Bottom += dy
		}
		offsetPositions(b.Positions, dx, dy)
	}
	for i := range r.Tables {
		t := &r.Tables[i]
		offsetPositions(t.Positions, dx, dy)
		offsetPositions(t.RegionPositions, dx, dy)
		t.RegionLeft += dx
		t.RegionRight += dx
		t.RegionTop += dy
		t.RegionBottom += dy
		// CropOff is crop-pixel space; shift = PDF-point offset * scale.
		t.CropOffX += dx * scale
		t.CropOffY += dy * scale
		for j := range t.VHPageSpans {
			t.VHPageSpans[j].CropOffX += dx * scale
			t.VHPageSpans[j].CropOffY += dy * scale
		}
	}
	for i := range r.DLARegions {
		for j := range r.DLARegions[i].Regions {
			reg := &r.DLARegions[i].Regions[j]
			reg.X0 += dx * scale
			reg.X1 += dx * scale
			reg.Y0 += dy * scale
			reg.Y1 += dy * scale
		}
	}
}

func offsetPositions(ps []Position, dx, dy float64) {
	for i := range ps {
		ps[i].Left += dx
		ps[i].Right += dx
		ps[i].Top += dy
		ps[i].Bottom += dy
	}
}
