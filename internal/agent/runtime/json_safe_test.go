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

package runtime

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSafeJSONMarshalPreservesStandardJSONTypes(t *testing.T) {
	when := time.Date(2026, time.September, 24, 1, 2, 3, 0, time.UTC)
	raw, err := SafeJSONMarshal(map[string]any{
		"when":  when,
		"bytes": []byte{1, 2},
	})
	if err != nil {
		t.Fatalf("SafeJSONMarshal: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if got["when"] != "2026-09-24T01:02:03Z" {
		t.Errorf("when = %v, want RFC3339 timestamp", got["when"])
	}
	if got["bytes"] != "AQI=" {
		t.Errorf("bytes = %v, want base64-encoded bytes", got["bytes"])
	}
}

// TestSafeJSONMarshal_ExactWholeFloats: whole floats above 2^53 keep their
// exact digits so a checkpoint restores the same integer; other numbers are
// encoded as encoding/json does.
func TestSafeJSONMarshal_ExactWholeFloats(t *testing.T) {
	in := map[string]any{
		"p53":  float64(1 << 53),
		"p60":  float64(1 << 60),
		"list": []any{float64(1 << 60), 0.1, float64(1234567)},
		"p70":  float64(1<<60) * 1024,
	}
	got, err := SafeJSONMarshal(in)
	if err != nil {
		t.Fatalf("SafeJSONMarshal: %v", err)
	}
	want := `{"list":[1152921504606846976,0.1,1234567],"p53":9007199254740992,"p60":1152921504606846976,"p70":1180591620717411303424}`
	if string(got) != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// TestSafeJSONMarshal_CanonicalJSONNumbers: a preserved json.Number spelling
// of an integer beyond 2^53 is written as its canonical digits, the same
// text FormatNumber renders, so a state clone renders it unchanged.
func TestSafeJSONMarshal_CanonicalJSONNumbers(t *testing.T) {
	in := map[string]any{
		"exp":   json.Number("1.1805916207174113e+21"),
		"dec":   json.Number("1180591620717411300000.0"),
		"small": json.Number("1.5"),
		"list":  []any{json.Number("1.152921504606847e+18")},
	}
	got, err := SafeJSONMarshal(in)
	if err != nil {
		t.Fatalf("SafeJSONMarshal: %v", err)
	}
	want := `{"dec":1180591620717411300000,"exp":1180591620717411300000,"list":[1152921504606847000],"small":1.5}`
	if string(got) != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	for token, want := range map[string]string{
		"1.1805916207174113e+21":   "1180591620717411300000",
		"1180591620717411300000.0": "1180591620717411300000",
		"1.5":                      "1.5",
	} {
		if text, ok := FormatNumber(json.Number(token)); !ok || text != want {
			t.Errorf("FormatNumber(%s) = %q, %v; want %q", token, text, ok, want)
		}
	}
}
