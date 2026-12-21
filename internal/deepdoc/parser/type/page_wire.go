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

import "image"

// PageParseRequest is the wire request for POST /parse/page.
// ragflow renders the page and extracts its text layer; the parser docker does
// DLA/OCR/TSR/table assembly and never needs the PDF bytes. Image is a JPEG
// base64 payload, matching the existing /predict/* client encoding.
//
// This type lives in the dependency-free doctype package so the ragflow client
// and the parser server share one contract; a field drift on either side is
// caught by the cross-layer test in page_wire_test.go.
type PageParseRequest struct {
	DocumentID string     `json:"document_id"`
	PageNumber int        `json:"page_number"`
	Image      string     `json:"image"`
	Zoom       float64    `json:"zoom"`
	TextLayer  []TextChar `json:"text_layer"`
}

// PageParseResult is the wire response for POST /parse/page. It mirrors the
// serializable subset of the pdf package's internal pageResult: boxes and
// tables already carry back-filled text in PDF-point space, so ragflow does no
// further table assembly. Error is a string because Go's error interface is
// not JSON-serializable; a non-empty value means this page failed inference
// (the caller logs a warning and keeps the document, per the page-result
// tolerance semantics).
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
	// Issue is an in-process-only oversize/OCR degradation signal (OSS #23865).
	// It feeds document-level Warnings and is never sent over the /parse/page wire.
	Issue error `json:"-"`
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
}
