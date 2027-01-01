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

package service

import "testing"

// A complete answer is delivered as-is except for citation markers: the
// streaming tail pattern must not trim its own last characters.
func TestStripChannelCitationsKeepsCompleteAnswerText(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"hash suffix", "The language is C#", "The language is C#"},
		{"ref suffix", "Pass the parameter by ref", "Pass the parameter by ref"},
		{"open bracket suffix", "The character class starts with [", "The character class starts with ["},
		{"index syntax", "Use arr[0] to read the first item.", "Use arr[0] to read the first item."},
		{"call result index", "See f()[0] for details.", "See f()[0] for details."},
		{"chained index", "Then a[0][1] is nested.", "Then a[0][1] is nested."},
		{"array literal", "Literal [[1],[2]] stays.", "Literal [[1],[2]] stays."},
		{"spaced array literal", "Literal [[1], [2]] stays.", "Literal [[1], [2]] stays."},
		{"code span brackets", "Use `x = [1]` here.", "Use `x = [1]` here."},
		{"fenced code brackets", "```\nx = [1]\n```\nDone [1].", "```\nx = [1]\n```\nDone ."},
		{"chinese prose citation", "根据文件[ID:3]，决议已通过[3]。", "根据文件，决议已通过。"},
		{"japanese prose citation", "決議は通過した[2]。[ID:2]", "決議は通過した。"},
		{"comma separated citations", "See [1],[2].", "See ,."},
		{"numeric citation", "The answer is 42 [1].", "The answer is 42 ."},
		{"full-width comma citation", "答案是 42，[1]。", "答案是 42，。"},
		{"full-width period citation", "答案是 42。[1]", "答案是 42。"},
		{"full-width question citation", "是这样吗？[1]", "是这样吗？"},
		{"no-break space citation", "The answer is 42\u00a0[1].", "The answer is 42\u00a0."},
		{"narrow no-break space citation", "The answer is 42\u202f[1].", "The answer is 42\u202f."},
		{"ideographic space citation", "The answer is 42\u3000[1].", "The answer is 42\u3000."},
		{"leading numeric citation", "[1] is the first reference.", " is the first reference."},
		{"citation run", "Two cites [1][2] end.", "Two cites  end."},
		{"canonical marker", "Canonical [ID:3] marker.", "Canonical  marker."},
		{"parenthesized marker", "Paren (ID: 4) marker.", "Paren  marker."},
		{"full-width marker", "Full-width 【ID: 5】 marker.", "Full-width  marker."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripChannelCitations(tc.in, false); got != tc.want {
				t.Fatalf("stripChannelCitations(%q, false) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// A streamed snapshot can end in the middle of a marker; hiding that half is
// the only reason the tail pattern exists.
func TestStripChannelCitationsHidesSplitMarkersWhileStreaming(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"split ID marker", "Answer text [ID:8", "Answer text "},
		{"split numeric citation", "Answer text [1", "Answer text "},
		{"split ref marker", "Answer text ref", "Answer text "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripChannelCitations(tc.in, true); got != tc.want {
				t.Fatalf("stripChannelCitations(%q, true) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
