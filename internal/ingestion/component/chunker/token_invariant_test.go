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

	"ragflow/internal/ingestion/component/schema"
)

// tagSlackTokens bounds how far past target a piece may legitimately go when a
// leading @@...## coordinate tag is swallowed whole instead of split: the
// extension past the closing "##" adds at most the tag's own tokens (corpus
// tags measure <= 6).
const tagSlackTokens = 16

// TestHardSplitPieceInvariants pins the output contract of hardSplitPiece that
// callers rely on. It replaces the retired differential-against-reference
// harness: a second implementation of the same algorithm is a permanent
// maintenance liability, while these invariants hold for any correct
// token-splitting of this shape.
//
//  1. Bounded pieces: every cut lands on an original token boundary and pieces
//     are at most target original tokens (plus the leading-tag-whole
//     extension slack for tag inputs). Re-encoded piece token counts can
//     overshoot only at the two boundary tokens, whose BPE merges depended on
//     now-removed neighbors; the test self-calibrates that overshoot from the
//     longest token in the input instead of hardcoding a vocabulary fact.
//  2. Lossless at the byte level: the pieces concatenate back to the input
//     exactly, and no cut lands inside a multibyte rune: each piece is
//     indexed on its own, so a halved rune would reach the index as U+FFFD.
//  3. Monotone progress: pieces are non-empty and each is a true byte prefix
//     of the not-yet-emitted remainder — the split never revisits or reorders
//     bytes.
//  4. Tags stay whole: every complete @@...## span lies entirely inside one
//     piece — never split across a piece boundary.
func TestHardSplitPieceInvariants(t *testing.T) {
	inputs := []string{ // plain, CJK, coordinate tags, emoji, degenerate
		strings.Repeat("boundary-less run of text with no sentence delimiter ", 60),
		strings.Repeat("中文中文中文无句读", 200),
		strings.Repeat("prelude @@12,34## body @@56,78## tail ", 80),
		strings.Repeat("mid-char🎉emoji🎉run-", 80),
		strings.Repeat("鮨売りの女が酔いつぶれて鮒鮓を食べ", 80),
		strings.Repeat("鮨鮓@@12,34##鮒鱒", 80),
		strings.Repeat("a", 600),
		"single-token",
		"",
		"\n\n\n",
	}
	for _, target := range []int{1, 32, 64, 128, 512} {
		for _, in := range inputs {
			got := hardSplitPiece(in, "", target)
			assertHardSplitInvariants(t, in, target, got)
			assertTagsStayWhole(t, in, target, got)
		}
	}
}

// longestTokenBytes returns the byte length of the longest single token in the
// input, which bounds the re-encode overshoot at a piece's two boundary tokens
// (see invariant 1).
func longestTokenBytes(in string) int {
	longest := 1
	toks, _ := encodeTokens(in)
	for i := range toks {
		longest = max(longest, len(decodeTokens(toks[i:i+1])))
	}
	return longest
}

// assertHardSplitInvariants checks invariants 1 to 3 on the pieces of in.
func assertHardSplitInvariants(t *testing.T, in string, target int, got []schema.ChunkDoc) {
	t.Helper()
	// +2*(longest-1): the piece's first and last tokens were BPE-merged with
	// neighbors outside the slice; re-encoded alone they can decompose into up
	// to that many single-byte tokens each.
	bound := target + 2*(longestTokenBytes(in)-1)
	if strings.Contains(in, "@@") {
		bound += tagSlackTokens
	}

	progress := 0
	for i, p := range got {
		if p.Text == "" {
			t.Fatalf("target=%d in=%d bytes: piece %d is empty", target, len(in), i)
		}
		if !utf8.ValidString(p.Text) {
			t.Fatalf("target=%d in=%d bytes: piece %d cuts a rune in half: %q", target, len(in), i, p.Text)
		}
		if !strings.HasPrefix(in[progress:], p.Text) {
			t.Fatalf("target=%d in=%d bytes: piece %d is not a prefix of the remainder (monotone progress broken)", target, len(in), i)
		}
		progress += len(p.Text)
		if n := tokenizeStr(p.Text); n > bound {
			t.Fatalf("target=%d in=%d bytes: piece %d has %d tokens; bound is %d", target, len(in), i, n, bound)
		}
	}
	// Every piece is a prefix of the remainder, so covering all bytes means the
	// pieces concatenate back to the input.
	if progress != len(in) {
		t.Fatalf("target=%d in=%d bytes: pieces do not reproduce input (%d != %d bytes)",
			target, len(in), progress, len(in))
	}
}

// assertTagsStayWhole checks invariant 4: every complete @@...## span of in
// sits inside a single piece. It scans for tags itself instead of calling
// findTagSpans, so a bug there cannot hide a split tag.
func assertTagsStayWhole(t *testing.T, in string, target int, got []schema.ChunkDoc) {
	t.Helper()
	for i := 0; i < len(in); {
		sRel := strings.Index(in[i:], "@@")
		if sRel < 0 {
			break
		}
		s := i + sRel
		eRel := strings.Index(in[s+2:], "##")
		if eRel < 0 {
			break
		}
		e := s + 2 + eRel + 2
		if !insideOnePiece(got, s, e) {
			t.Fatalf("target=%d in=%d bytes: tag span [%d,%d) is split across pieces", target, len(in), s, e)
		}
		i = e
	}
}

// insideOnePiece reports whether bytes [s, e) of the input lie in one piece.
func insideOnePiece(pieces []schema.ChunkDoc, s, e int) bool {
	pos := 0
	for _, p := range pieces {
		if pos <= s && e <= pos+len(p.Text) {
			return true
		}
		pos += len(p.Text)
	}
	return false
}
