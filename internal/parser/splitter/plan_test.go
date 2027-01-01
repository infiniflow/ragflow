// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package splitter

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeTitle_TruncatesOnRuneBoundary(t *testing.T) {
	title := strings.Repeat("目录", 30) // 60 CJK runes, 180 bytes
	got := sanitizeTitle(title)
	if !utf8.ValidString(got) {
		t.Fatalf("sanitizeTitle produced invalid UTF-8: %q", got)
	}
	if len(got) > 40 {
		t.Fatalf("expected at most 40 bytes, got %d: %q", len(got), got)
	}
	if want := strings.Repeat("目录", 6) + "目"; got != want { // 13 runes = 39 bytes, fits in 40; the next rune would exceed
		t.Fatalf("unexpected truncation result: got %q (%d bytes), want %q", got, len(got), want)
	}
}

func TestSanitizeTitle_ASCIIBehaviorUnchanged(t *testing.T) {
	title := strings.Repeat("a", 50)
	got := sanitizeTitle(title)
	if got != strings.Repeat("a", 40) {
		t.Fatalf("expected 40 ASCII chars, got %d: %q", len(got), got)
	}
}

func TestSanitizeTitle_ShortAndSanitized(t *testing.T) {
	cases := map[string]string{
		"hello":           "hello",
		`a/b\c:d*e?f"g<h>`: "a b c d e f g h",
		"":                "",
	}
	for in, want := range cases {
		if got := sanitizeTitle(in); got != want {
			t.Fatalf("sanitizeTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
