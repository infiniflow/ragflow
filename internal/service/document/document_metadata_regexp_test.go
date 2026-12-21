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

package document

import (
	"testing"

	"ragflow/internal/common"
)

// TestIsTimeString_Characterization pins the gate the metadata type of a first
// write is inferred from: it must be the one a declared time field accepts, or a
// zone, fractional seconds, a space separator or a bare date would register the
// field as text on its first write - and a recorded type is never rewritten.
func TestIsTimeString_Characterization(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"second precision", "2026-01-01T00:00:00", true},
		{"with zone", "2026-01-01T00:00:00+08:00", true},
		{"with Z suffix", "2026-01-01T00:00:00Z", true},
		{"with fraction", "2026-01-01T00:00:00.000", true},
		{"space separator", "2026-01-01 00:00:00", true},
		{"date only", "2026-01-01", true},
		{"minute precision", "2026-01-01T00:00", true},
		{"empty rejected", "", false},
		{"out of range rejected", "2026-13-40T99:99:99", false},
		{"single digits rejected", "2026-1-1T00:00:00", false},
		{"text rejected", "many", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isTimeString(tt.in); got != tt.want {
				t.Fatalf("isTimeString(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

// TestIsTimeStringAgreesWithTheStoredShape guards the two gates against drifting
// apart again: whatever the writer accepts for a time field is what inference
// recognizes as a time value.
func TestIsTimeStringAgreesWithTheStoredShape(t *testing.T) {
	for _, in := range []string{
		"2026-01-01",
		"2026/01/02",
		"2026-01-01T00:00:00",
		"2026-01-01T00:00:00.123456789",
		"2026-01-01 00:00:00",
		"2026-01-01T00:00:00+08:00",
		"2026-01-01T00:00:00Z",
		"2026-13-40T99:99:99",
		"2026-1-1",
		"many",
		"",
	} {
		_, accepted := common.NormalizeMetadataTimeValue(in)
		if got := isTimeString(in); got != accepted {
			t.Fatalf("isTimeString(%q) = %v, but the stored shape accepts it = %v", in, got, accepted)
		}
	}
}
