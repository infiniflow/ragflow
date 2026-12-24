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
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestPageParseRequestWireContract is the cross-layer contract between the
// ragflow client (which encodes the request) and the parser docker (which
// decodes it). It is written against the shared wire type so both sides use
// one fixture; a field-name or type drift on either side fails here.
func TestPageParseRequestWireContract(t *testing.T) {
	// This is the exact JSON shape the ragflow client must emit for
	// POST /parse/page.
	const fixture = `{
		"document_id": "doc-42",
		"page_number": 3,
		"image": "base64jpeg",
		"zoom": 3.0,
		"text_layer": [
			{"text": "A", "x0": 1, "x1": 2, "top": 3, "bottom": 4, "font_name": "f", "font_size": 12}
		]
	}`

	var req PageParseRequest
	if err := json.Unmarshal([]byte(fixture), &req); err != nil {
		t.Fatalf("decode request fixture: %v", err)
	}
	if req.DocumentID != "doc-42" || req.PageNumber != 3 {
		t.Errorf("envelope fields = %q/%d", req.DocumentID, req.PageNumber)
	}
	if req.Image != "base64jpeg" || req.Zoom != 3.0 {
		t.Errorf("image/zoom = %q/%v", req.Image, req.Zoom)
	}
	if len(req.TextLayer) != 1 {
		t.Fatalf("text_layer len = %d, want 1", len(req.TextLayer))
	}
	ch := req.TextLayer[0]
	if ch.Text != "A" || ch.X0 != 1 || ch.X1 != 2 || ch.Top != 3 || ch.Bottom != 4 || ch.FontName != "f" || ch.FontSize != 12 {
		t.Errorf("text_layer[0] = %+v", ch)
	}

	// Re-encode must use the same snake_case field names so the docker side,
	// decoding with the same type, round-trips losslessly.
	out, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("encode request: %v", err)
	}
	for _, key := range []string{`"document_id"`, `"page_number"`, `"image"`, `"zoom"`, `"text_layer"`, `"font_name"`, `"font_size"`} {
		if !strings.Contains(string(out), key) {
			t.Errorf("re-encoded request missing %s: %s", key, out)
		}
	}
}

// TestPageParseResultWireContract guards the docker→ragflow response. error is
// not JSON-serializable, so the wire result carries an Err string; the fields
// that survive are exactly what the page orchestrator consumes.
func TestPageParseResultWireContract(t *testing.T) {
	const fixture = `{
		"page_number": 3,
		"page_height": 842,
		"page_width": 595,
		"boxes": [{"text":"A","top":10,"bottom":20}],
		"tables": [],
		"dla_regions": [],
		"median_h": 9.5,
		"median_w": 6.0,
		"ocr_used": true,
		"err": ""
	}`
	var res PageParseResult
	if err := json.Unmarshal([]byte(fixture), &res); err != nil {
		t.Fatalf("decode response fixture: %v", err)
	}
	if res.PageNumber != 3 || res.PageHeight != 842 || res.PageWidth != 595 {
		t.Errorf("page geom = %d/%v/%v", res.PageNumber, res.PageHeight, res.PageWidth)
	}
	if len(res.Boxes) != 1 || res.Boxes[0].Text != "A" || res.Boxes[0].Top != 10 {
		t.Errorf("boxes = %+v", res.Boxes)
	}
	if !res.OCRUsed || res.MedianH != 9.5 || res.MedianW != 6.0 {
		t.Errorf("ocr/median = %v/%v/%v", res.OCRUsed, res.MedianH, res.MedianW)
	}
	out, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("encode response: %v", err)
	}
	for _, key := range []string{`"page_number"`, `"page_height"`, `"boxes"`, `"ocr_used"`, `"err"`} {
		if !strings.Contains(string(out), key) {
			t.Errorf("re-encoded response missing %s: %s", key, out)
		}
	}
	// Cross-layer: the docker side encodes with this same type and the ragflow
	// side decodes with it — the box content must survive the round-trip.
	var round PageParseResult
	if err := json.Unmarshal(out, &round); err != nil {
		t.Fatalf("decode round-trip: %v", err)
	}
	if len(round.Boxes) != 1 || round.Boxes[0].Text != "A" || round.Boxes[0].Top != 10 || round.Boxes[0].Bottom != 20 {
		t.Errorf("box did not survive round-trip: %+v", round.Boxes)
	}
}

// TestPageParseRequestHasNoPageCount pins the R5' contract: page_count was a
// write-only wire field — the docker side discarded it and ragflow already
// knows the page count locally. A page-level request carries exactly what the
// service needs (one image + its text layer); page_count is not part of it.
func TestPageParseRequestHasNoPageCount(t *testing.T) {
	typ := reflect.TypeOf(PageParseRequest{})
	if _, ok := typ.FieldByName("PageCount"); ok {
		t.Error("PageParseRequest still has a PageCount field; it must be removed from the wire contract")
	}
}

// TestPageParseResultWarningsWireContract pins that page-level degradation
// signals survive the /parse/page wire. Adversarial: the old Issue error field
// was json:"-" so remote tile/overview warnings were silently dropped.
func TestPageParseResultWarningsWireContract(t *testing.T) {
	const fixture = `{"page_number":2,"warnings":["tile 1: oom","overview: timeout"]}`
	var res PageParseResult
	if err := json.Unmarshal([]byte(fixture), &res); err != nil {
		t.Fatalf("decode warnings fixture: %v", err)
	}
	out, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("encode result: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	warnings, ok := got["warnings"].([]any)
	if !ok || len(warnings) != 2 || warnings[0] != "tile 1: oom" || warnings[1] != "overview: timeout" {
		t.Errorf("warnings did not survive wire round-trip: %s", out)
	}
	if _, exists := got["issue"]; exists {
		t.Errorf("wire result must not expose an issue field: %s", out)
	}
	if _, ok := reflect.TypeOf(PageParseResult{}).FieldByName("Issue"); ok {
		t.Error("PageParseResult.Issue must be replaced by serializable Warnings")
	}
}
