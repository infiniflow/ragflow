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

package elasticsearch

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func TestMetadataPushdownSearchesAllTenantIndices(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	status := string(entity.StatusValid)
	kbs := []entity.Knowledgebase{
		{ID: "kb-a", TenantID: "a", Status: &status},
		{ID: "kb-b", TenantID: "a", Status: &status},
		{ID: "kb-c", TenantID: "b", Status: &status},
	}
	if err := db.Create(&kbs).Error; err != nil {
		t.Fatal(err)
	}
	conditions := []map[string]interface{}{{"key": "author", "op": "=", "value": "Alice"}}
	for _, tc := range []struct {
		name         string
		missingIndex bool
		missingKB    bool
		total        int
	}{
		{name: "both tenants", total: 2},
		{name: "overflow falls back", total: metaPushdownMaxSize + 1},
		{name: "missing index falls back", missingIndex: true},
		{name: "missing dataset is skipped", missingKB: true, total: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			searches := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Elastic-Product", "Elasticsearch")
				if r.Method == http.MethodHead {
					if tc.missingIndex && r.URL.Path == "/ragflow_doc_meta_b" {
						w.WriteHeader(http.StatusNotFound)
					}
					return
				}
				if serveMetaMapping(w, r) {
					return
				}
				searches++
				if r.URL.Path != "/ragflow_doc_meta_a,ragflow_doc_meta_b/_search" {
					t.Errorf("search path = %s, want both tenant indices once", r.URL.Path)
				}
				if r.URL.Query().Get("allow_partial_search_results") != "false" {
					t.Error("partial tenant search results must trigger fallback")
				}
				fmt.Fprintf(w, `{"hits":{"total":{"value":%d,"relation":"eq"},"hits":[{"_id":"doc-a"},{"_id":"doc-b"}]}}`, tc.total)
			}))
			defer srv.Close()
			kbIDs := []string{"kb-a", "kb-b", "kb-c", "kb-a"}
			if tc.missingKB {
				kbIDs = append(kbIDs, "missing")
			}
			got := newTestEngine(t, srv.URL).FilterDocIdsByMetaPushdown(t.Context(), db, kbIDs, conditions, "and")
			if tc.missingIndex || tc.total > metaPushdownMaxSize {
				if got != nil {
					t.Fatalf("partial result = %v, want fallback", got)
				}
			} else if !reflect.DeepEqual(got, []string{"doc-a", "doc-b"}) {
				t.Fatalf("doc IDs = %v, want both tenants' documents", got)
			}
			if tc.missingIndex && searches != 0 {
				t.Fatal("searched despite incomplete tenant scope")
			}
		})
	}
}

// TestMetadataPushdownEmptyResultIsDefinitive guards the three-way return
// contract of FilterDocIdsByMetaPushdown: a query that ran successfully and
// matched nothing must return a non-nil empty slice, not nil. nil is reserved
// for "push-down not viable", so returning it here makes callers repeat the
// whole metadata scan in memory for every legitimate zero-match filter.
func TestMetadataPushdownEmptyResultIsDefinitive(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	status := string(entity.StatusValid)
	if err := db.Create(&entity.Knowledgebase{ID: "kb-a", TenantID: "a", Status: &status}).Error; err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if r.Method == http.MethodHead {
			return
		}
		fmt.Fprint(w, `{"hits":{"total":{"value":0,"relation":"eq"},"hits":[]}}`)
	}))
	defer srv.Close()

	conditions := []map[string]interface{}{{"key": "author", "op": "=", "value": "Nobody"}}
	got := newTestEngine(t, srv.URL).FilterDocIdsByMetaPushdown(t.Context(), db, []string{"kb-a"}, conditions, "and")
	if got == nil {
		t.Fatal("empty push-down result = nil, want non-nil empty slice so callers treat it as definitive")
	}
	if len(got) != 0 {
		t.Fatalf("empty push-down result = %v, want empty slice", got)
	}
}

// metaMapping is the shape the doc-metadata index reports: meta_fields is
// dynamic, so each field's type is whatever its first value made it. The two
// typed fields are the ones conf/doc_meta_es_mapping.json pins, and `date` is
// what dynamic date detection produces for a field whose first value was a day.
const metaMapping = `{"%s":{"mappings":{"properties":{"meta_fields":{"properties":{` +
	`"author":{"type":"text","fields":{"keyword":{"type":"keyword","ignore_above":256}}},` +
	`"date":{"type":"date"},` +
	`"work_experience_years":{"type":"double"}}}}}}}`

// serveMetaMapping answers a mapping read for one index. A handler that does
// not call it leaves the push-down unable to tell a date field from a double,
// which is the point of reading the mapping at all.
func serveMetaMapping(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/_mapping") {
		return false
	}
	index := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/_mapping")
	fmt.Fprintf(w, metaMapping, index)
	return true
}

// findClause walks a query body for a clause of one kind on one field, so a
// test can say where an operand landed without restating the whole bool tree.
func findClause(node interface{}, kind, fieldPath string) (interface{}, bool) {
	switch typed := node.(type) {
	case map[string]interface{}:
		if clause, ok := typed[kind].(map[string]interface{}); ok {
			if value, ok := clause[fieldPath]; ok {
				return value, true
			}
		}
		for _, child := range typed {
			if value, ok := findClause(child, kind, fieldPath); ok {
				return value, true
			}
		}
	case []interface{}:
		for _, child := range typed {
			if value, ok := findClause(child, kind, fieldPath); ok {
				return value, true
			}
		}
	}
	return nil, false
}

// pushdownQuery runs the push-down against a server that reports the mapping
// and returns the query body it received.
func pushdownQuery(t *testing.T, conditions []map[string]interface{}, logic string) map[string]interface{} {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	status := string(entity.StatusValid)
	if err := db.Create(&entity.Knowledgebase{ID: "kb-a", TenantID: "a", Status: &status}).Error; err != nil {
		t.Fatal(err)
	}

	var query map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if r.Method == http.MethodHead || serveMetaMapping(w, r) {
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read search body: %v", err)
			return
		}
		if err := json.Unmarshal(body, &query); err != nil {
			t.Errorf("decode search body: %v", err)
		}
		// One hit, because a push-down that matches nothing returns nil, which
		// the caller reads as "not viable" - so an empty answer here could not
		// tell a query that ran from one that never left.
		// A real cluster names the branches that matched a hit and returns the
		// fields `_source` asked for; measured identical on Elasticsearch
		// 8.11 and OpenSearch 2.19, and the push-down declines without them.
		fmt.Fprint(w, `{"hits":{"total":{"value":1,"relation":"eq"},"hits":[{"_id":"doc-a",`+
			`"matched_queries":["c0"],"_source":{"id":"doc-a","meta_fields":{"date":"2026-04-23"}}}]}}`)
	}))
	defer srv.Close()

	if got := newTestEngine(t, srv.URL).FilterDocIdsByMetaPushdown(t.Context(), db, []string{"kb-a"}, conditions, logic); got == nil {
		t.Fatal("push-down declined; it cannot have sent a query")
	}
	if query == nil {
		t.Fatal("no query reached the server")
	}
	return query
}

// TestMetadataPushdownReadsTheMappingBeforeBuildingClauses is the engine half
// of the rule the clause builders follow: Elasticsearch picks a field's parser
// from the mapping, so the mapping decides the clause. A day sent to the double
// the shipped mapping declares for work_experience_years does not fail that one
// condition, it has the whole request rejected - and with
// allow_partial_search_results=false the push-down then returns nothing and the
// caller falls back to a filter over a read capped at 10.000 rows per tenant,
// where the other branch of an OR can lose matches it had in the index.
func TestMetadataPushdownReadsTheMappingBeforeBuildingClauses(t *testing.T) {
	t.Run("date field compares the day as an instant", func(t *testing.T) {
		query := pushdownQuery(t, []map[string]interface{}{{"key": "date", "op": "=", "value": "2026-04-23"}}, "and")
		bounds, ok := findClause(query, "range", "meta_fields.date")
		if !ok {
			t.Fatalf("no range on the date field: %v", query)
		}
		want := map[string]interface{}{
			"gte":    "2026-04-23T00:00:00.000",
			"lte":    "2026-04-23T00:00:00.000",
			"format": "strict_date_optional_time",
		}
		if !reflect.DeepEqual(bounds, want) {
			t.Fatalf("date bounds = %#v, want %#v", bounds, want)
		}
		if _, onField := findClause(query, "term", "meta_fields.date"); onField {
			t.Fatalf("a term on a date field is a whole-day range: %v", query)
		}
	})

	// A comparison is left out: its operand goes to the field whatever the
	// mapping says, so a day on a numeric comparison still loses the request.
	// That defect is not this change's to fix.
	t.Run("numeric field never receives the day", func(t *testing.T) {
		for _, op := range []string{"=", "in"} {
			t.Run(op, func(t *testing.T) {
				query := pushdownQuery(t, []map[string]interface{}{
					{"key": "work_experience_years", "op": op, "value": "2026-04-23"},
				}, "and")
				for _, kind := range []string{"term", "range", "terms"} {
					if _, onField := findClause(query, kind, "meta_fields.work_experience_years"); onField {
						t.Fatalf("%s clause reaches the double: %v", kind, query)
					}
				}
			})
		}
	})

	// The OR is where a rejected request costs the most: the branch that would
	// have matched in the index goes down with it.
	t.Run("or keeps both branches", func(t *testing.T) {
		query := pushdownQuery(t, []map[string]interface{}{
			{"key": "work_experience_years", "op": "=", "value": "2026-04-23"},
			{"key": "author", "op": "=", "value": "Alice"},
		}, "or")
		if _, onField := findClause(query, "term", "meta_fields.work_experience_years"); onField {
			t.Fatalf("the day reaches the double and takes the other branch down with it: %v", query)
		}
		if _, ok := findClause(query, "term", "meta_fields.author.keyword"); !ok {
			t.Fatalf("the other branch is missing: %v", query)
		}
		if _, ok := findClause(query, "term", "meta_fields.work_experience_years.keyword"); !ok {
			t.Fatalf("the numeric branch must still be asked for, on a sub-field that cannot be rejected: %v", query)
		}
	})
}

// TestMetadataPushdownDeclinesWithoutTheMapping: a clause built without knowing
// the field is a guess, and both ways of guessing wrong are worse than being
// slow - one loses the request, the other silently loses documents. The
// in-memory fallback is capped but right.
func TestMetadataPushdownDeclinesWithoutTheMapping(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	status := string(entity.StatusValid)
	if err := db.Create(&entity.Knowledgebase{ID: "kb-a", TenantID: "a", Status: &status}).Error; err != nil {
		t.Fatal(err)
	}

	searches := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if r.Method == http.MethodHead {
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/_mapping") {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":{"reason":"mapping unavailable"}}`)
			return
		}
		searches++
		fmt.Fprint(w, `{"hits":{"total":{"value":0,"relation":"eq"},"hits":[]}}`)
	}))
	defer srv.Close()

	conditions := []map[string]interface{}{{"key": "date", "op": "=", "value": "2026-04-23"}}
	if got := newTestEngine(t, srv.URL).FilterDocIdsByMetaPushdown(t.Context(), db, []string{"kb-a"}, conditions, "and"); got != nil {
		t.Fatalf("doc IDs = %v, want the fallback", got)
	}
	if searches != 0 {
		t.Fatalf("searched %d times without the mapping", searches)
	}
}

// kbOnlyDB is the one knowledge base the push-down tests resolve to tenant "a".
func kbOnlyDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	status := string(entity.StatusValid)
	if err := db.Create(&entity.Knowledgebase{ID: "kb-a", TenantID: "a", Status: &status}).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

// TestMetadataPushdownKeepsAnOrdinaryFilterWithoutTheMapping is the other half
// of the rule. Only a clause whose answer depends on the field's type needs the
// mapping; `author = "Alice"` is translated the same way whatever the mapping
// says. Requiring it for every filter would make a mapping the cluster cannot
// serve - or has not served yet - demote an ordinary filter to a read capped at
// 10.000 rows per tenant, which can lose Alice's document outright.
func TestMetadataPushdownKeepsAnOrdinaryFilterWithoutTheMapping(t *testing.T) {
	db := kbOnlyDB(t)
	mappings, searches := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if r.Method == http.MethodHead {
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/_mapping") {
			mappings++
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":{"reason":"mapping unavailable"}}`)
			return
		}
		searches++
		fmt.Fprint(w, `{"hits":{"total":{"value":1,"relation":"eq"},"hits":[{"_id":"doc-a",`+
			`"matched_queries":["c0"],"_source":{"id":"doc-a","meta_fields":{"date":"2026-04-23"}}}]}}`)
	}))
	defer srv.Close()

	conditions := []map[string]interface{}{{"key": "author", "op": "=", "value": "Alice"}}
	got := newTestEngine(t, srv.URL).FilterDocIdsByMetaPushdown(t.Context(), db, []string{"kb-a"}, conditions, "and")
	if len(got) != 1 || got[0] != "doc-a" {
		t.Fatalf("doc IDs = %v, want the push-down's own answer", got)
	}
	if searches != 1 {
		t.Fatalf("searched %d times, want once", searches)
	}
	if mappings != 0 {
		t.Fatalf("read the mapping %d times for a filter that does not depend on it", mappings)
	}
}

// TestMetadataPushdownReadsTheMappingAgainForAnAbsentDecisiveField covers the
// window dynamic mapping opens. A field appears when its first value is
// written, so a mapping read before that write calls it absent - and absent is
// a definitive answer, "no document holds one". Cached, that answer would
// outlive the write, and a filter on the field the user has just created would
// come back empty. A field that decides the query and reads absent from the
// cache is therefore read again.
func TestMetadataPushdownReadsTheMappingAgainForAnAbsentDecisiveField(t *testing.T) {
	db := kbOnlyDB(t)
	const withoutTheField = `{"%s":{"mappings":{"properties":{"meta_fields":{"properties":{` +
		`"author":{"type":"text","fields":{"keyword":{"type":"keyword","ignore_above":256}}}}}}}}}`
	mappings := 0
	var query map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if r.Method == http.MethodHead {
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/_mapping") {
			mappings++
			index := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/_mapping")
			// The field is written between the two searches.
			if mappings == 1 {
				fmt.Fprintf(w, withoutTheField, index)
			} else {
				fmt.Fprintf(w, metaMapping, index)
			}
			return
		}
		body, _ := io.ReadAll(r.Body)
		query = nil
		if err := json.Unmarshal(body, &query); err != nil {
			t.Errorf("decode search body: %v", err)
		}
		fmt.Fprint(w, `{"hits":{"total":{"value":1,"relation":"eq"},"hits":[{"_id":"doc-a",`+
			`"matched_queries":["c0"],"_source":{"id":"doc-a","meta_fields":{"date":"2026-04-23"}}}]}}`)
	}))
	defer srv.Close()

	engine := newTestEngine(t, srv.URL)
	conditions := []map[string]interface{}{{"key": "date", "op": "=", "value": "2026-04-23"}}
	if got := engine.FilterDocIdsByMetaPushdown(t.Context(), db, []string{"kb-a"}, conditions, "and"); got == nil {
		t.Fatal("push-down declined on a field the mapping answered for")
	}
	if _, onField := findClause(query, "term", "meta_fields.date.keyword"); !onField {
		t.Fatalf("an absent field is matched as text, not as an instant: %v", query)
	}

	// Same engine, so the first read is cached and the field is now a date.
	if got := engine.FilterDocIdsByMetaPushdown(t.Context(), db, []string{"kb-a"}, conditions, "and"); got == nil {
		t.Fatal("push-down declined after the mapping was read again")
	}
	// Two reads, not three: the first search read the mapping itself, and a
	// read of its own needs no second opinion. Only the second search, served
	// an absent answer by the cache, pays for one.
	if mappings != 2 {
		t.Fatalf("read the mapping %d times, want 2", mappings)
	}
	if _, onField := findClause(query, "range", "meta_fields.date"); !onField {
		t.Fatalf("the field is a date now and the clause still is not a range: %v", query)
	}
}

// TestMetadataPushdownJudgesTheCapBeforeVerifying pins the order of the two
// guards. The cap is about the search: if the index matched more documents than
// one page can carry, the answer is a strict subset of the truth and the caller
// must filter in memory instead. Verification only drops candidates from the
// page we did get, so a truncated result cannot be made definitive by pruning
// it below the cap.
func TestMetadataPushdownJudgesTheCapBeforeVerifying(t *testing.T) {
	db := kbOnlyDB(t)
	// The page is full and the index reports no usable total, which is the
	// case where completeness cannot be proven.
	var hits strings.Builder
	for i := 0; i < metaPushdownMaxSize; i++ {
		if i > 0 {
			hits.WriteString(",")
		}
		// All but one are timestamps verification would drop, which would take
		// the page below the cap if it ran first.
		stored := "2026-04-23T00:00:00"
		if i == 0 {
			stored = "2026-04-23"
		}
		fmt.Fprintf(&hits, `{"_id":"doc-%d","matched_queries":["c0"],"_source":{"id":"doc-%d","meta_fields":{"date":%q}}}`, i, i, stored)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if r.Method == http.MethodHead || serveMetaMapping(w, r) {
			return
		}
		fmt.Fprint(w, `{"hits":{"hits":[`+hits.String()+`]}}`)
	}))
	defer srv.Close()

	conditions := []map[string]interface{}{{"key": "date", "op": "=", "value": "2026-04-23"}}
	if got := newTestEngine(t, srv.URL).FilterDocIdsByMetaPushdown(t.Context(), db, []string{"kb-a"}, conditions, "and"); got != nil {
		t.Fatalf("doc IDs = %d ids, want the fallback: the page was full and the total unknown", len(got))
	}
}

// A result the verification empties is still an answer. The index cannot tell
// a stored day from that day's midnight, so the hit comes back and the stored
// value decides; when nothing survives, the caller must get the empty slice
// that says "no document holds that day" rather than nil, which would send it
// to scan the whole metadata set for a filter already answered.
func TestMetadataPushdownEmptiedByTheStoredValueIsDefinitive(t *testing.T) {
	db := kbOnlyDB(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		if r.Method == http.MethodHead {
			return
		}
		if serveMetaMapping(w, r) {
			return
		}
		fmt.Fprint(w, `{"hits":{"total":{"value":1,"relation":"eq"},"hits":[{"_id":"doc-midnight",`+
			`"matched_queries":["c0"],"_source":{"id":"doc-midnight","meta_fields":{"date":"2026-04-23T00:00:00"}}}]}}`)
	}))
	defer srv.Close()

	conditions := []map[string]interface{}{{"key": "date", "op": "=", "value": "2026-04-23"}}
	got := newTestEngine(t, srv.URL).FilterDocIdsByMetaPushdown(t.Context(), db, []string{"kb-a"}, conditions, "and")
	if got == nil {
		t.Fatal("result emptied by the stored value = nil, want non-nil empty slice so callers treat it as definitive")
	}
	if len(got) != 0 {
		t.Fatalf("result = %v, want empty: the stored instant is not the stored day", got)
	}
}
