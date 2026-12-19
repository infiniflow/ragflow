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
	"reflect"
	"strings"
	"testing"
)

// hitsOf builds a search response the way both engines return one: an id, the
// branches the index says matched, and the `_source` fields the query asked
// for. Measured identical on Elasticsearch 8.11.3 and OpenSearch 2.19.1.
func hitsOf(t *testing.T, hits ...string) map[string]interface{} {
	t.Helper()
	var response map[string]interface{}
	body := `{"hits":{"total":{"value":1,"relation":"eq"},"hits":[` + strings.Join(hits, ",") + `]}}`
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatalf("hitsOf: %v", err)
	}
	return response
}

func hit(id string, matched []string, storedDate interface{}) string {
	names, _ := json.Marshal(matched)
	source := map[string]interface{}{"id": id}
	if storedDate != nil {
		source["meta_fields"] = map[string]interface{}{"date": storedDate}
	}
	encoded, _ := json.Marshal(source)
	return `{"_id":"` + id + `","matched_queries":` + string(names) + `,"_source":` + string(encoded) + `}`
}

func planFor(t *testing.T, logic string, filters ...map[string]interface{}) *MetaFilterPushdownPlan {
	t.Helper()
	plan, err := PlanPushdown(filters, logic, dateTypedField)
	if err != nil {
		t.Fatalf("PlanPushdown: %v", err)
	}
	return plan
}

func verified(t *testing.T, plan *MetaFilterPushdownPlan, response map[string]interface{}) []string {
	t.Helper()
	got, err := plan.VerifiedDocIDs(response)
	if err != nil {
		t.Fatalf("VerifiedDocIDs: %v", err)
	}
	return got
}

var dateEqualsCondition = map[string]interface{}{"key": "date", "op": "=", "value": "2026-04-23"}

// A date field indexes an instant, so a range pinned to midnight selects the
// day and that day's midnight timestamp alike - verified live on both engines.
// The in-memory filter this stands in for compares a day only against a stored
// day, so the stored value decides.
func TestVerifiedDocIDsDropsWhatTheDayDoesNotHold(t *testing.T) {
	plan := planFor(t, "and", dateEqualsCondition)
	response := hitsOf(t,
		hit("doc-day", []string{"c0"}, "2026-04-23"),
		hit("doc-midnight", []string{"c0"}, "2026-04-23T00:00:00"),
		hit("doc-zoned", []string{"c0"}, "2026-04-23T00:00:00.000Z"),
		hit("doc-no-value", []string{"c0"}, nil),
		hit("doc-not-a-string", []string{"c0"}, float64(20260423)),
	)
	if got := verified(t, plan, response); !reflect.DeepEqual(got, []string{"doc-day"}) {
		t.Fatalf("doc IDs = %v, want [doc-day]", got)
	}
}

// The push-down must not become a different filter for the sake of one branch:
// a candidate another branch admitted stays, which is why the index names the
// branches instead of us re-deciding the filter in Go.
func TestVerifiedDocIDsKeepsACandidateAnotherBranchAdmitted(t *testing.T) {
	plan := planFor(t, "or", dateEqualsCondition,
		map[string]interface{}{"key": "author", "op": "=", "value": "Luo"})
	response := hitsOf(t,
		hit("doc-author", []string{"c0", "c1"}, "2026-04-23T00:00:00"),
		hit("doc-date-only", []string{"c0"}, "2026-04-23T00:00:00"),
	)
	if got := verified(t, plan, response); !reflect.DeepEqual(got, []string{"doc-author"}) {
		t.Fatalf("doc IDs = %v, want [doc-author]: the author's branch admitted it", got)
	}
}

// Under "and" the index required every branch to match, so every branch has to
// verify: a corrected verdict on one of them fails the whole condition.
func TestVerifiedDocIDsUnderAndNeedsEveryBranch(t *testing.T) {
	plan := planFor(t, "and", dateEqualsCondition,
		map[string]interface{}{"key": "author", "op": "=", "value": "Luo"})
	response := hitsOf(t,
		hit("doc-both", []string{"c0", "c1"}, "2026-04-23"),
		hit("doc-date-only", []string{"c0"}, "2026-04-23"),
	)
	if got := verified(t, plan, response); !reflect.DeepEqual(got, []string{"doc-both"}) {
		t.Fatalf("doc IDs = %v, want [doc-both]", got)
	}
}

// Two date conditions on one field are two branches with two expected days.
// Checking a hit against the wrong branch's day would drop documents the
// filter selected, so each branch carries its own.
func TestVerifiedDocIDsChecksEachBranchAgainstItsOwnDay(t *testing.T) {
	plan := planFor(t, "or", dateEqualsCondition,
		map[string]interface{}{"key": "date", "op": "=", "value": "2026-05-01"})
	response := hitsOf(t,
		hit("doc-april", []string{"c0"}, "2026-04-23"),
		hit("doc-may", []string{"c1"}, "2026-05-01"),
		hit("doc-crossed", []string{"c0"}, "2026-05-01"),
	)
	got := verified(t, plan, response)
	if !reflect.DeepEqual(got, []string{"doc-april", "doc-may"}) {
		t.Fatalf("doc IDs = %v, want [doc-april doc-may]", got)
	}
}

// Membership checks every day it names.
func TestVerifiedDocIDsAcceptsAnyDayOfAMembership(t *testing.T) {
	plan := planFor(t, "and", map[string]interface{}{"key": "date", "op": "in", "value": "2026-04-23,2026-05-01"})
	response := hitsOf(t,
		hit("doc-april", []string{"c0"}, "2026-04-23"),
		hit("doc-may", []string{"c0"}, "2026-05-01"),
		hit("doc-midnight", []string{"c0"}, "2026-05-01T00:00:00"),
	)
	if got := verified(t, plan, response); !reflect.DeepEqual(got, []string{"doc-april", "doc-may"}) {
		t.Fatalf("doc IDs = %v, want both days without the midnight", got)
	}
}

// A hit that does not say which branch admitted it cannot be judged. Reading
// that silence as "none did" would drop documents the filter selected, so the
// whole push-down is declined and the in-memory filter answers.
func TestVerifiedDocIDsDeclinesOnAnUnnamedHit(t *testing.T) {
	plan := planFor(t, "or", dateEqualsCondition)
	response := hitsOf(t, `{"_id":"doc-a","_source":{"id":"doc-a","meta_fields":{"date":"2026-04-23"}}}`)
	if _, err := plan.VerifiedDocIDs(response); !errors.Is(err, errUnnamedHit) {
		t.Fatalf("error = %v, want errUnnamedHit", err)
	}
}

// Nothing to check, nothing to change: the hits are read the way they always
// were, and the query carries no branch names.
func TestAPlanWithoutStoredDatesIsUnchanged(t *testing.T) {
	plan := planFor(t, "and", map[string]interface{}{"key": "author", "op": "=", "value": "Luo"})
	if got := plan.SourceFields(); !reflect.DeepEqual(got, []string{"id"}) {
		t.Errorf("SourceFields = %v, want [id]", got)
	}
	encoded, err := json.Marshal(plan.ToQuery([]string{"kb-1"}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "_name") {
		t.Errorf("a filter that needs no verification names its branches: %s", encoded)
	}
	response := hitsOf(t, `{"_id":"doc-a","_source":{"id":"doc-a"}}`)
	if got := verified(t, plan, response); !reflect.DeepEqual(got, []string{"doc-a"}) {
		t.Errorf("doc IDs = %v, want [doc-a] with no verification", got)
	}
}

// Every field a verdict depends on has to come back, not just the first: one
// filter can compare two different date fields.
func TestSourceFieldsNamesEveryDecisiveField(t *testing.T) {
	kinds := kindsOf(map[string]FieldKind{
		"meta_fields.date":             FieldKindDate,
		"meta_fields.publication_date": FieldKindDate,
	})
	plan, err := PlanPushdown([]map[string]interface{}{
		dateEqualsCondition,
		{"key": "publication_date", "op": "=", "value": "2026-05-01"},
		{"key": "date", "op": "in", "value": "2026-06-01"},
		{"key": "author", "op": "=", "value": "Luo"},
	}, "or", kinds)
	if err != nil {
		t.Fatalf("PlanPushdown: %v", err)
	}
	want := []string{"id", "meta_fields.date", "meta_fields.publication_date"}
	if got := plan.SourceFields(); !reflect.DeepEqual(got, want) {
		t.Fatalf("SourceFields = %v, want %v", got, want)
	}
	encoded, err := json.Marshal(plan.ToQuery([]string{"kb-1"}))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{`"c0"`, `"c1"`, `"c2"`, `"c3"`} {
		if !strings.Contains(string(encoded), name) {
			t.Errorf("branch %s is not named, so its verdict could not be read back: %s", name, encoded)
		}
	}
}

// A metadata field can hold a list, and the index types it from the values
// inside: a field whose members are all ISO days is a date field, so the
// pinned range selects the document and the stored value comes back as a JSON
// array. The in-memory filter flattens that array and compares each member, so
// a day inside it satisfies the condition and the document stays.
func TestVerifiedDocIDsKeepsADayInsideAList(t *testing.T) {
	plan := planFor(t, "and", dateEqualsCondition)
	got := verified(t, plan, hitsOf(t,
		hit("doc-list", []string{"c0"}, []interface{}{"2026-04-23", "2026-05-01"}),
		hit("doc-day", []string{"c0"}, "2026-04-23"),
	))
	if len(got) != 2 {
		t.Fatalf("doc IDs = %v, want the list and the scalar: a list member is a value like any other", got)
	}
}

// Flattening a list is not the same as admitting one: a list none of whose
// members is the day fails the condition exactly as a wrong scalar does.
func TestVerifiedDocIDsDropsAListWithoutTheDay(t *testing.T) {
	plan := planFor(t, "and", dateEqualsCondition)
	got := verified(t, plan, hitsOf(t,
		hit("doc-other-days", []string{"c0"}, []interface{}{"2026-04-24", "2026-05-01"}),
		hit("doc-midnight-in-a-list", []string{"c0"}, []interface{}{"2026-04-23T00:00:00", 42}),
		hit("doc-empty-list", []string{"c0"}, []interface{}{}),
	))
	if len(got) != 0 {
		t.Fatalf("doc IDs = %v, want none: no member of any of those lists is the day", got)
	}
}

// A shape the in-memory filter cannot read contributes nothing to either side.
// Reading an object as a match would return a document that filter drops.
func TestVerifiedDocIDsDropsAStoredShapeTheFilterCannotRead(t *testing.T) {
	plan := planFor(t, "and", dateEqualsCondition)
	got := verified(t, plan, hitsOf(t,
		hit("doc-object", []string{"c0"}, map[string]interface{}{"inner": "2026-04-23"}),
		hit("doc-nested-list", []string{"c0"}, []interface{}{[]interface{}{"2026-04-23"}}),
	))
	if len(got) != 0 {
		t.Fatalf("doc IDs = %v, want none: neither shape is a value the in-memory filter compares", got)
	}
}

// Membership names every one of its members, not only the ones that pin a
// range. A document storing this day's midnight is selected by the day's range
// and named by the timestamp member, and the in-memory filter keeps it for
// that member, so the branch is satisfied.
func TestVerifiedDocIDsKeepsAMemberThatIsNotADay(t *testing.T) {
	plan := planFor(t, "and", map[string]interface{}{
		"key": "date", "op": "in", "value": []interface{}{"2026-04-23", "2026-04-23T00:00:00"},
	})
	got := verified(t, plan, hitsOf(t,
		hit("doc-midnight", []string{"c0"}, "2026-04-23T00:00:00"),
		hit("doc-day", []string{"c0"}, "2026-04-23"),
		hit("doc-afternoon", []string{"c0"}, "2026-04-23T15:00:00"),
	))
	if len(got) != 2 {
		t.Fatalf("doc IDs = %v, want the day and the midnight the membership names, not the afternoon", got)
	}
}

// A verification that drops every candidate still answers the question: the
// query ran, each hit was weighed against its stored value, and no document
// holds the day. An empty slice says so; nil would send the caller back to
// scan the whole metadata set for a filter already answered.
func TestVerifiedDocIDsEmptiedByTheCheckIsDefinitive(t *testing.T) {
	plan, err := PlanPushdown([]map[string]interface{}{
		{"key": "date", "op": "=", "value": "2026-04-23"},
	}, "and", dateTypedField)
	if err != nil {
		t.Fatalf("PlanPushdown: %v", err)
	}
	response := map[string]interface{}{"hits": map[string]interface{}{"hits": []interface{}{
		map[string]interface{}{
			"_id":             "doc-midnight",
			"matched_queries": []interface{}{"c0"},
			"_source":         map[string]interface{}{"meta_fields": map[string]interface{}{"date": "2026-04-23T00:00:00"}},
		},
	}}}
	docIDs, err := plan.VerifiedDocIDs(response)
	if err != nil {
		t.Fatalf("VerifiedDocIDs: %v", err)
	}
	if docIDs == nil {
		t.Fatal("doc IDs = nil, want an empty slice: the check emptied a result it could judge")
	}
	if len(docIDs) != 0 {
		t.Fatalf("doc IDs = %v, want none: the stored instant is not the stored day", docIDs)
	}
}

// A response whose shape cannot be read is not an empty result. Either way the
// caller falls back, but it has to be told why, so the two never collapse into
// the same answer.
func TestVerifiedDocIDsRefusesAnUnusableResponse(t *testing.T) {
	for name, response := range map[string]map[string]interface{}{
		"no hits root":    {},
		"hits not a list": {"hits": map[string]interface{}{"hits": "none"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, withCheck := range []bool{true, false} {
				conditions := []map[string]interface{}{{"key": "author", "op": "=", "value": "alice"}}
				if withCheck {
					conditions = []map[string]interface{}{{"key": "date", "op": "=", "value": "2026-04-23"}}
				}
				plan, err := PlanPushdown(conditions, "and", dateTypedField)
				if err != nil {
					t.Fatalf("PlanPushdown: %v", err)
				}
				docIDs, err := plan.VerifiedDocIDs(response)
				if err == nil {
					t.Fatalf("stored check %v: VerifiedDocIDs error = nil, want the response refused", withCheck)
				}
				if docIDs != nil {
					t.Fatalf("stored check %v: doc IDs = %v, want nil with the error", withCheck, docIDs)
				}
			}
		})
	}
}
