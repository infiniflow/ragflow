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

package metafilter

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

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

func TestParseJSONArrayDoubleQuotedWithCommas(t *testing.T) {
	got := parseJSONArray(`["a,b", "c"]`)
	want := []interface{}{"a,b", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseJSONArray([\"a,b\", \"c\"]):\n got  %#v\n want %#v", got, want)
	}
}

func TestBuildMetaFilterQuery_NonFiniteFloatStringsStayStrings(t *testing.T) {
	nonFinite := []struct {
		input      string
		wantScalar string
	}{
		{"NaN", "nan"},
		{"nan", "nan"},
		{"Inf", "inf"},
		{"+Inf", "+inf"},
		{"-Inf", "-inf"},
		{"Infinity", "infinity"},
		{"+Infinity", "+infinity"},
		{"-Infinity", "-infinity"},
	}

	for _, tc := range nonFinite {
		for _, op := range []string{"=", "≠"} {
			t.Run(op+"_"+tc.input, func(t *testing.T) {
				q, err := buildMetaFilterQuery(
					[]map[string]interface{}{{"key": "engine", "op": op, "value": tc.input}},
					"and",
					[]string{"kb-1"},
				)
				if err != nil {
					t.Fatalf("BuildMetaFilterQuery failed: %v", err)
				}
				if _, err := json.Marshal(q); err != nil {
					t.Fatalf("query is not valid JSON for %q: %v", tc.input, err)
				}
				if got := coerceScalar(tc.input, nil); got != tc.wantScalar {
					t.Errorf("coerceScalar(%q) = %#v (%T), want %q", tc.input, got, got, tc.wantScalar)
				}
			})
		}

		for _, op := range []string{">", "<", "≥", "≤"} {
			t.Run(op+"_"+tc.input, func(t *testing.T) {
				q, err := buildMetaFilterQuery(
					[]map[string]interface{}{{"key": "score", "op": op, "value": tc.input}},
					"and",
					[]string{"kb-1"},
				)
				if err != nil {
					t.Fatalf("BuildMetaFilterQuery failed: %v", err)
				}
				if _, err := json.Marshal(q); err != nil {
					t.Fatalf("range query is not valid JSON for %q: %v", tc.input, err)
				}
				if got := coerceRangeValue(tc.input, nil); got != tc.input {
					t.Errorf("coerceRangeValue(%q) = %#v (%T), want %q", tc.input, got, got, tc.input)
				}
			})
		}
	}

	if got := coerceScalar("42", nil); got != int64(42) {
		t.Errorf("coerceScalar(\"42\") = %#v (%T), want int64(42)", got, got)
	}
	if got := coerceScalar("-3.5", nil); got != float64(-3.5) {
		t.Errorf("coerceScalar(\"-3.5\") = %#v (%T), want float64(-3.5)", got, got)
	}
	if got := coerceRangeValue("1.25", nil); got != float64(1.25) {
		t.Errorf("coerceRangeValue(\"1.25\") = %#v (%T), want float64(1.25)", got, got)
	}

	q, err := buildMetaFilterQuery(
		[]map[string]interface{}{{"key": "engine", "op": "=", "value": "Infinity"}},
		"and",
		[]string{"kb-1"},
	)
	if err != nil {
		t.Fatalf("BuildMetaFilterQuery failed: %v", err)
	}
	gotJSON, err := json.Marshal(q)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(gotJSON, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	filters := decoded["query"].(map[string]any)["bool"].(map[string]any)["filter"].([]any)
	must := filters[1].(map[string]any)["bool"].(map[string]any)["must"].([]any)
	term := must[0].(map[string]any)["term"].(map[string]any)
	wantTerm := map[string]any{
		"meta_fields.engine.keyword": map[string]any{
			"value":            "infinity",
			"case_insensitive": true,
		},
	}
	if !reflect.DeepEqual(term, wantTerm) {
		t.Errorf("term clause = %#v, want %#v", term, wantTerm)
	}
}

func TestTranslateMembershipStringEscapes(t *testing.T) {
	tests := []struct {
		name  string
		value interface{}
		want  []string
	}{
		{"escaped JSON", `["Team \"A\", West", "C:\\Docs", "\u7814\u7a76\ud83d\ude80"]`, []string{`team "a", west`, `c:\docs`, "研究🚀"}},
		{"invalid JSON escape", `["C:\Docs"]`, []string{`c:\docs`}},
		{"plain JSON", `["Team A", "Research, West"]`, []string{"team a", "research, west"}},
		{"single-quoted list", `['Team A', 'Research, West']`, []string{"team a", "research, west"}},
		{"CSV", "Team A, Team B", []string{"team a", "team b"}},
		{"decoded array", []interface{}{`Team "A", West`, `C:\Docs`}, []string{`team "a", west`, `c:\docs`}},
	}
	for _, op := range []string{"in", "not in"} {
		for _, tt := range tests {
			t.Run(op+"/"+tt.name, func(t *testing.T) {
				filter, err := NewMetaFilterTranslator().Translate(map[string]interface{}{
					"key": "team", "op": op, "value": tt.value,
				})
				if err != nil {
					t.Fatal(err)
				}
				clauses := filter.Must
				if op == "not in" {
					clauses = filter.MustNot
				}
				terms := clauses[0]["bool"].(map[string]interface{})["should"].([]map[string]interface{})
				var got []string
				for _, term := range terms {
					field := term["term"].(map[string]interface{})["meta_fields.team.keyword"].(map[string]interface{})
					got = append(got, field["value"].(string))
				}
				if !reflect.DeepEqual(got, tt.want) {
					t.Errorf("membership term values = %q, want %q", got, tt.want)
				}
			})
		}
	}
}

// kindsOf answers for the fields it names and stays silent about the rest,
// which is what a mapping does.
func kindsOf(kinds map[string]FieldKind) TranslatorOption {
	return WithFieldKinds(func(fieldPath string) FieldKind {
		return kinds[fieldPath]
	})
}

var dateTypedField = kindsOf(map[string]FieldKind{"meta_fields.date": FieldKindDate})

// dateInstant is the clause a date-typed field needs for an exact match.
// Elasticsearch turns a term on a date field into a range whose endpoints are
// completed with the fields the value leaves out - minima below, maxima above -
// so a bare day selects the whole of that day. The milliseconds have to be
// written out: a value that stops at the second still leaves the nanoseconds to
// be completed and spans that second.
func dateInstant(value string) map[string]interface{} {
	bound := value + "T00:00:00.000"
	return map[string]interface{}{
		"range": map[string]interface{}{
			"meta_fields.date": map[string]interface{}{
				"gte":    bound,
				"lte":    bound,
				"format": "strict_date_optional_time",
			},
		},
	}
}

func keywordDateTerm(value string) map[string]interface{} {
	return map[string]interface{}{"term": map[string]interface{}{"meta_fields.date.keyword": map[string]interface{}{
		"value":            value,
		"case_insensitive": true,
	}}}
}

func TestTranslateEqualOnDateTypedFieldMatchesTheDayAlone(t *testing.T) {
	got, err := NewMetaFilterTranslator(dateTypedField).Translate(map[string]interface{}{"key": "date", "op": "=", "value": "2026-04-23"})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	want := []map[string]interface{}{dateInstant("2026-04-23")}
	if !reflect.DeepEqual(got.Must, want) {
		t.Errorf("Must:\n got  %#v\n want %#v", got.Must, want)
	}
}

// A date field indexes an instant, so excluding a day excludes that day's
// midnight with it - including a stored 2026-04-23T00:00:00, which the
// in-memory filter keeps because it compares a day only against a stored day.
// Too wide an exclusion cannot be repaired after the search, so the push-down
// declines and the in-memory filter answers.
func TestTranslateNotEqualOnDateTypedFieldDeclines(t *testing.T) {
	for _, op := range []string{"≠", "not in"} {
		t.Run(op, func(t *testing.T) {
			_, err := NewMetaFilterTranslator(dateTypedField).Translate(map[string]interface{}{"key": "date", "op": op, "value": "2026-04-23"})
			if !errors.Is(err, ErrPushdownDeclined) {
				t.Fatalf("Translate error = %v, want ErrPushdownDeclined", err)
			}
		})
	}
}

func TestTranslateInWithDatesOnDateTypedField(t *testing.T) {
	got, err := NewMetaFilterTranslator(dateTypedField).Translate(map[string]interface{}{"key": "date", "op": "in", "value": "2026-04-23, 2026-04-24"})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	want := []map[string]interface{}{{
		"bool": map[string]interface{}{
			"should":               []map[string]interface{}{dateInstant("2026-04-23"), dateInstant("2026-04-24")},
			"minimum_should_match": 1,
		},
	}}
	if !reflect.DeepEqual(got.Must, want) {
		t.Errorf("Must:\n got  %#v\n want %#v", got.Must, want)
	}
}

// TestTranslateDateOperandOnNumericFieldNeverReachesTheField is the reason the
// clause follows the field. Elasticsearch picks the parser from the mapping, so
// a day handed to a numeric field is not an unsatisfied condition but a
// rejected request: the push-down loses the whole query, including the other
// branch of an OR, and falls back to a filter over a capped read. The shipped
// doc-metadata mapping types work_experience_years as a double, so this is an
// ordinary filter, not a contrived one.
//
// A comparison is left out: its operand goes to the field whatever the mapping
// says, which is what the in-memory filter compares and what a numeric field
// needs, and a day handed to a numeric comparison still loses the request.
// That is a separate defect from the equality this change is about.
func TestTranslateDateOperandOnNumericFieldNeverReachesTheField(t *testing.T) {
	numeric := kindsOf(map[string]FieldKind{"meta_fields.work_experience_years": FieldKindNumber})
	for _, op := range []string{"=", "≠", "in", "not in"} {
		t.Run(op, func(t *testing.T) {
			got, err := NewMetaFilterTranslator(numeric).Translate(map[string]interface{}{
				"key": "work_experience_years", "op": op, "value": "2026-04-23",
			})
			if err != nil {
				t.Fatalf("Translate: %v", err)
			}
			for _, clause := range append(append([]map[string]interface{}{}, got.Must...), got.MustNot...) {
				if path, found := clauseOnField(clause, "meta_fields.work_experience_years"); found {
					t.Fatalf("%s clause reaches the numeric field itself: %#v", path, clause)
				}
			}
		})
	}
}

// clauseOnField walks a clause, into the bool that membership operators build,
// for any leaf that names fieldPath. A check that only reads the outermost
// clause would call `in` covered without ever looking at its members.
func clauseOnField(clause interface{}, fieldPath string) (string, bool) {
	node, ok := clause.(map[string]interface{})
	if !ok {
		if list, ok := clause.([]map[string]interface{}); ok {
			for _, child := range list {
				if kind, found := clauseOnField(child, fieldPath); found {
					return kind, true
				}
			}
		}
		if list, ok := clause.([]interface{}); ok {
			for _, child := range list {
				if kind, found := clauseOnField(child, fieldPath); found {
					return kind, true
				}
			}
		}
		return "", false
	}
	for kind, body := range node {
		if kind == "term" || kind == "terms" || kind == "range" || kind == "match" {
			if typed, ok := body.(map[string]interface{}); ok {
				if _, onField := typed[fieldPath]; onField {
					return kind, true
				}
			}
		}
		if found, ok := clauseOnField(body, fieldPath); ok {
			return found, true
		}
	}
	return "", false
}

// A day compared on a field nobody could type has no safe clause: on
// `.keyword` a date-typed field matches nothing, and on the field itself a
// keyword-typed one has the whole request rejected. Either way the caller
// would take a wrong answer for a definitive one, so the push-down declines.
func TestTranslateDateOperandWithoutMappingDeclines(t *testing.T) {
	for _, op := range []string{"=", "in"} {
		t.Run(op, func(t *testing.T) {
			_, err := NewMetaFilterTranslator().Translate(map[string]interface{}{"key": "date", "op": op, "value": "2026-04-23"})
			if !errors.Is(err, ErrPushdownDeclined) {
				t.Fatalf("Translate error = %v, want ErrPushdownDeclined", err)
			}
		})
	}
}

// A field no index maps is not a field of unknown type: dynamic mapping adds a
// field when the first value is written to it, so no document holds one. The
// clause that matches nothing is the answer, and it is definitive.
func TestTranslateDateOperandOnAbsentFieldMatchesNothing(t *testing.T) {
	absent := kindsOf(map[string]FieldKind{"meta_fields.date": FieldKindAbsent})
	got, err := NewMetaFilterTranslator(absent).Translate(map[string]interface{}{"key": "date", "op": "=", "value": "2026-04-23"})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	want := []map[string]interface{}{keywordDateTerm("2026-04-23")}
	if !reflect.DeepEqual(got.Must, want) {
		t.Errorf("Must:\n got  %#v\n want %#v", got.Must, want)
	}
}

// FieldsNeedingMapping is what spares an ordinary filter the mapping: only a
// condition whose answer depends on the field's type asks for it, so a filter
// that has none pushes down even when the mapping cannot be read.
func TestFieldsNeedingMapping(t *testing.T) {
	for _, tc := range []struct {
		name   string
		filter map[string]interface{}
		want   []string
	}{
		{"plain string equality", map[string]interface{}{"key": "author", "op": "=", "value": "Alice"}, nil},
		{"date equality", map[string]interface{}{"key": "date", "op": "=", "value": "2026-04-23"}, []string{"meta_fields.date"}},
		{"date exclusion", map[string]interface{}{"key": "date", "op": "≠", "value": "2026-04-23"}, []string{"meta_fields.date"}},
		{"membership with one date", map[string]interface{}{"key": "date", "op": "in", "value": "alpha,2026-04-23"}, []string{"meta_fields.date"}},
		{"membership without a date", map[string]interface{}{"key": "tag", "op": "in", "value": "alpha,beta"}, nil},
		{"comparison", map[string]interface{}{"key": "date", "op": ">", "value": "2026-04-23"}, nil},
		{"day the calendar does not hold", map[string]interface{}{"key": "date", "op": "=", "value": "2026-02-30"}, nil},
		{"timestamp", map[string]interface{}{"key": "date", "op": "=", "value": "2026-04-23T15:00:00"}, nil},
		{"contains", map[string]interface{}{"key": "date", "op": "contains", "value": "2026-04-23"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := FieldsNeedingMapping([]map[string]interface{}{tc.filter}); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("FieldsNeedingMapping = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTranslateEqualOnPlainStringKeepsKeywordTerm(t *testing.T) {
	got, err := NewMetaFilterTranslator().Translate(map[string]interface{}{"key": "author", "op": "=", "value": "Luo"})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	want := []map[string]interface{}{{"term": map[string]interface{}{"meta_fields.author.keyword": map[string]interface{}{
		"value":            "luo",
		"case_insensitive": true,
	}}}}
	if !reflect.DeepEqual(got.Must, want) {
		t.Errorf("Must:\n got  %#v\n want %#v", got.Must, want)
	}
}

// TestTranslateEqualOnImpossibleDateKeepsKeywordTerm pins that a value shaped
// like a date but absent from the calendar stays on the `.keyword` clause even
// when the mapping says the field is a date. A date field rejects it, and the
// rejection costs the request, so the shape of the value is not enough: it has
// to be a day the calendar holds.
func TestTranslateEqualOnImpossibleDateKeepsKeywordTerm(t *testing.T) {
	for _, value := range []string{"2026-02-30", "2026-13-45"} {
		t.Run(value, func(t *testing.T) {
			got, err := NewMetaFilterTranslator(dateTypedField).Translate(map[string]interface{}{"key": "date", "op": "=", "value": value})
			if err != nil {
				t.Fatalf("Translate: %v", err)
			}
			want := []map[string]interface{}{keywordDateTerm(value)}
			if !reflect.DeepEqual(got.Must, want) {
				t.Errorf("Must:\n got  %#v\n want %#v", got.Must, want)
			}
		})
	}
}

// buildMetaFilterQuery renders a plan's query the way a caller does, for the
// tests that only look at the query body. The push-down itself keeps the plan,
// because the same plan has to read the hits back.
func buildMetaFilterQuery(filters []map[string]interface{}, logic string, kbIDs []string, options ...TranslatorOption) (map[string]interface{}, error) {
	plan, err := PlanPushdown(filters, logic, options...)
	if err != nil {
		return nil, err
	}
	return plan.ToQuery(kbIDs), nil
}
