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

package metafilter

import (
	"encoding/json"
	"errors"
	"fmt"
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
func TestESDeclinesNonIdentifierKeysLikeInfinity(t *testing.T) {
	filters := []map[string]interface{}{{"op": "=", "key": "user.name", "value": "alice"}}
	if IsPushdownSupported(filters) {
		t.Fatal("non-identifier key must fall back on ES too")
	}
	tr := NewMetaFilterTranslator()
	if _, err := tr.Translate(filters[0]); err == nil {
		t.Fatal("expected translator error for non-identifier key")
	}
}

func TestESCoercionHonorsDeclaredFieldType(t *testing.T) {
	tr := NewMetaFilterTranslator()

	stringFilter, err := tr.Translate(map[string]interface{}{
		"key": "code", "op": "=", "value": "01", "field_type": "string",
	})
	if err != nil {
		t.Fatal(err)
	}
	term := stringFilter.Must[0]["term"].(map[string]interface{})
	keyword := term["meta_fields.code.keyword"].(map[string]interface{})
	if got := keyword["value"]; got != "01" {
		t.Fatalf("string field term value = %v, want \"01\"", got)
	}

	numberFilter, err := tr.Translate(map[string]interface{}{
		"key": "code", "op": "=", "value": "01", "field_type": "number",
	})
	if err != nil {
		t.Fatal(err)
	}
	term = numberFilter.Must[0]["term"].(map[string]interface{})
	if got := term["meta_fields.code"]; got != int64(1) {
		t.Fatalf("number field term value = %v, want 1", got)
	}
}

// TestESSetMembersKeepDeclaredType pins the in/not in member coercion:
//
//   - a declared number field parses "01" into 1;
//   - every other field compares as a string, so a declared string field's
//     "01" never collapses to the number 1;
//   - a member that already is a JSON number ALSO gets a numeric clause, so an
//     undeclared field whose stored value is a number still matches.
func TestESSetMembersKeepDeclaredType(t *testing.T) {
	tr := NewMetaFilterTranslator()

	shouldTerms := func(t *testing.T, filter *TranslatedFilter) []map[string]interface{} {
		t.Helper()
		return filter.Must[0]["bool"].(map[string]interface{})["should"].([]map[string]interface{})
	}
	keywordValue := func(t *testing.T, clause map[string]interface{}) interface{} {
		t.Helper()
		return clause["term"].(map[string]interface{})["meta_fields.code.keyword"].(map[string]interface{})["value"]
	}

	stringFilter, err := tr.Translate(map[string]interface{}{
		"key": "code", "op": "in", "value": []interface{}{"01"}, "field_type": "string",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := keywordValue(t, shouldTerms(t, stringFilter)[0]); got != "01" {
		t.Fatalf("declared string field in [\"01\"] term = %v, want \"01\"", got)
	}

	unknownFilter, err := tr.Translate(map[string]interface{}{
		"key": "code", "op": "in", "value": []interface{}{"01"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := keywordValue(t, shouldTerms(t, unknownFilter)[0]); got != "01" {
		t.Fatalf("unknown field in [\"01\"] term = %v, want \"01\"", got)
	}

	numberFilter, err := tr.Translate(map[string]interface{}{
		"key": "code", "op": "in", "value": []interface{}{"01"}, "field_type": "number",
	})
	if err != nil {
		t.Fatal(err)
	}
	terms := numberFilter.Must[0]["terms"].(map[string]interface{})
	if got, want := terms["meta_fields.code"], []interface{}{int64(1)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("declared number field in [\"01\"] terms = %v, want %v", got, want)
	}

	// A declared string field storing "1" must still match a numeric 1: the
	// in-memory key stringifies both sides, so the string clause is required
	// and the numeric clause only widens to numeric storage.
	stringFieldNumberMember, err := tr.Translate(map[string]interface{}{
		"key": "code", "op": "in", "value": []interface{}{1}, "field_type": "string",
	})
	if err != nil {
		t.Fatal(err)
	}
	clauses := shouldTerms(t, stringFieldNumberMember)
	if len(clauses) != 2 {
		t.Fatalf("declared string field in [1] clauses = %d, want the string and numeric clauses", len(clauses))
	}
	if got := keywordValue(t, clauses[0]); got != "1" {
		t.Fatalf("declared string field in [1] string term = %v, want \"1\"", got)
	}

	// An undeclared field may store the value as a number, which only the
	// numeric clause can match.
	numericMember, err := tr.Translate(map[string]interface{}{
		"key": "code", "op": "in", "value": []interface{}{2024},
	})
	if err != nil {
		t.Fatal(err)
	}
	numericClauses := shouldTerms(t, numericMember)
	if len(numericClauses) != 2 {
		t.Fatalf("numeric member clauses = %d, want the string and numeric clauses", len(numericClauses))
	}
	term := numericClauses[1]["term"].(map[string]interface{})
	if got, want := term["meta_fields.code"], 2024; got != want {
		t.Fatalf("numeric member numeric term = %v, want %v", got, want)
	}
}

func TestESContainsNumericListMatchesNumericAndStringMembers(t *testing.T) {
	tr := NewMetaFilterTranslator()

	stringList, err := tr.Translate(map[string]interface{}{
		"key": "tags", "op": "contains", "value": "oo", "field_type": "list",
	})
	if err != nil {
		t.Fatal(err)
	}
	wildcardClause := stringList.Must[0]["wildcard"].(map[string]interface{})["meta_fields.tags.keyword"].(map[string]interface{})
	if got, want := wildcardClause["value"], "*oo*"; got != want {
		t.Fatalf("string list contains = %v, want %v", got, want)
	}

	// A canonical numeric needle offers both shapes: the array may be mapped as
	// a number (no .keyword subfield) or as text + keyword, depending on what was
	// written first, and only one of the two paths exists on a given document.
	numericList, err := tr.Translate(map[string]interface{}{
		"key": "scores", "op": "contains", "value": "111", "field_type": "list",
	})
	if err != nil {
		t.Fatal(err)
	}
	should := numericList.Must[0]["bool"].(map[string]interface{})["should"].([]map[string]interface{})
	if len(should) != 2 {
		t.Fatalf("numeric list contains should clauses = %d, want the string and numeric terms", len(should))
	}
	keyword := should[0]["term"].(map[string]interface{})["meta_fields.scores.keyword"].(map[string]interface{})
	if got := keyword["value"]; got != "111" {
		t.Fatalf("keyword term = %v, want 111", got)
	}
	if got := should[1]["term"].(map[string]interface{})["meta_fields.scores"]; got != int64(111) {
		t.Fatalf("numeric term = %v, want 111", got)
	}

	// A leading zero is not how the number prints, so the needle stays on the
	// keyword path: "01" must not match the member 1.
	leadingZero, err := tr.Translate(map[string]interface{}{
		"key": "scores", "op": "contains", "value": "01", "field_type": "list",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := leadingZero.Must[0]["bool"]; ok {
		t.Fatalf("leading-zero needle must not emit a numeric term, got %v", leadingZero.Must[0])
	}
	leadingTerm := leadingZero.Must[0]["term"].(map[string]interface{})["meta_fields.scores.keyword"].(map[string]interface{})
	if got := leadingTerm["value"]; got != "01" {
		t.Fatalf("leading-zero keyword term = %v, want 01", got)
	}

	notContains, err := tr.Translate(map[string]interface{}{
		"key": "scores", "op": "not contains", "value": "111", "field_type": "list",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := notContains.MustNot[0]["bool"]; !ok {
		t.Fatalf("not contains must negate the same clause, got %v", notContains.MustNot[0])
	}
}

func TestExtractDocIDsDistinguishesEmptyFromUnusable(t *testing.T) {
	empty := map[string]interface{}{
		"hits": map[string]interface{}{
			"total": map[string]interface{}{"value": float64(0)},
			"hits":  []interface{}{},
		},
	}
	got := ExtractDocIDs(empty)
	if got == nil {
		t.Fatal("well-formed zero-hit response = nil, want non-nil empty slice")
	}
	if len(got) != 0 {
		t.Fatalf("well-formed zero-hit response = %v, want empty slice", got)
	}

	for name, resp := range map[string]map[string]interface{}{
		"missing hits":           {},
		"missing hits array":     {"hits": map[string]interface{}{}},
		"hits array wrong type":  {"hits": map[string]interface{}{"hits": "nope"}},
		"nonempty unusable hits": {"hits": map[string]interface{}{"hits": []interface{}{nil, map[string]interface{}{"_source": map[string]interface{}{"other": "not an ID"}}}}},
	} {
		if got := ExtractDocIDs(resp); got != nil {
			t.Errorf("%s: ExtractDocIDs = %v, want nil for an unusable response", name, got)
		}
	}
}

// A membership that names no value is not a membership. The in-memory filter
// reads it as matching no document; a clause built from no members would
// exclude nothing under "not in", and excluding nothing selects every document
// that has the field - the widest possible answer to a filter that asked for
// the narrowest.
func TestTranslateMembershipThatNamesNoValueIsRefused(t *testing.T) {
	for _, op := range []string{"in", "not in"} {
		for _, value := range []string{" , ", ",", " ,, "} {
			t.Run(op+" "+value, func(t *testing.T) {
				got, err := NewMetaFilterTranslator().Translate(map[string]interface{}{"key": "author", "op": op, "value": value})
				if err == nil {
					t.Fatalf("Translate error = nil, want the value refused; built %#v / %#v", got.Must, got.MustNot)
				}
			})
		}
	}
}

// A membership on a date field whose members are not all instants is declined
// whole. Answering for the members the index can compare would report a
// partial result as definitive: the index refused the other members when the
// documents were written, so no clause here can name them, while the
// in-memory filter compares the stored metadata as text and still can.
func TestTranslateInOnDateTypedFieldDeclinesAMixedList(t *testing.T) {
	for _, value := range []interface{}{
		"2026-04-23, n/a",
		"2026-04-23, 2026-02-30",
		[]interface{}{"2026-04-23", 1700000000},
	} {
		t.Run(fmt.Sprint(value), func(t *testing.T) {
			_, err := NewMetaFilterTranslator(dateTypedField).Translate(map[string]interface{}{"key": "date", "op": "in", "value": value})
			if !errors.Is(err, ErrPushdownDeclined) {
				t.Fatalf("Translate error = %v, want ErrPushdownDeclined", err)
			}
		})
	}
}

// A membership whose members the index can all compare is still pushed down:
// the decline above is about the members, not about membership on a date
// field.
func TestTranslateInOnDateTypedFieldKeepsAnAllInstantList(t *testing.T) {
	got, err := NewMetaFilterTranslator(dateTypedField).Translate(map[string]interface{}{
		"key": "date", "op": "in", "value": "2026-04-23, 2026-04-24T10:00:00",
	})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if len(got.Must) != 1 {
		t.Fatalf("Must = %#v, want one clause", got.Must)
	}
}

// A member that is not a scalar has no stored value to match: the metadata
// condition validator refuses it, and the in-memory filter renders it as the
// empty string. A clause built from its Go rendering would select a document
// that happens to store that text, so the condition is refused.
func TestTranslateMembershipWithANonScalarMemberIsRefused(t *testing.T) {
	for name, members := range map[string][]interface{}{
		"a list inside the list": {[]interface{}{"a"}, "b"},
		"an object":              {map[string]interface{}{"a": 1}},
		"a nil member":           {nil, "b"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, op := range []string{"in", "not in"} {
				got, err := NewMetaFilterTranslator().Translate(map[string]interface{}{"key": "author", "op": op, "value": members})
				if err == nil {
					t.Fatalf("%s: Translate error = nil, want the member refused; built %#v / %#v", op, got.Must, got.MustNot)
				}
			}
		})
	}
}
