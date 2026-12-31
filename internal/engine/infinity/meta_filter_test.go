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

package infinity

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestSplitJSONParts pins down the quote-aware split. The previous
// implementation only tracked an `inQuote` bool toggled on `'`, so
// double-quoted strings containing commas were split incorrectly and
// single quotes inside double-quoted strings (e.g. apostrophes) were
// also mis-handled.
func TestSplitJSONParts(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "empty",
			in:   "",
			want: nil,
		},
		{
			name: "single_quoted_basic",
			in:   `'a', 'b', 'c'`,
			want: []string{`'a'`, ` 'b'`, ` 'c'`},
		},
		{
			name: "double_quoted_with_commas_inside",
			in:   `"a,b", "c"`,
			want: []string{`"a,b"`, ` "c"`},
		},
		{
			name: "apostrophe_inside_double_quoted",
			// "don't", "we, can't" — the apostrophes and the comma in
			// "we, can't" must not break the double-quoted regions.
			in:   `"don't", "we, can't"`,
			want: []string{`"don't"`, ` "we, can't"`},
		},
		{
			name: "nested_brackets_inside_quotes_do_not_count",
			in:   `"{a,b}", [1, 2]`,
			want: []string{`"{a,b}"`, ` [1, 2]`},
		},
		{
			name: "comma_inside_brackets_outside_quotes_splits",
			in:   `[1, 2], [3, 4]`,
			want: []string{`[1, 2]`, ` [3, 4]`},
		},
		{
			name: "trailing_comma_drops_empty_part",
			in:   `"a", "b",`,
			want: []string{`"a"`, ` "b"`},
		},
		{
			// Regression: previously the parser toggled quote state on
			// every '"', so the comma inside the first element split
			// the array into three pieces and corrupted in/not in filters.
			name: "escaped_double_quote_does_not_split",
			in:   `"a\"b,c", "d"`,
			want: []string{`"a\"b,c"`, ` "d"`},
		},
		{
			// `\\\"` = escaped backslash + escaped quote. The backslash
			// is a literal, the quote is escaped, so no split.
			name: "escaped_backslash_then_escaped_quote",
			in:   `"a\\\"b", "c"`,
			want: []string{`"a\\\"b"`, ` "c"`},
		},
		{
			// Symmetric handling for single-quoted regions.
			name: "escaped_single_quote_does_not_split",
			in:   `'a\'b,c', 'd'`,
			want: []string{`'a\'b,c'`, ` 'd'`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := splitJSONParts(tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("splitJSONParts(%q):\n got  %#v\n want %#v", tt.in, got, tt.want)
			}
		})
	}
}

// TestParseJSONArrayDoubleQuotedWithCommas is the regression case from
// the bug report: ["a,b", "c"] must yield two elements, not three.
func TestParseJSONArrayDoubleQuotedWithCommas(t *testing.T) {
	got := parseJSONArray(`["a,b", "c"]`)
	want := []interface{}{"a,b", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseJSONArray([\"a,b\", \"c\"]):\n got  %#v\n want %#v", got, want)
	}
}

// TestTranslateContainsEmptyValueErrors pins down the empty-value path
// in translateContains. The Python reference raises ValueError for
// `if not value and value != 0`; the Go port must mirror that instead
// of returning "" (which would join into malformed SQL like
// "( AND other_condition)" once BuildInfinityFilter is called).
func TestTranslateContainsEmptyValueErrors(t *testing.T) {
	tr := NewMetaFilterTranslator()
	cases := []struct {
		name string
		flt  map[string]interface{}
	}{
		{
			name: "nil_value",
			flt:  map[string]interface{}{"op": "contains", "key": "author", "value": nil},
		},
		{
			name: "empty_string",
			flt:  map[string]interface{}{"op": "contains", "key": "author", "value": ""},
		},
		{
			name: "empty_slice",
			flt:  map[string]interface{}{"op": "contains", "key": "author", "value": []string{}},
		},
		{
			name: "empty_map",
			flt:  map[string]interface{}{"op": "contains", "key": "author", "value": map[string]interface{}{}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tr.Translate(tc.flt)
			if err == nil {
				t.Fatalf("expected error for empty value, got %q", got)
			}
			if got != "" {
				t.Errorf("expected empty SQL on error, got %q", got)
			}
		})
	}
}

// TestTranslateContainsNumericZeroStaysGuarded confirms the
// "value == 0 is not empty" branch inherited from the Python
// reference: numeric 0 is a real value to search for, not an
// empty guard rail.
func TestTranslateContainsNumericZeroStaysGuarded(t *testing.T) {
	tr := NewMetaFilterTranslator()
	flt := map[string]interface{}{"op": "contains", "key": "year", "value": 0}
	got, err := tr.Translate(flt)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, fragment := range []string{
		"LOWER(JSON_EXTRACT_STRING(meta_fields, '$.year')) LIKE '%0%'",
		"(JSON_EXTRACT_STRING(meta_fields, '$.year') LIKE '[%' AND LOWER(JSON_EXTRACT_STRING(meta_fields, '$.year')) LIKE '%0%')",
	} {
		if !strings.Contains(got, fragment) {
			t.Errorf("got %q, missing %q", got, fragment)
		}
	}
	if strings.Contains(got, "JSON_EXISTS_PATH") {
		t.Errorf("positive contains must not add an exists guard, got %q", got)
	}
}

// TestTranslateEmptyMatchesMissingKey is the contract the other engines already
// have: a field with no value is a key that is absent or holds a blank. The old
// clause compared JSON_EXTRACT_STRING to '""', which Infinity never returns - it
// returns the unquoted value, so an empty stored string is "" - and it could not
// see a missing key at all, which made `empty` match nothing and `not empty`
// match everything.
//
// The clause is a positive disjunction of the three shapes a blank takes. It
// must not use CASE or a bare NOT: Infinity v0.7.6 answers zero rows for a CASE
// filter (and "unknown function 'when'" once it is ANDed with something) and
// rejects `NOT JSON_EXISTS_PATH(...)` outright, either of which made `empty`
// match no document at all.
func TestTranslateEmptyMatchesMissingKey(t *testing.T) {
	tr := NewMetaFilterTranslator()
	empty := "(JSON_EXTRACT_STRING(meta_fields, '$.author') IS NULL OR JSON_EXTRACT_STRING(meta_fields, '$.author') = '' OR JSON_EXTRACT_STRING(meta_fields, '$.author') = '[]')"
	notEmpty := "((JSON_EXISTS_PATH(meta_fields, '$.author') OR JSON_EXTRACT_STRING(meta_fields, '$.author') IS NOT NULL) AND JSON_EXTRACT_STRING(meta_fields, '$.author') != '' AND JSON_EXTRACT_STRING(meta_fields, '$.author') != '[]')"
	cases := []struct {
		name string
		flt  map[string]interface{}
		want string
	}{
		{
			name: "empty",
			flt:  map[string]interface{}{"op": "empty", "key": "author"},
			want: empty,
		},
		{
			name: "not empty",
			flt:  map[string]interface{}{"op": "not empty", "key": "author"},
			want: notEmpty,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tr.Translate(tc.flt)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
	for _, forbidden := range []string{"CASE", "NOT JSON_EXISTS_PATH"} {
		if got, _ := tr.Translate(map[string]interface{}{"op": "empty", "key": "author"}); strings.Contains(got, forbidden) {
			t.Errorf("empty must not rely on %q, got %q", forbidden, got)
		}
	}
}

// TestBuildInfinityFilterAcceptsEmptyOperator pins the composition: the clause
// the translator emits must survive BuildInfinityFilter unchanged, since the
// blank pair is a parenthesised OR that the AND with the KB scope must not
// re-group.
func TestBuildInfinityFilterAcceptsEmptyOperator(t *testing.T) {
	got, err := BuildInfinityFilter([]map[string]interface{}{
		{"op": "empty", "key": "author"},
		{"op": "=", "key": "year", "value": 2026},
	}, "and")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "((JSON_EXTRACT_STRING(meta_fields, '$.author') IS NULL OR JSON_EXTRACT_STRING(meta_fields, '$.author') = '' OR JSON_EXTRACT_STRING(meta_fields, '$.author') = '[]') AND (JSON_EXTRACT_DOUBLE(meta_fields, '$.year') IS NOT NULL AND JSON_EXTRACT_DOUBLE(meta_fields, '$.year') = 2026))"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestBuildInfinityFilterRejectsEmptyContains guards the downstream
// effect: an empty-value contains must propagate as an error out of
// BuildInfinityFilter, not silently produce "( AND ...)" SQL.
func TestBuildInfinityFilterRejectsEmptyContains(t *testing.T) {
	filters := []map[string]interface{}{
		{"op": "contains", "key": "author", "value": ""},
		{"op": "=", "key": "year", "value": 2026},
	}
	_, err := BuildInfinityFilter(filters, "and")
	if err == nil {
		t.Fatal("expected error from BuildInfinityFilter, got nil")
	}
}

// TestTotalHitsFromInfinityExtraInfo pins down the parser that decodes
// the JSON payload Infinity returns in QueryResult.ExtraInfo when the
// total_hits_count option is set. The shape isn't part of the public
// SDK contract, so we accept several spellings; getting the
// (total > cap) trigger wrong would let the push-down silently drop
// docs and the caller would never fall back to the in-memory path.
func TestTotalHitsFromInfinityExtraInfo(t *testing.T) {
	tests := []struct {
		name    string
		extra   string
		wantVal int64
		wantOk  bool
	}{
		{
			name:    "empty",
			extra:   "",
			wantVal: 0,
			wantOk:  false,
		},
		{
			name:    "invalid_json",
			extra:   "not json",
			wantVal: 0,
			wantOk:  false,
		},
		{
			name:    "total_hits_count_under_cap",
			extra:   `{"total_hits_count": 42}`,
			wantVal: 42,
			wantOk:  true,
		},
		{
			name:    "total_hits_count_at_cap",
			extra:   `{"total_hits_count": 10000}`,
			wantVal: 10000,
			wantOk:  true,
		},
		{
			name:    "total_hits_count_over_cap_triggers_fallback",
			extra:   `{"total_hits_count": 50000}`,
			wantVal: 50000,
			wantOk:  true,
		},
		{
			name:    "camelCase_alias",
			extra:   `{"totalHitsCount": 7}`,
			wantVal: 7,
			wantOk:  true,
		},
		{
			name:    "short_alias",
			extra:   `{"total": 9}`,
			wantVal: 9,
			wantOk:  true,
		},
		{
			name:    "no_recognized_key",
			extra:   `{"unrelated": 1}`,
			wantVal: 0,
			wantOk:  false,
		},
		{
			name:    "negative_value_rejected",
			extra:   `{"total_hits_count": -1}`,
			wantVal: 0,
			wantOk:  false,
		},
		{
			name:    "non_integer_value_rejected",
			extra:   `{"total_hits_count": "many"}`,
			wantVal: 0,
			wantOk:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotVal, gotOk := totalHitsFromInfinityExtraInfo(tt.extra)
			if gotOk != tt.wantOk {
				t.Errorf("ok mismatch: got %v want %v (extra=%q)", gotOk, tt.wantOk, tt.extra)
			}
			if gotVal != tt.wantVal {
				t.Errorf("value mismatch: got %d want %d (extra=%q)", gotVal, tt.wantVal, tt.extra)
			}
		})
	}
}

// TestInfinityPushdownCapSemantics documents the overflow contract for
// the Infinity path: the query is built with .Limit(metaPushdownMaxSize)
// and .Option({total_hits_count: true}); when the parsed total exceeds
// the cap, FilterDocIdsByMetaPushdown must return nil so the caller
// falls back to the in-memory meta_filter rather than returning a
// truncated slice as a definitive answer.
func TestInfinityPushdownCapSemantics(t *testing.T) {
	extra := `{"total_hits_count": 12345}`
	total, ok := totalHitsFromInfinityExtraInfo(extra)
	if !ok {
		t.Fatal("expected total to be parseable from a well-formed Infinity ExtraInfo payload")
	}
	if total <= int64(metaPushdownMaxSize) {
		t.Fatalf("expected total > cap, got total=%d cap=%d", total, metaPushdownMaxSize)
	}
}

func TestTranslateContainsUsesCaseInsensitiveSubstring(t *testing.T) {
	tr := NewMetaFilterTranslator()
	got, err := tr.Translate(map[string]interface{}{"op": "contains", "key": "tags", "value": "OO"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, fragment := range []string{
		"LOWER(JSON_EXTRACT_STRING(meta_fields, '$.tags')) LIKE '%oo%'",
		"(JSON_EXTRACT_STRING(meta_fields, '$.tags') LIKE '[%' AND LOWER(JSON_EXTRACT_STRING(meta_fields, '$.tags')) LIKE '%oo%')",
	} {
		if !strings.Contains(got, fragment) {
			t.Errorf("got %q, missing %q", got, fragment)
		}
	}
	if strings.Contains(got, "JSON_EXISTS_PATH") || strings.Contains(got, "IS NOT NULL") {
		t.Errorf("positive contains must not add an exists guard, got %q", got)
	}
	for _, forbidden := range []string{"JSON_CONTAINS", "regex("} {
		if strings.Contains(got, forbidden) {
			t.Errorf("contains must not rely on %q, got %q", forbidden, got)
		}
	}
}

func TestTranslateContainsStringListUsesDumpLike(t *testing.T) {
	tr := NewMetaFilterTranslator()
	for _, value := range []string{"abc", "bc"} {
		got, err := tr.Translate(map[string]interface{}{
			"op": "contains", "key": "character_list", "value": value, "field_type": "list",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(got, "JSON_CONTAINS") {
			t.Fatalf("got %q, JSON_CONTAINS is not a usable Infinity filter", got)
		}
		arrayLike := fmt.Sprintf("(JSON_EXTRACT_STRING(meta_fields, '$.character_list') LIKE '[%%' AND LOWER(JSON_EXTRACT_STRING(meta_fields, '$.character_list')) LIKE '%%%s%%')", value)
		if !strings.Contains(got, arrayLike) {
			t.Fatalf("got %q, missing array LIKE branch", got)
		}
		if strings.Contains(got, "JSON_EXISTS_PATH") {
			t.Fatalf("positive contains must not add an exists guard, got %q", got)
		}
	}
}

func TestTranslateContainsNumericListMemberIsExact(t *testing.T) {
	tr := NewMetaFilterTranslator()
	got, err := tr.Translate(map[string]interface{}{"op": "contains", "key": "scores", "value": "11", "field_type": "list"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// The declared list matches a numeric member exactly: the anchored forms
	// replace the substring LIKE, which would make "11" match a stored 111.
	for _, fragment := range []string{
		`LIKE '[11,%'`,
		`LIKE '%,11,%'`,
		`LIKE '[11]%'`,
		`LIKE '%,11]%'`,
		`LIKE '["11",%'`,
	} {
		if !strings.Contains(got, fragment) {
			t.Errorf("got %q, missing exact element pattern %q", got, fragment)
		}
	}
	arraySubstring := `(JSON_EXTRACT_STRING(meta_fields, '$.scores') LIKE '[%' AND LOWER(JSON_EXTRACT_STRING(meta_fields, '$.scores')) LIKE '%11%')`
	if strings.Contains(got, arraySubstring) {
		t.Errorf("got %q, numeric list must not use an array substring LIKE", got)
	}
}

// TestTranslateContainsDelimitedNeedleDeclinesPushdown pins the honest answer
// for a needle that cannot be evaluated over the JSON dump: a comma (or a
// quote/backslash) either spans array members or needs escaping the dump does
// not carry, so the push-down declines and the in-memory filter answers.
func TestTranslateContainsDelimitedNeedleDeclinesPushdown(t *testing.T) {
	tr := NewMetaFilterTranslator()
	for _, value := range []string{",", `a"b`, `a\b`, "a[b"} {
		if sqlText, err := tr.Translate(map[string]interface{}{"op": "contains", "key": "tags", "value": value}); err == nil {
			t.Errorf("contains %q: expected the push-down to decline, got %q", value, sqlText)
		}
	}
}

func TestTranslateNotContainsUsesComplementOfContains(t *testing.T) {
	tr := NewMetaFilterTranslator()
	got, err := tr.Translate(map[string]interface{}{"op": "not contains", "key": "tags", "value": "OO"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, fragment := range []string{
		"JSON_EXISTS_PATH(meta_fields, '$.tags')",
		"AND NOT (",
		"JSON_EXTRACT_STRING(meta_fields, '$.tags') IS NOT NULL",
		"LOWER(JSON_EXTRACT_STRING(meta_fields, '$.tags')) LIKE '%oo%'",
	} {
		if !strings.Contains(got, fragment) {
			t.Errorf("got %q, missing %q", got, fragment)
		}
	}
	// CASE is unavailable on Infinity v0.7.6, and a NOT around the LIKE-based
	// predicate is complemented correctly (unlike NOT around JSON_CONTAINS).
	for _, forbidden := range []string{"CASE", "JSON_CONTAINS", "regex("} {
		if strings.Contains(got, forbidden) {
			t.Errorf("not contains must not rely on %q, got %q", forbidden, got)
		}
	}
}

func TestTranslateNegativeComparisonsRequireExistingFieldAndIgnoreCase(t *testing.T) {
	tr := NewMetaFilterTranslator()
	filters := []map[string]interface{}{
		{"op": "≠", "key": "author", "value": "ALICE"},
		{"op": "not in", "key": "author", "value": []any{"ALICE", "BOB"}},
	}
	for _, filter := range filters {
		got, err := tr.Translate(filter)
		if err != nil {
			t.Fatalf("Translate(%v): %v", filter, err)
		}
		if !strings.Contains(got, "JSON_EXISTS_PATH(meta_fields, '$.author')") {
			t.Errorf("Translate(%v) = %q, want an exists guard", filter, got)
		}
		if !strings.Contains(got, "JSON_EXTRACT_STRING(meta_fields, '$.author') IS NOT NULL") {
			t.Errorf("Translate(%v) = %q, want an array-safe exists guard", filter, got)
		}
		if !strings.Contains(got, "LOWER(JSON_EXTRACT_STRING(meta_fields, '$.author')) = 'alice'") {
			t.Errorf("Translate(%v) = %q, want a lowercased equality predicate", filter, got)
		}
	}
}

func TestTranslateNotInListNegatesMembership(t *testing.T) {
	tr := NewMetaFilterTranslator()
	got, err := tr.Translate(map[string]interface{}{
		"op": "not in", "key": "year", "value": []interface{}{111}, "field_type": "list",
	})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	for _, fragment := range []string{
		"JSON_EXISTS_PATH(meta_fields, '$.year')",
		"JSON_EXTRACT_STRING(meta_fields, '$.year') IS NOT NULL",
		"AND NOT (",
		"JSON_EXTRACT_DOUBLE(meta_fields, '$.year') = 111",
	} {
		if !strings.Contains(got, fragment) {
			t.Errorf("Translate(list not in) = %q, missing %q", got, fragment)
		}
	}
	for _, forbidden := range []string{"CASE", "JSON_CONTAINS", "regex("} {
		if strings.Contains(got, forbidden) {
			t.Errorf("Translate(list not in) = %q, must not rely on %q", got, forbidden)
		}
	}
}

func TestIsPushdownSupportedRendersNegativeOps(t *testing.T) {
	// Field cardinality is a MySQL type contract checked by the service layer;
	// the engine renders every canonical operator and no longer rejects negatives.
	for _, op := range []string{"=", "≠", "in", "not in", "contains", "not contains", "empty"} {
		if !IsPushdownSupported([]map[string]interface{}{{"key": "tags", "op": op, "value": "a"}}) {
			t.Errorf("op %q should be pushdown-supported by the engine", op)
		}
	}
}

func TestTranslateStartWithIsCaseInsensitive(t *testing.T) {
	tr := NewMetaFilterTranslator()
	got, err := tr.Translate(map[string]interface{}{"op": "start with", "key": "title", "value": "ANNUAL"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, fragment := range []string{
		"LOWER(JSON_EXTRACT_STRING(meta_fields, '$.title')) LIKE 'annual%'",
		`LOWER(JSON_EXTRACT_STRING(meta_fields, '$.title')) LIKE '%"annual%'`,
	} {
		if !strings.Contains(got, fragment) {
			t.Errorf("got %q, missing %q", got, fragment)
		}
	}
}

func TestTranslateEndWithIsCaseInsensitive(t *testing.T) {
	tr := NewMetaFilterTranslator()
	got, err := tr.Translate(map[string]interface{}{"op": "end with", "key": "title", "value": "Report"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, fragment := range []string{
		"LOWER(JSON_EXTRACT_STRING(meta_fields, '$.title')) LIKE '%report'",
		`LOWER(JSON_EXTRACT_STRING(meta_fields, '$.title')) LIKE '%report"%'`,
	} {
		if !strings.Contains(got, fragment) {
			t.Errorf("got %q, missing %q", got, fragment)
		}
	}
}

func TestTranslateRangeDateGuardsShape(t *testing.T) {
	tr := NewMetaFilterTranslator()
	got, err := tr.Translate(map[string]interface{}{"op": ">", "key": "created", "value": "2024-01-15"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, fragment := range []string{
		"JSON_EXTRACT_STRING(meta_fields, '$.created') LIKE '____-__-__'",
		"JSON_EXTRACT_STRING(meta_fields, '$.created') > '2024-01-15'",
	} {
		if !strings.Contains(got, fragment) {
			t.Errorf("got %q, missing %q", got, fragment)
		}
	}
}

func TestTranslateRangeLowercasesString(t *testing.T) {
	tr := NewMetaFilterTranslator()
	got, err := tr.Translate(map[string]interface{}{"op": ">", "key": "title", "value": "ABC"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := `LOWER(JSON_EXTRACT_STRING(meta_fields, '$.title')) > 'abc'`; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestTranslateRejectsEmptyValuesLikeES(t *testing.T) {
	tr := NewMetaFilterTranslator()
	for _, flt := range []map[string]interface{}{
		{"op": "=", "key": "author", "value": "  "},
		{"op": "in", "key": "author", "value": []interface{}{}},
	} {
		if _, err := tr.Translate(flt); err == nil {
			t.Errorf("%v: expected empty-value error", flt)
		}
	}
}

func TestTranslateEqualIsCaseInsensitive(t *testing.T) {
	tr := NewMetaFilterTranslator()
	got, err := tr.Translate(map[string]interface{}{"op": "=", "key": "author", "value": "AbC"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, fragment := range []string{
		"LOWER(JSON_EXTRACT_STRING(meta_fields, '$.author')) = 'abc'",
		`LIKE '["abc",%'`,
		`LIKE '%,"abc"]%'`,
	} {
		if !strings.Contains(got, fragment) {
			t.Errorf("got %q, missing %q", got, fragment)
		}
	}
	for _, forbidden := range []string{"JSON_CONTAINS", "regex("} {
		if strings.Contains(got, forbidden) {
			t.Errorf("equality must not rely on %q, got %q", forbidden, got)
		}
	}
}

func TestTranslateInIsCaseInsensitive(t *testing.T) {
	tr := NewMetaFilterTranslator()
	got, err := tr.Translate(map[string]interface{}{"op": "in", "key": "author", "value": []interface{}{"AbC"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, fragment := range []string{
		"LOWER(JSON_EXTRACT_STRING(meta_fields, '$.author')) = 'abc'",
		`LIKE '["abc",%'`,
	} {
		if !strings.Contains(got, fragment) {
			t.Errorf("got %q, missing %q", got, fragment)
		}
	}
}

func TestTranslateCoercionHonorsDeclaredFieldType(t *testing.T) {
	tr := NewMetaFilterTranslator()

	stringSQL, err := tr.Translate(map[string]interface{}{
		"op": "=", "key": "code", "value": "01", "field_type": "string",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stringSQL, "= '01'") {
		t.Fatalf("string field SQL = %q, want literal '01'", stringSQL)
	}

	numberSQL, err := tr.Translate(map[string]interface{}{
		"op": "=", "key": "code", "value": "01", "field_type": "number",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(numberSQL, "JSON_EXTRACT_DOUBLE(meta_fields, '$.code') = 1") {
		t.Fatalf("number field SQL = %q, want the numeric view", numberSQL)
	}
}

// TestTranslateSetOperatorsKeepDeclaredType mirrors the in-memory membership
// key: a declared number field parses "01" into 1, a declared string (and an
// unknown/list) field keeps strings distinct, and a JSON number member also
// gets the numeric comparison so numeric storage still matches.
func TestTranslateSetOperatorsKeepDeclaredType(t *testing.T) {
	tr := NewMetaFilterTranslator()

	stringSQL, err := tr.Translate(map[string]interface{}{
		"op": "in", "key": "code", "value": []interface{}{"01"}, "field_type": "string",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stringSQL, "= '01'") || strings.Contains(stringSQL, "JSON_EXTRACT_DOUBLE(meta_fields, '$.code')") {
		t.Fatalf("declared string in [\"01\"] = %q, want a string comparison", stringSQL)
	}

	unknownSQL, err := tr.Translate(map[string]interface{}{
		"op": "not in", "key": "code", "value": []interface{}{"01"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(unknownSQL, "= '01'") || strings.Contains(unknownSQL, "JSON_EXTRACT_DOUBLE(meta_fields, '$.code')") {
		t.Fatalf("unknown field not in [\"01\"] = %q, want a string comparison", unknownSQL)
	}

	numberSQL, err := tr.Translate(map[string]interface{}{
		"op": "in", "key": "code", "value": []interface{}{"01"}, "field_type": "number",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(numberSQL, "JSON_EXTRACT_DOUBLE(meta_fields, '$.code') = 1") {
		t.Fatalf("declared number in [\"01\"] = %q, want the numeric comparison", numberSQL)
	}

	// A declared string field storing "1" must match a numeric 1: the string
	// comparison is the in-memory semantic, the numeric one only covers
	// storage that ignored the declaration.
	stringFieldNumberMember, err := tr.Translate(map[string]interface{}{
		"op": "in", "key": "code", "value": []interface{}{1}, "field_type": "string",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stringFieldNumberMember, "= '1'") {
		t.Fatalf("declared string in [1] = %q, want the string comparison", stringFieldNumberMember)
	}
	if !strings.Contains(stringFieldNumberMember, "JSON_EXTRACT_DOUBLE(meta_fields, '$.code') = 1") {
		t.Fatalf("declared string in [1] = %q, want the numeric comparison too", stringFieldNumberMember)
	}

	numericMemberSQL, err := tr.Translate(map[string]interface{}{
		"op": "in", "key": "year", "value": []interface{}{2024},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(numericMemberSQL, "JSON_EXTRACT_DOUBLE(meta_fields, '$.year') = 2024") {
		t.Fatalf("numeric member = %q, want the numeric comparison", numericMemberSQL)
	}
	if !strings.Contains(numericMemberSQL, "= '2024'") {
		t.Fatalf("numeric member = %q, want the string comparison for string storage too", numericMemberSQL)
	}
}

// TestParseJSONArrayDecodesEscapes keeps Infinity's list parsing byte-identical
// to the ES translator's: a JSON list written by a caller that escaped quotes,
// backslashes or non-ASCII (\u7814) must reach the filter decoded.
func TestParseJSONArrayDecodesEscapes(t *testing.T) {
	got := parseJSONArray(`["\u7814\u7a76","a\"b,c","C:\\Docs"]`)
	want := []interface{}{"研究", `a"b,c`, `C:\Docs`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseJSONArray = %#v, want %#v", got, want)
	}
}

// TestStringEqualPredicateDoesNotLikeEscapeScalar checks that plain equality
// does not reuse LIKE wildcard escaping: '_' and '%' are literal in `=`.
func TestStringEqualPredicateDoesNotLikeEscapeScalar(t *testing.T) {
	tr := NewMetaFilterTranslator()
	got, err := tr.Translate(map[string]interface{}{"op": "=", "key": "author", "value": "user_name 50%"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "= 'user_name 50%'") {
		t.Fatalf("equality must compare the literal, got %q", got)
	}
	if strings.Contains(got, `= 'user\_name`) || strings.Contains(got, `= '50\%`) {
		t.Fatalf("equality must not LIKE-escape the value, got %q", got)
	}
}

// TestTranslateKeepsNonFiniteWordsAsStrings: strconv.ParseFloat accepts
// "Infinity", "inf" and "NaN", but a metadata value spelled that way is text.
// Comparing it as a double renders "= +Inf" / "= NaN", which never matches the
// stored string, and the push-down result is treated as definitive.
func TestTranslateKeepsNonFiniteWordsAsStrings(t *testing.T) {
	tr := NewMetaFilterTranslator()
	for _, value := range []string{"Infinity", "inf", "+Inf", "-Infinity", "NaN", "nan"} {
		got, err := tr.Translate(map[string]interface{}{"op": "=", "key": "engine", "value": value})
		if err != nil {
			t.Fatalf("%q: unexpected error: %v", value, err)
		}
		want := "LOWER(JSON_EXTRACT_STRING(meta_fields, '$.engine')) = '" + strings.ToLower(value) + "'"
		if strings.Contains(got, "JSON_EXTRACT_DOUBLE") || !strings.Contains(got, want) {
			t.Errorf("= %q: got %q, want a string comparison containing %q", value, got, want)
		}

		got, err = tr.Translate(map[string]interface{}{"op": ">", "key": "engine", "value": value})
		if err != nil {
			t.Fatalf("> %q: unexpected error: %v", value, err)
		}
		if strings.Contains(got, "Inf") || strings.Contains(got, "NaN") {
			t.Errorf("> %q: rendered a non-finite number: %q", value, got)
		}
	}
	got, err := tr.Translate(map[string]interface{}{"op": "=", "key": "score", "value": "42.5"})
	if err != nil || !strings.Contains(got, "JSON_EXTRACT_DOUBLE(meta_fields, '$.score') = 42.5") {
		t.Fatalf("finite numbers must stay numeric: %q, %v", got, err)
	}
}
