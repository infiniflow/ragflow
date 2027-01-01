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

// Tests for the double-array trie.
//
// The trie is checked against a naive map trie, because a lookup structure that
// is merely "close" is worse than useless here: a missed prefix drops a
// candidate segmentation, which changes the token count and therefore whether a
// request fits the model's window. The real XLM-R vocabulary is checked the same
// way when the asset is present, which is what keeps the compact encoding
// (label + base in one word, no check array) honest.

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"testing"
)

// naivelyIndexed is the reference: one map per node, the shape this trie
// replaced. It is only used by tests.
type naivelyIndexed struct {
	nodes []naiveNode
}

type naiveNode struct {
	next  map[byte]int32
	value int32
}

func newNaiveTrie(keys []string, values []int32) *naivelyIndexed {
	t := &naivelyIndexed{nodes: []naiveNode{{next: map[byte]int32{}, value: -1}}}
	for i, key := range keys {
		node := int32(0)
		for j := 0; j < len(key); j++ {
			next, ok := t.nodes[node].next[key[j]]
			if !ok {
				t.nodes = append(t.nodes, naiveNode{next: map[byte]int32{}, value: -1})
				next = int32(len(t.nodes) - 1)
				t.nodes[node].next[key[j]] = next
			}
			node = next
		}
		t.nodes[node].value = values[i]
	}
	return t
}

// matches returns every (end, value) for pieces starting at i, ascending by end.
func (t *naivelyIndexed) matches(s string, i int) [][2]int32 {
	var out [][2]int32
	node := int32(0)
	for j := i; j < len(s); j++ {
		next, ok := t.nodes[node].next[s[j]]
		if !ok {
			break
		}
		node = next
		if v := t.nodes[node].value; v >= 0 {
			out = append(out, [2]int32{int32(j + 1), v})
		}
	}
	return out
}

func daMatches(t *daTrie, s string, i int) [][2]int32 {
	var out [][2]int32
	node := uint32(0)
	for j := i; j < len(s); j++ {
		next, ok := t.child(node, s[j])
		if !ok {
			break
		}
		node = next
		if v, ok := t.value(node); ok {
			out = append(out, [2]int32{int32(j + 1), v})
		}
	}
	return out
}

func sameMatches(t *testing.T, want, got [][2]int32) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("match count: want %v, got %v", want, got)
	}
	for i := range want {
		if want[i] != got[i] {
			t.Fatalf("match %d: want %v, got %v (all: want %v, got %v)", i, want[i], got[i], want, got)
		}
	}
}

// daTestKeys is a vocabulary with the shapes that break a compact encoding:
// shared prefixes, a key that is a prefix of another, every byte value, and
// multibyte UTF-8.
func daTestKeys() []string {
	keys := []string{"a", "ab", "abc", "abcd", "b", "ba", "d", "da", "▁the", "▁they", "▁their", "中", "中文", "中文分"}
	for b := 1; b < 256; b++ {
		keys = append(keys, fmt.Sprintf("k%c%s", byte(b), strings.Repeat("x", b%5)))
	}
	return keys
}

func TestDATrieMatchesNaiveTrie(t *testing.T) {
	keys := daTestKeys()
	sort.Strings(keys)
	values := make([]int32, len(keys))
	for i := range values {
		values[i] = int32(i)
	}
	trie, err := newDATrie(keys, values)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	naive := newNaiveTrie(keys, values)

	texts := []string{
		strings.Join(keys, ""),
		"▁they are ▁their ▁the abc abcd b da 中文分词",
		strings.Repeat("k\x01x", 8),
		"",
	}
	for _, text := range texts {
		for i := 0; i <= len(text); i++ {
			sameMatches(t, naive.matches(text, i), daMatches(trie, text, i))
		}
	}
	for _, key := range keys {
		node := uint32(0)
		for j := 0; j < len(key); j++ {
			next, ok := trie.child(node, key[j])
			if !ok {
				t.Fatalf("key %q: transition on byte %d failed", key, j)
			}
			node = next
		}
		if _, ok := trie.value(node); !ok {
			t.Fatalf("key %q has no terminal value", key)
		}
	}
	if n := trie.Len(); n >= 1<<20 {
		t.Fatalf("trie over %d keys took %d slots", len(keys), n)
	}
}

func TestDATrieDuplicatesKeepFirstValue(t *testing.T) {
	trie, err := newDATrie([]string{"dup", "other", "dup"}, []int32{7, 8, 9})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	node := uint32(0)
	for j := 0; j < len("dup"); j++ {
		next, ok := trie.child(node, "dup"[j])
		if !ok {
			t.Fatalf("transition %d failed", j)
		}
		node = next
	}
	if v, ok := trie.value(node); !ok || v != 7 {
		t.Fatalf("duplicate key value: want 7, got %d (ok=%v)", v, ok)
	}
}

func TestDATrieRejectsUnusableKeys(t *testing.T) {
	cases := map[string]struct {
		keys   []string
		values []int32
	}{
		"no keys":      {keys: nil, values: nil},
		"empty key":    {keys: []string{""}, values: []int32{0}},
		"NUL key":      {keys: []string{"a\x00b"}, values: []int32{0}},
		"count differ": {keys: []string{"a"}, values: []int32{0, 1}},
	}
	for name, tc := range cases {
		if _, err := newDATrie(tc.keys, tc.values); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
}

func TestDATrieRejectsNULTransitions(t *testing.T) {
	keys := []string{"a", "ab", "▁a", "▁b"}
	values := []int32{0, 1, 2, 3}
	trie, err := newDATrie(keys, values)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	naive := newNaiveTrie(keys, values)

	if next, ok := trie.child(0, 0); ok {
		t.Fatalf("child(0, 0) = (%d, true), want false", next)
	}
	nodeA, ok := trie.child(0, 'a')
	if !ok {
		t.Fatalf("child(0, 'a') failed")
	}
	if next, ok := trie.child(nodeA, 0); ok {
		t.Fatalf("child(nodeA, 0) = (%d, true), want false", next)
	}

	for _, text := range []string{"\x00a", "\x00\x00a", "\x00\x00▁a", "a\x00\x00b", "▁a\x00\x00▁b"} {
		for i := 0; i <= len(text); i++ {
			sameMatches(t, naive.matches(text, i), daMatches(trie, text, i))
		}
	}
}

// TestDATrieRandomLookups fuzzes the structure with random keys and random text
// over the same alphabet, which is what exercises the slot-reuse logic (a wrong
// base/child pairing shows up as a spurious or missing match).
func TestDATrieRandomLookups(t *testing.T) {
	rng := rand.New(rand.NewSource(20261119))
	alphabet := []byte("abcdefg▁中")
	keys := make([]string, 0, 2000)
	seen := map[string]bool{}
	for len(keys) < 2000 {
		n := 1 + rng.Intn(5)
		key := make([]byte, n)
		for i := range key {
			key[i] = alphabet[rng.Intn(len(alphabet))]
		}
		if seen[string(key)] {
			continue
		}
		seen[string(key)] = true
		keys = append(keys, string(key))
	}
	values := make([]int32, len(keys))
	for i := range values {
		values[i] = int32(i)
	}
	trie, err := newDATrie(keys, values)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	naive := newNaiveTrie(keys, values)

	for round := 0; round < 200; round++ {
		text := make([]byte, 40)
		for i := range text {
			text[i] = alphabet[rng.Intn(len(alphabet))]
		}
		for i := 0; i <= len(text); i++ {
			sameMatches(t, naive.matches(string(text), i), daMatches(trie, string(text), i))
		}
	}
}

// xlmrPieceKeys returns the segmentable pieces of the loaded XLM-R vocabulary.
func xlmrPieceKeys(tb testing.TB) ([]string, []int32) {
	tb.Helper()
	counter, ok := CounterByID(CounterXLMRSentence)
	if !ok {
		tb.Skip("xlmr-spm asset not present in this environment")
	}
	spm, ok := counter.(*sentencePieceCounter)
	if !ok {
		tb.Fatalf("xlmr-spm counter has unexpected type %T", counter)
	}
	keys := make([]string, 0, len(spm.model.pieces))
	ids := make([]int32, 0, len(spm.model.pieces))
	for i := range spm.model.pieces {
		p := &spm.model.pieces[i]
		if p.typ == spmTypeControl || p.typ == spmTypeUnknown || p.typ == spmTypeUnused {
			continue
		}
		keys = append(keys, p.text)
		ids = append(ids, int32(i))
	}
	return keys, ids
}

// TestDATrieMatchesNaiveTrieOnXLMRSentences walks the real vocabulary and the
// texts the counter is actually asked about, at every byte offset.
func TestDATrieMatchesNaiveTrieOnXLMRSentences(t *testing.T) {
	keys, ids := xlmrPieceKeys(t)
	trie, err := newDATrie(keys, ids)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	naive := newNaiveTrie(keys, ids)
	for name, text := range propertyCorpus() {
		for i := 0; i <= len(text); i++ {
			want := naive.matches(text, i)
			got := daMatches(trie, text, i)
			if len(want) != len(got) {
				t.Fatalf("%s at byte %d: want %d matches, got %d", name, i, len(want), len(got))
			}
			for k := range want {
				if want[k] != got[k] {
					t.Fatalf("%s at byte %d: match %d want %v, got %v", name, i, k, want[k], got[k])
				}
			}
		}
	}
}

// BenchmarkDATrieBuildXLMRSentences measures the construction the counter pays at
// load time; keeping it linear is what makes a compact packing affordable.
func BenchmarkDATrieBuildXLMRSentences(b *testing.B) {
	keys, ids := xlmrPieceKeys(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := newDATrie(keys, ids); err != nil {
			b.Fatalf("build: %v", err)
		}
	}
}
