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

package common

import "testing"

// A date stands for the whole day, and a filter timestamp is read the way a
// stored one is written: UTC, "T" separated.
func TestMetaFilterTimeValues(t *testing.T) {
	const stamp, day = "2025-06-15T12:00:00", "2025-06-15"
	cases := []struct {
		stored, fieldType, operator string
		value                       any
		want                        bool
	}{
		{stamp, MetadataTypeTime, ">", "2025-01-01", true},
		{stamp, MetadataTypeTime, "<", "2026-01-01", true},
		{stamp, MetadataTypeTime, "=", day, true},
		{stamp, MetadataTypeTime, "≠", day, false},
		{stamp, MetadataTypeTime, ">", day, false},
		{stamp, MetadataTypeTime, "<", day, false},
		{stamp, MetadataTypeTime, "≥", day, true},
		{stamp, MetadataTypeTime, "≤", day, true},
		{stamp, MetadataTypeTime, "in", []any{day}, true},
		{stamp, MetadataTypeTime, "not in", []any{day}, false},
		{stamp, "", ">", "2025-01-01", true},
		{stamp, MetadataTypeTime, "=", "2025-06-15T12:00:00Z", true},
		{stamp, MetadataTypeTime, "<", "2025-06-15T12:00:00Z", false},
		{stamp, MetadataTypeTime, "=", "2025-06-15T17:00:00+05:00", true},
		{stamp, MetadataTypeTime, "=", "2025-06-15 12:00:00", true},
		{stamp, MetadataTypeTime, "in", []any{"2025-06-15T17:00:00+05:00"}, true},
		{day, MetadataTypeTime, "=", "2025/06/15", true},
		{stamp, "", "in", []any{day}, true},
		{stamp, MetadataTypeTime, "=", []any{"2025-06-15T17:00:00+05:00"}, true},
		{stamp, MetadataTypeString, "=", day, false},
		{"unknown", "", ">", "2025-01-01", false},
		// Shaped like a date but not one: an undeclared field still compares it.
		{"2024-02-30", "", "=", "2024-02-30", true},
		{"2024-02-30", "", "≠", "2024-02-30", false},
	}
	for _, tc := range cases {
		conditions, err := NormalizeMetaConditions(
			[]MetaCondition{{Key: "at", Operator: tc.operator, Value: tc.value}},
			map[string]string{"at": tc.fieldType})
		if err != nil {
			t.Fatalf("%s %v: %v", tc.operator, tc.value, err)
		}
		matched := MetaFilter(MetaData{"at": {tc.stored: {"doc"}}}, &MetaFilterInput{Conditions: conditions})
		if got := len(matched) == 1; got != tc.want {
			t.Errorf("stored %q (%q) %s %v: match = %v, want %v", tc.stored, tc.fieldType, tc.operator, tc.value, got, tc.want)
		}
	}
}
