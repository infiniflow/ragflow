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

package tokenizer

// Unit tests for the Viterbi rules that the shipped bge-m3 vocabulary cannot
// exercise: it has no byte-fallback pieces, so the "<0xXX>" path and the
// unknown-run rule are only reachable with a synthetic vocabulary.
//
// These are behaviour pins, not tuning aids: a run of characters with no piece
// must bill as ONE token (not one per character), and with byte fallback it must
// bill as one piece per byte.

import (
	"testing"
)

// testByteVocab builds a small vocabulary over "▁a", "▁b" plus the byte pieces
// for U+1F600's bytes, with the unk piece last in the score table.
func testByteVocab(t *testing.T, byteFallback bool) *spmVocab {
	t.Helper()
	keys := []string{"▁a", "▁b", "<0xF0>", "<0x9F>", "<0x98>", "<0x80>"}
	ids := []int32{0, 1, 2, 3, 4, 5}
	scores := []float32{-1, -1.5, -3, -3, -3, -3, -20} // index 6 is <unk>
	byteByValue := [256]int32{}
	for i := range byteByValue {
		byteByValue[i] = -1
	}
	for b, id := range map[byte]int32{0xF0: 2, 0x9F: 3, 0x98: 4, 0x80: 5} {
		byteByValue[b] = id
	}
	vocab, err := newSPMVocab(keys, ids, scores, -20, 6, &byteByValue, byteFallback)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return vocab
}

func TestSPMVocabCountsAndIDs(t *testing.T) {
	vocab := testByteVocab(t, false)
	cases := []struct {
		text string
		ids  []int32
	}{
		{"▁a", []int32{0}},
		// "b" on its own is not a piece: after "▁a" it is an unknown run.
		{"▁ab", []int32{0, 6}},
		{"▁b▁a", []int32{1, 0}},
	}
	for _, tc := range cases {
		if got, want := vocab.Count(tc.text), len(tc.ids); got != want {
			t.Fatalf("%q: count want %d, got %d", tc.text, want, got)
		}
		got := vocab.TokenIDs(tc.text)
		if len(got) != len(tc.ids) {
			t.Fatalf("%q: ids want %v, got %v", tc.text, tc.ids, got)
		}
		for i := range got {
			if got[i] != tc.ids[i] {
				t.Fatalf("%q: id %d want %d, got %d", tc.text, i, tc.ids[i], got[i])
			}
		}
	}
}

// TestSPMVocabUnknownRunIsOneToken pins the rule the fuzz corpus found: the
// reference tokenizer fuses a run of characters with no piece into one token.
func TestSPMVocabUnknownRunIsOneToken(t *testing.T) {
	vocab := testByteVocab(t, false)
	const emoji = "\U0001F600" // no piece for it in this vocabulary
	if got, want := vocab.Count(emoji+emoji), 1; got != want {
		t.Fatalf("run of unknowns: want %d token, got %d", want, got)
	}
	if got, want := vocab.Count("▁a"+emoji+emoji), 2; got != want {
		t.Fatalf("piece then run: want %d tokens, got %d", want, got)
	}
	ids := vocab.TokenIDs("▁a" + emoji)
	if want := []int32{0, 6}; len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Fatalf("piece then unknown: want %v, got %v", want, ids)
	}
}

// TestSPMVocabByteFallbackBillsEveryByte pins the byte-fallback rule: without a
// piece, each byte of the run becomes its own "<0xXX>" piece, in order.
func TestSPMVocabByteFallbackBillsEveryByte(t *testing.T) {
	vocab := testByteVocab(t, true)
	const emoji = "\U0001F600"
	if got, want := vocab.Count(emoji), 4; got != want {
		t.Fatalf("byte fallback: want %d tokens, got %d", want, got)
	}
	ids := vocab.TokenIDs("▁a" + emoji)
	want := []int32{0, 2, 3, 4, 5}
	if len(ids) != len(want) {
		t.Fatalf("byte fallback ids: want %v, got %v", want, ids)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("byte fallback ids: want %v, got %v", want, ids)
		}
	}
}

// TestSPMVocabRejectsBadInput keeps the validation errors from turning into a
// vocabulary that silently segments with a wrong score table.
func TestSPMVocabRejectsBadInput(t *testing.T) {
	scores := []float32{-1}
	if _, err := newSPMVocab(nil, nil, scores, 0, -1, nil, false); err == nil {
		t.Fatal("expected an error for an empty vocabulary")
	}
	if _, err := newSPMVocab([]string{"a"}, []int32{3}, scores, 0, -1, nil, false); err == nil {
		t.Fatal("expected an error for a piece id outside the score table")
	}
}

func TestSPMVocabNULBytesDoNotMatchPieces(t *testing.T) {
	vocab := testByteVocab(t, false)
	if vocab.hasPieceAt("\x00\x00▁a", 0) {
		t.Fatal("hasPieceAt reported a piece starting at NUL")
	}
	cases := []struct {
		text string
		want []int32
	}{
		{"\x00\x00▁a", []int32{6, 0}},
		{"\x00▁a", []int32{6, 0}},
		{"▁a\x00\x00▁b", []int32{0, 6, 1}},
	}
	for _, tc := range cases {
		got := vocab.TokenIDs(tc.text)
		if len(got) != len(tc.want) {
			t.Fatalf("%q: ids want %v, got %v", tc.text, tc.want, got)
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Fatalf("%q: id %d want %d, got %d (all=%v)", tc.text, i, tc.want[i], got[i], got)
			}
		}
		if cnt := vocab.Count(tc.text); cnt != len(tc.want) {
			t.Fatalf("%q: count want %d, got %d", tc.text, len(tc.want), cnt)
		}
	}
}
