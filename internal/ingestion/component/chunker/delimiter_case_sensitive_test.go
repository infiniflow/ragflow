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

// Regression tests for case-sensitive delimiter parsing (#17384 / PR #17386).
//
// Locks Go parity with the Python fix that dropped re.I from get_delimiters
// and parser_txt. Delimiter matching must preserve letter casing:
//
//   - bare "a" matches only "a", not "A"
//   - backtick-wrapped "`end`" matches only "end", not "End"/"END"/etc.
//
// Go's regexp package is case-sensitive by default; these tests guard against
// a future (?i) flag or case-folding change creeping into the delimiter path.

package chunker

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/chunk"
)

func getDelimiters(delimiters string) string {
	// Mirror the live path: backtick-wrapped entries contribute their inner
	// content (see chunk.CompileDelimiterPatternList).
	p := chunk.CompileDelimiterPatternList([]string{delimiters}, true)
	if p == nil {
		return ""
	}
	return p.String()
}

func TestGetDelimiters_BareCharAReturnsLiteralPattern(t *testing.T) {
	// Bare-char delimiter "a" must produce the pattern "a", not "a|A".
	if got, want := getDelimiters("a"), "a"; got != want {
		t.Fatalf("getDelimiters(%q) = %q, want %q", "a", got, want)
	}
}

func TestGetDelimiters_BareCharAUpperReturnsLiteralPattern(t *testing.T) {
	if got, want := getDelimiters("A"), "A"; got != want {
		t.Fatalf("getDelimiters(%q) = %q, want %q", "A", got, want)
	}
}

func TestGetDelimiters_BacktickEndReturnsExactToken(t *testing.T) {
	// Backtick-wrapped delimiter must preserve the captured group verbatim.
	if got, want := getDelimiters("`end`"), "end"; got != want {
		t.Fatalf("getDelimiters(%q) = %q, want %q", "`end`", got, want)
	}
}

func TestGetDelimiters_PatternSplitsCaseSensitively(t *testing.T) {
	// The pattern returned by getDelimiters must split case-sensitively.
	pat := getDelimiters("a")
	re := regexp.MustCompile("(" + pat + ")")
	// Only the lowercase 'a' splits; uppercase 'A' is preserved intact.
	got := splitKeepingCapture("AaBb", re)
	want := []string{"A", "a", "Bb"}
	if len(got) != len(want) {
		t.Fatalf("split = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("split[%d] = %q, want %q (full=%#v)", i, got[i], want[i], got)
		}
	}
}

// splitKeepingCapture mirrors Python re.split("("+pat+")", text):
// returns [text, delim, text, delim, ...] including empty leading/trailing.
func splitKeepingCapture(text string, re *regexp.Regexp) []string {
	idxs := re.FindAllStringIndex(text, -1)
	if len(idxs) == 0 {
		return []string{text}
	}
	var out []string
	cursor := 0
	for _, idx := range idxs {
		start, end := idx[0], idx[1]
		out = append(out, text[cursor:start])
		out = append(out, text[start:end])
		cursor = end
	}
	out = append(out, text[cursor:])
	return out
}

func TestCompileDelimPattern_BacktickEndIsCaseSensitive(t *testing.T) {
	p := compileDelimPattern([]string{"`end`"})
	if p == nil {
		t.Fatal("compileDelimPattern(`end`) returned nil")
	}
	if p.MatchString("End") || p.MatchString("END") || p.MatchString("eNd") {
		t.Fatalf("pattern %q must not match case variants of end", p.String())
	}
	if !p.MatchString("end") {
		t.Fatalf("pattern %q must match exact lowercase end", p.String())
	}
	// Pattern string itself must not carry a case-insensitive flag.
	if strings.HasPrefix(p.String(), "(?i)") || strings.Contains(p.String(), "(?i)") {
		t.Fatalf("compileDelimPattern must not emit (?i); got %q", p.String())
	}
}

func TestCompileDelimPattern_BareCharIsActivePattern(t *testing.T) {
	// Plain (bare) delimiters ARE compiled into an active pattern (#17723
	// fix): they split the payload into paragraphs that are then merged by
	// token size. Only when no entry yields a pattern does compileDelimPattern
	// return nil.
	if p := compileDelimPattern([]string{"a"}); p == nil {
		t.Fatalf("compileDelimPattern([a]) = nil, want active pattern")
	}
	// Empty / all-empty entries still yield nil.
	if p := compileDelimPattern([]string{""}); p != nil {
		t.Fatalf("compileDelimPattern([\"\"]) = %v, want nil", p)
	}
}

func TestCompileDelimPattern_ExtractsPerEntryIndependently(t *testing.T) {
	// Adjacent entries must not form a cross-boundary backtick pair:
	// "`aa" + "`bb`" must NOT invent an "aa`bb" token. Per-entry extraction
	// compiles "`aa" as its literal content (keepBare only promotes entries
	// with NO backticks at all) and "`bb`" as the inner "bb"; the two are
	// alternated, never concatenated into a single "aa`bb" delimiter.
	p := compileDelimPattern([]string{"`aa", "`bb`"})
	if p == nil {
		t.Fatal("expected pattern from entries")
	}
	// The complete backtick entry "`bb`" is active.
	if !p.MatchString("bb") {
		t.Fatalf("must match token from second entry; pattern=%q", p.String())
	}
	// An incomplete backtick entry "`aa" is compiled as its literal content,
	// not promoted to a bare "aa", so a bare "aa" must not match.
	if p.MatchString("aa") {
		t.Fatalf("incomplete backtick entry must not match a bare token; pattern=%q", p.String())
	}
	// No cross-entry "aa`bb" delimiter was invented.
	if strings.Contains(p.String(), "aa`bb") {
		t.Fatalf("cross-entry backtick token invented; pattern=%q", p.String())
	}

	// Multiple well-formed entries still combine.
	p2 := compileDelimPattern([]string{"`end`", "`foo`"})
	if p2 == nil {
		t.Fatal("expected combined pattern")
	}
	if !p2.MatchString("end") || !p2.MatchString("foo") {
		t.Fatalf("combined pattern %q must match both tokens", p2.String())
	}
}

func TestTokenChunker_BacktickEndSplitsOnlyAtLowercase(t *testing.T) {
	// End-to-end: delimiter-mode with "`end`" must split only at lowercase
	// "end", leaving "End" / "END" intact inside the following segment.
	c, err := NewTokenChunker(map[string]any{
		"delimiter_mode": "delimiter",
		"delimiters":     []string{"`end`"},
	})
	if err != nil {
		t.Fatalf("NewTokenChunker: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"name": "doc.txt",
		"json": []map[string]any{{"text": "the end and End and END come", "doc_type_kwd": "text"}},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	got := make([]string, 0, len(chunks))
	for _, ck := range chunks {
		text, _ := ck["text"].(string)
		text = strings.TrimSpace(text)
		if text != "" {
			got = append(got, text)
		}
	}
	// The custom (backtick) delimiter "end" is DROPPED (Python-compatible),
	// so only the lowercase "end" matches and "End"/"END" stay intact inside
	// the second segment. After trimming, the two segments are "the" and
	// "and End and END come".
	want := []string{"the", "and End and END come"}
	if len(got) != len(want) {
		t.Fatalf("chunks = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("chunk[%d] = %q, want %q (full=%#v)", i, got[i], want[i], got)
		}
	}
}

func TestTokenChunker_BacktickASplitsOnlyAtLowercase(t *testing.T) {
	c, err := NewTokenChunker(map[string]any{
		"delimiter_mode": "delimiter",
		"delimiters":     []string{"`a`"},
	})
	if err != nil {
		t.Fatalf("NewTokenChunker: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, map[string]any{
		"name": "doc.txt",
		"json": []map[string]any{{"text": "BaAb", "doc_type_kwd": "text"}},
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	got := make([]string, 0, len(chunks))
	for _, ck := range chunks {
		text, _ := ck["text"].(string)
		text = strings.TrimSpace(text)
		if text != "" {
			got = append(got, text)
		}
	}
	// The custom (backtick) delimiter "a" is DROPPED (Python-compatible), so
	// "BaAb" splits into "B" + "Ab".
	want := []string{"B", "Ab"}
	if len(got) != len(want) {
		t.Fatalf("chunks = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("chunk[%d] = %q, want %q (full=%#v)", i, got[i], want[i], got)
		}
	}
}

func TestBacktickDelimiterIsCaseSensitive(t *testing.T) {
	// Extraction and compiled pattern must both preserve letter casing.
	p := chunk.CompileDelimiterPatternList([]string{"`End`"}, true)
	if p == nil {
		t.Fatal("CompileDelimiterPatternList returned nil")
	}
	if !p.MatchString("End") || p.MatchString("end") || p.MatchString("END") {
		t.Fatalf("pattern %q is not case-sensitive", p.String())
	}
	if strings.Contains(p.String(), "(?i)") {
		t.Fatalf("compiled pattern must not carry (?i); got %q", p.String())
	}
}
