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
	"reflect"
	"testing"
)

// TestPageParseRequestHasFeaturesAndBoxes pins the new wire fields. It uses
// reflection so the test compiles against the pre-change tree and fails on a
// real assertion instead of a compile error.
func TestPageParseRequestHasFeaturesAndBoxes(t *testing.T) {
	rt := reflect.TypeOf(PageParseRequest{})
	for _, name := range []string{"Features", "Boxes"} {
		f, ok := rt.FieldByName(name)
		if !ok {
			t.Errorf("PageParseRequest missing field %s", name)
			continue
		}
		if name == "Boxes" && f.Type.Kind() != reflect.Slice {
			t.Errorf("Boxes kind = %v, want slice", f.Type.Kind())
		}
	}
	it := reflect.TypeOf(PageInput{})
	for _, name := range []string{"Features", "Boxes"} {
		if _, ok := it.FieldByName(name); !ok {
			t.Errorf("PageInput missing field %s", name)
		}
	}
}

// TestValidatePageRequestRules pins the explicit-features contract.
func TestValidatePageRequestRules(t *testing.T) {
	ocr, layout, unknown := PageFeatureOCR, PageFeatureLayout, PageFeature("bogus")
	cases := []struct {
		name     string
		features []PageFeature
		boxes    bool
		region   bool
		wantErr  bool
	}{
		{"empty rejected", nil, false, false, true},
		{"ocr only", []PageFeature{ocr}, false, false, false},
		{"ocr+layout", []PageFeature{ocr, layout}, false, false, false},
		{"layout without boxes allowed", []PageFeature{layout}, false, false, false},
		{"layout with boxes", []PageFeature{layout}, true, false, false},
		{"ocr+layout with boxes rejected", []PageFeature{ocr, layout}, true, false, true},
		// Adversarial: ocr alone is the box source too, so supplying boxes must be rejected
		// (otherwise ParsePageFromRender silently overwrites them).
		{"ocr with boxes rejected", []PageFeature{ocr}, true, false, true},
		{"boxes with region rejected", []PageFeature{layout}, true, true, true},
		{"unknown rejected", []PageFeature{unknown}, false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePageRequest(tc.features, tc.boxes, tc.region)
			if (err != nil) != tc.wantErr {
				t.Errorf("ValidatePageRequest(%v, boxes=%v, region=%v) err=%v, want err=%v",
					tc.features, tc.boxes, tc.region, err, tc.wantErr)
			}
		})
	}
}
