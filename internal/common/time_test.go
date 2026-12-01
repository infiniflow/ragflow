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

import (
	"testing"
	"time"
)

func TestParseISO8601WithoutSeconds(t *testing.T) {
	tests := []struct {
		in   string
		want time.Time
	}{
		{"2024-03-05T14:30", time.Date(2024, 3, 5, 14, 30, 0, 0, time.Local)},
		{"2024-03-05T14:30Z", time.Date(2024, 3, 5, 14, 30, 0, 0, time.UTC)},
		{"2024-03-05T14:30+08:00", time.Date(2024, 3, 5, 6, 30, 0, 0, time.UTC)},
	}
	for _, tt := range tests {
		got, err := ParseISO8601(tt.in)
		if err != nil {
			t.Fatalf("ParseISO8601(%q) error: %v", tt.in, err)
		}
		if !got.Equal(tt.want) {
			t.Fatalf("ParseISO8601(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}
