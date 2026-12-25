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

package chunker

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// byteTrimStub reproduces tokenizer.TrimContentToTokenLimit's encoder-missing
// fallback (UTF-8-safe byte-length trim) verbatim, minus the global encoder
// lookup. Swapping it into the trimToTokenLimit seam pins the byte loop
// deterministically: no global tiktoken state is touched, so the test is
// order-independent in full-package runs (tiktoken-go caches the loaded
// encoding in a package-level map that no reset can evict).
func byteTrimStub(s string, limit int) string {
	if limit < 0 {
		limit = 0
	}
	if limit <= 0 {
		return ""
	}
	b := []byte(s)
	if len(b) <= limit {
		return s
	}
	for limit > 0 && !utf8.Valid(b[:limit]) {
		limit--
	}
	return string(b[:limit])
}

// deadEncodeStub reports the encoder as unavailable, the same degraded world
// production hits when InitCL100KEncoder failed, without touching any global
// tiktoken state.
func deadEncodeStub(string) ([]int, bool) { return nil, false }

// TestHardSplitPiece_EncoderMissingFallback pins the encoder-missing fallback
// path of hardSplitPiece. With the encoder unavailable, the token-space walk
// is skipped and the byte loop drives off trimToTokenLimit, which falls back
// to a UTF-8-safe byte-length trim. The pre-optimization loop guard
// (tokenizeStr(rest) > target) never fired in that state, so the whole
// over-limit remainder was emitted as ONE piece; the current loop drives off
// the trim result and keeps emitting bounded pieces instead — strictly more
// correct, and the behavior this test locks in so the fallback stays a
// first-class, tested path.
func TestHardSplitPiece_EncoderMissingFallback(t *testing.T) {
	origEncode, origTrim := encodeTokens, trimToTokenLimit
	encodeTokens, trimToTokenLimit = deadEncodeStub, byteTrimStub
	t.Cleanup(func() { encodeTokens, trimToTokenLimit = origEncode, origTrim })

	// Pure ASCII+CJK text with no @@...## tags: the byte loop's
	// adjustCutPastTag extends a cut past a tag when tokenizeStr(head) <=
	// target, which a dead encoder makes always true and would swallow the
	// byte-bounded shape under test.
	text := hardSplitBenchText()
	const target = 64

	got := hardSplitPiece(text, "", target)

	// The fallback must emit bounded pieces, not one giant remainder (the old
	// guard-never-fires behavior).
	if len(got) < 2 {
		t.Fatalf("encoder-missing fallback produced %d piece(s); want bounded pieces (>1)", len(got))
	}
	// Lossless: the pieces concatenate back to the input exactly, each within
	// the byte budget and valid UTF-8 (the byte-trim fallback's guarantees).
	var sb strings.Builder
	for i, p := range got {
		if len(p.Text) > target {
			t.Fatalf("piece %d is %d bytes; byte-trim fallback must keep pieces <= %d bytes", i, len(p.Text), target)
		}
		if !utf8.ValidString(p.Text) {
			t.Fatalf("piece %d is not valid UTF-8", i)
		}
		sb.WriteString(p.Text)
	}
	if sb.String() != text {
		t.Fatalf("pieces do not concatenate back to the input (got %d bytes, want %d)", sb.Len(), len(text))
	}
}
