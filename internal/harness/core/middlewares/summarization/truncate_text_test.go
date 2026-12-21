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

package summarization

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateText(t *testing.T) {
	if got := truncateText("hello", 10); got != "hello" {
		t.Fatalf("short string changed: %q", got)
	}
	if got := truncateText("hello world", 5); got != "hello..." {
		t.Fatalf("ascii truncation: got %q want %q", got, "hello...")
	}

	// A byte slice at maxLen would split a multi-byte rune and produce
	// invalid UTF-8; truncating on a rune boundary must not.
	got := truncateText("日本語のテキスト", 3)
	if !utf8.ValidString(strings.TrimSuffix(got, "...")) {
		t.Fatalf("result is not valid UTF-8: %q", got)
	}
	if got != "日本語..." {
		t.Fatalf("got %q want %q", got, "日本語...")
	}

	// Byte length exceeds maxLen but rune count does not: the rune guard must
	// keep the whole string rather than appending an ellipsis.
	if got := truncateText("日本語", 4); got != "日本語" {
		t.Fatalf("rune-guard case: got %q want %q", got, "日本語")
	}
}
