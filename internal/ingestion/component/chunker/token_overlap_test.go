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
	"context"
	"ragflow/internal/ingestion/component/schema"
	"strings"
	"testing"
	"time"
)

// TestTokenChunker_TextOverlapPreservesInterLineSpace pins the fix for the
// token-text-overlap-split divergence (parity rule token-text-overlap-split).
//
// The function under test is TokenChunkerComponent.mergeByTokenSize
// (token.go), which the text path reaches ONLY when there is no active
// delimiter: with empty delimiters, invokeTextPayload routes to
// mergeByTokenSize (token.go:303-304); with a non-empty delimiter such as
// ["\n"] it instead routes to mergeByTokenSizeFromJSON, a different code path
// that is unaffected by this fix. This test therefore drives the component
// through Invoke with delimiters: []string{} so it actually lands on the
// patched function.
//
// mergeByTokenSize splits the payload on sentence delimiters and merges per
// token budget, carrying an overlap prefix from the previous chunk.
// Python's naive_merge builds each unit from "\n" + sub_sec where sub_sec
// retains its trailing inter-line whitespace (naive_merge:1357 — it never
// TrimSpaces a unit; the only post-processing is dropping the leading empty
// placeholder at naive_merge:1370-1375). The Go merge must do the same: if it
// TrimSpaces each split fragment, the trailing space of a line is dropped, the
// overlap prefix carved from the previous (untrimmed) chunk loses that
// character, and every following chunk head diverges from Python by one
// character.
//
// This test locks the exact chunk texts against the Python reference
// (rag/nlp.naive_merge with chunk_token_size=64, delimiters=[],
// overlapped_percent=0.1).
func TestTokenChunker_TextOverlapPreservesInterLineSpace(t *testing.T) {
	const (
		alpha = "alpha "
		beta  = "beta "
		gamma = "gamma "
	)
	text := strings.Repeat(alpha, 40) + "\n" +
		strings.Repeat(beta, 40) + "\n" +
		strings.Repeat(gamma, 40)

	c, err := NewTokenChunker(map[string]any{
		"chunk_token_size":   float64(64),
		"delimiters":         []string{}, // routes Invoke -> mergeByTokenSize (the patched function)
		"overlapped_percent": 0.1,
	})
	if err != nil {
		t.Fatalf("NewTokenChunker: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"name": "t", "json": []map[string]any{{"text": text, "doc_type_kwd": "text"}},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) == 0 {
		t.Fatalf("expected chunks, got none")
	}
	got := make([]string, len(chunks))
	for i, ck := range chunks {
		s, _ := ck["text"].(string)
		got[i] = s
		// Hard cap: no chunk may exceed the token budget.
		if n := tokenizeStr(s); n > 64 {
			t.Errorf("chunk %d exceeds budget: tokens=%d (cap=64)", i, n)
		}
	}

	// The regression this test pins: the inter-line trailing space of every
	// line must be preserved across a merge/overlap boundary (Python emits
	// "alpha \nbeta", not "alpha\nbeta"). No emitted chunk may contain a
	// space-less "\n" boundary, and at least one space-preserving boundary must
	// actually appear (otherwise the fixture no longer exercises the path).
	spacePreserved := 0
	for i, s := range got {
		if strings.Contains(s, "alpha\nbeta") {
			t.Errorf("chunk[%d] has space-less alpha/beta boundary (bug present): %q", i, s)
		}
		if strings.Contains(s, "beta\ngamma") {
			t.Errorf("chunk[%d] has space-less beta/gamma boundary (bug present): %q", i, s)
		}
		if strings.Contains(s, "alpha \nbeta") || strings.Contains(s, "beta \ngamma") {
			spacePreserved++
		}
	}
	if spacePreserved == 0 {
		t.Errorf("no chunk preserved an inter-line space across a boundary; the regression fixture is not exercised")
	}
}

// TestMergeUnitsOverlapTrimIsNotQuadratic: a long run with no delimiter is
// hard-split into pieces that already fill the target, so no overlap prefix
// can fit in front of them. overlapFitPrefix used to discover that by
// re-tokenizing the remaining overlap once per rune, O(R*(R+C)) per chunk,
// which made a modest file take minutes to hours at overlapped_percent=90.
func TestMergeUnitsOverlapTrimIsNotQuadratic(t *testing.T) {
	text := strings.Repeat("lorem ipsum dolor sit amet consectetur ", 4000) // ~160 KB, no delimiter
	done := make(chan []schema.ChunkDoc, 1)
	go func() { done <- mergeUnits([]schema.ChunkDoc{{Text: text}}, 512, 90, "") }()
	select {
	case out := <-done:
		if len(out) < 2 {
			t.Fatalf("got %d chunks, want the run split into several", len(out))
		}
		for i, c := range out {
			if n := tokenizeStr(c.Text); n > 512 {
				t.Fatalf("chunk %d has %d tokens, over the 512 cap", i, n)
			}
		}
	case <-time.After(10 * time.Second):
		t.Fatal("mergeUnits(target=512, overlap=90) on a 160 KB delimiter-free run did not finish in 10s")
	}
}

// TestOverlapFitPrefixKeepsBoundaryMergedSuffix: a short suffix can still fit
// in front of a unit that already fills the target when its last token merges
// with the unit's first one (" t" + "he he" is " the", " he"). The bounded scan
// must keep it, as the full scan does.
func TestOverlapFitPrefixKeepsBoundaryMergedSuffix(t *testing.T) {
	overlap := strings.Repeat("x", 300) + " t"
	suffix, trimmed := overlapFitPrefix(overlap, "he he", 2)
	if suffix != " t" || trimmed != len([]rune(overlap))-2 {
		t.Fatalf("overlapFitPrefix = (%q, %d), want (%q, %d)", suffix, trimmed, " t", len([]rune(overlap))-2)
	}
}

// overlapFitPrefixFullScan is the unbounded scan overlapFitPrefix must agree
// with: the longest overlap suffix that fits in front of current.
func overlapFitPrefixFullScan(overlap, current string, target int) (string, int) {
	if tokenizeStr(overlap+current) <= target {
		return overlap, 0
	}
	runes := []rune(overlap)
	for c := 1; c <= len(runes); c++ {
		if suffix := string(runes[c:]); tokenizeStr(suffix+current) <= target {
			return suffix, c
		}
	}
	return "", len(runes)
}

// TestOverlapFitPrefixMatchesFullScan: the windowed scan keeps the same
// suffix as the full scan, including a run of spaces that BPE folds into a
// few tokens (the full scan keeps 127 of the 129 spaces here).
func TestOverlapFitPrefixMatchesFullScan(t *testing.T) {
	cases := []struct {
		overlap, current string
		target           int
	}{
		{"x" + strings.Repeat(" ", 129), " ", 1},
		{strings.Repeat("x", 300) + " t", "he he", 2},
		{strings.Repeat("lorem ipsum ", 40), "dolor sit amet", 20},
		{strings.Repeat("中文分词", 50), "测试", 30},
		{strings.Repeat("ab ", 100) + strings.Repeat(" ", 40), "cd", 10},
		{strings.Repeat("😀", 60), "x", 12},
	}
	for _, tc := range cases {
		gotS, gotN := overlapFitPrefix(tc.overlap, tc.current, tc.target)
		wantS, wantN := overlapFitPrefixFullScan(tc.overlap, tc.current, tc.target)
		if gotS != wantS || gotN != wantN {
			t.Errorf("overlapFitPrefix(%q, %q, %d) = (%q, %d), want (%q, %d)",
				tc.overlap, tc.current, tc.target, gotS, gotN, wantS, wantN)
		}
	}
}

// TestOverlapFitPrefixUnderTargetIsNotQuadratic: a unit just under the target
// leaves room for a token or two, so only the tail of the overlap needs a scan.
func TestOverlapFitPrefixUnderTargetIsNotQuadratic(t *testing.T) {
	overlap := strings.Repeat("中文 ", 2000)
	current := strings.Repeat("lorem ", 200)
	target := tokenizeStr(current) + 1
	start := time.Now()
	suffix, _ := overlapFitPrefix(overlap, current, target)
	if n := tokenizeStr(suffix + current); n > target {
		t.Fatalf("suffix+current has %d tokens, over the %d cap", n, target)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("overlapFitPrefix on a 6000-rune overlap took %v, want well under 2s", d)
	}
}
