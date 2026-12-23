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

package reduction

import "testing"

// TestTruncateToolResultCharacterization pins the current contract:
// non-positive maxLen and already-fitting inputs are returned untouched;
// otherwise the value is cut at a maxLen-rune boundary and a byte-count
// suffix is appended.
func TestTruncateToolResultCharacterization(t *testing.T) {
	cases := []struct {
		name string
		s    string
		max  int
		want string
	}{
		{"empty", "", 5, ""},
		{"non-positive max returns whole input", "abcdef", 0, "abcdef"},
		{"negative max returns whole input", "abcdef", -1, "abcdef"},
		{"within budget", "hello", 10, "hello"},
		{"exact budget", "abcde", 5, "abcde"},
		{"ascii truncation", "hello world", 5, "hello\n...(truncated 6 bytes)"},
		{"rune boundary", "日本語のテキスト", 3, "日本語\n...(truncated 15 bytes)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TruncateToolResult(tc.s, tc.max); got != tc.want {
				t.Fatalf("TruncateToolResult(%q, %d) = %q, want %q", tc.s, tc.max, got, tc.want)
			}
		})
	}
}
