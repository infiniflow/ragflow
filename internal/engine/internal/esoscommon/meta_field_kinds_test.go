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

package esoscommon

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"ragflow/internal/engine/metafilter"
)

func mappingOf(t *testing.T, indexName, properties string) map[string]interface{} {
	t.Helper()
	var mapping map[string]interface{}
	body := `{"` + indexName + `":{"mappings":{"properties":{"meta_fields":{"properties":` + properties + `}}}}}`
	if err := json.Unmarshal([]byte(body), &mapping); err != nil {
		t.Fatal(err)
	}
	return mapping
}

// TestParseFieldKindsReadsTheTypesItCanUse pins the dotted paths the clause
// builders ask about, and that a multi-field is not one of them: `.keyword` is
// their own fallback, not an answer about the field.
func TestParseFieldKindsReadsTheTypesItCanUse(t *testing.T) {
	mapping := mappingOf(t, "ragflow_doc_meta_a", `{
		"author":{"type":"text","fields":{"keyword":{"type":"keyword"}}},
		"date":{"type":"date"},
		"work_experience_years":{"type":"double"},
		"highest_degree_level":{"type":"integer"},
		"published":{"type":"boolean"},
		"source":{"properties":{"name":{"type":"keyword"}}}
	}`)

	kinds := ParseFieldKinds(mapping)
	for path, want := range map[string]metafilter.FieldKind{
		"meta_fields.author":                metafilter.FieldKindText,
		"meta_fields.date":                  metafilter.FieldKindDate,
		"meta_fields.work_experience_years": metafilter.FieldKindNumber,
		"meta_fields.highest_degree_level":  metafilter.FieldKindNumber,
		"meta_fields.published":             metafilter.FieldKindUnknown,
		"meta_fields.source.name":           metafilter.FieldKindText,
	} {
		if got := kinds[path]; got != want {
			t.Errorf("%s = %v, want %v", path, got, want)
		}
	}
	if _, reported := kinds["meta_fields.author.keyword"]; reported {
		t.Error("a multi-field is not a field the clause builders choose by")
	}
}

// TestResolverUnknownWhenTenantIndicesDisagree: one query serves every tenant
// index in scope, so a field they type differently has no clause that is right
// for all of them. A field only some of them map is not a disagreement - a
// clause on a field an index does not map matches nothing there, which is what
// having no value for it means - and a field none of them map is absent, which
// is an answer: no document holds one.
func TestResolverUnknownWhenTenantIndicesDisagree(t *testing.T) {
	mappings := map[string]map[string]interface{}{
		"a": mappingOf(t, "a", `{"date":{"type":"date"},"shared":{"type":"keyword"}}`),
		"b": mappingOf(t, "b", `{"date":{"type":"text"},"shared":{"type":"keyword"},"extra":{"type":"date"}}`),
	}
	fetch := func(_ context.Context, indexName string) (map[string]interface{}, error) {
		return mappings[indexName], nil
	}

	kinds := &MetaFieldKinds{}
	resolve, err := kinds.Resolver(context.Background(), []string{"a", "b"}, fetch, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := resolve("meta_fields.date"); got != metafilter.FieldKindUnknown {
		t.Errorf("conflicting date = %v, want unknown", got)
	}
	if got := resolve("meta_fields.shared"); got != metafilter.FieldKindText {
		t.Errorf("agreed field = %v, want text", got)
	}
	if got := resolve("meta_fields.extra"); got != metafilter.FieldKindDate {
		t.Errorf("field only one index has = %v, want date", got)
	}
	if got := resolve("meta_fields.absent"); got != metafilter.FieldKindAbsent {
		t.Errorf("field nobody has = %v, want absent", got)
	}
}

// TestResolverReadsEachIndexOnce: the mapping is read per index, not per
// search, so a filter does not cost a round trip it can reuse.
func TestResolverReadsEachIndexOnce(t *testing.T) {
	reads := map[string]int{}
	fetch := func(_ context.Context, indexName string) (map[string]interface{}, error) {
		reads[indexName]++
		return mappingOf(t, indexName, `{"date":{"type":"date"}}`), nil
	}

	kinds := &MetaFieldKinds{}
	for range 3 {
		resolve, err := kinds.Resolver(context.Background(), []string{"a"}, fetch, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := resolve("meta_fields.date"); got != metafilter.FieldKindDate {
			t.Fatalf("date = %v, want date", got)
		}
	}
	if reads["a"] != 1 {
		t.Fatalf("read the mapping %d times, want once", reads["a"])
	}
}

// TestResolverFailsWhenAMappingIsUnreadable: no resolver rather than a silent
// "unknown everywhere", so the caller can decline the push-down instead of
// querying on a guess.
func TestResolverFailsWhenAMappingIsUnreadable(t *testing.T) {
	fetch := func(_ context.Context, indexName string) (map[string]interface{}, error) {
		if indexName == "b" {
			return nil, errors.New("mapping unavailable")
		}
		return mappingOf(t, indexName, `{"date":{"type":"date"}}`), nil
	}

	kinds := &MetaFieldKinds{}
	resolve, err := kinds.Resolver(context.Background(), []string{"a", "b"}, fetch, nil)
	if err == nil {
		t.Fatal("expected the unreadable mapping to be reported")
	}
	if resolve != nil {
		t.Fatal("a resolver that answers unknown everywhere hides the failure")
	}
}
