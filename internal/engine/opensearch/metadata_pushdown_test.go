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

package opensearch

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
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
			var searches atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					if tc.missingIndex && r.URL.Path == "/ragflow_doc_meta_b" {
						w.WriteHeader(http.StatusNotFound)
					}
					return
				}
				if serveMetaMapping(w, r) {
					return
				}
				searches.Add(1)
				if r.URL.Path != "/ragflow_doc_meta_a,ragflow_doc_meta_b/_search" {
					t.Errorf("search path = %s, want both tenant indices once", r.URL.Path)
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
			if tc.missingIndex && searches.Load() != 0 {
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

// metaMapping is the shape the doc-metadata index reports. Each clause follows
// the field it reads, because OpenSearch picks a field's parser from the
// mapping, so the push-down reads the mapping before it builds a query.
const metaMapping = `{"%s":{"mappings":{"properties":{"meta_fields":{"properties":{` +
	`"author":{"type":"text","fields":{"keyword":{"type":"keyword","ignore_above":256}}},` +
	`"date":{"type":"date"},` +
	`"work_experience_years":{"type":"double"}}}}}}}`

func serveMetaMapping(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/_mapping") {
		return false
	}
	index := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/_mapping")
	fmt.Fprintf(w, metaMapping, index)
	return true
}

// TestMetadataPushdownDeclinesWithoutTheMapping pins the same rule as on the
// Elasticsearch side: without the mapping, a clause is a guess, and a guess
// either loses the request or silently loses documents. The in-memory fallback
// is capped but right.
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

	var searches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/_mapping") {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":{"reason":"mapping unavailable"}}`)
			return
		}
		searches.Add(1)
		fmt.Fprint(w, `{"hits":{"total":{"value":0,"relation":"eq"},"hits":[]}}`)
	}))
	defer srv.Close()

	conditions := []map[string]interface{}{{"key": "date", "op": "=", "value": "2026-04-23"}}
	if got := newTestEngine(t, srv.URL).FilterDocIdsByMetaPushdown(t.Context(), db, []string{"kb-a"}, conditions, "and"); got != nil {
		t.Fatalf("doc IDs = %v, want the fallback", got)
	}
	if n := searches.Load(); n != 0 {
		t.Fatalf("searched %d times without the mapping", n)
	}
}

// TestMetadataPushdownKeepsAnOrdinaryFilterWithoutTheMapping pins the other
// half of the same rule: a filter whose translation does not depend on the
// field's type neither waits for the mapping nor loses the push-down when the
// mapping cannot be read.
func TestMetadataPushdownKeepsAnOrdinaryFilterWithoutTheMapping(t *testing.T) {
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

	var mappings, searches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			return
		}
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/_mapping") {
			mappings.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":{"reason":"mapping unavailable"}}`)
			return
		}
		searches.Add(1)
		fmt.Fprint(w, `{"hits":{"total":{"value":1,"relation":"eq"},"hits":[{"_id":"doc-a",`+
			`"matched_queries":["c0"],"_source":{"id":"doc-a","meta_fields":{"date":"2026-04-23"}}}]}}`)
	}))
	defer srv.Close()

	conditions := []map[string]interface{}{{"key": "author", "op": "=", "value": "Alice"}}
	got := newTestEngine(t, srv.URL).FilterDocIdsByMetaPushdown(t.Context(), db, []string{"kb-a"}, conditions, "and")
	if len(got) != 1 || got[0] != "doc-a" {
		t.Fatalf("doc IDs = %v, want the push-down's own answer", got)
	}
	if n := searches.Load(); n != 1 {
		t.Fatalf("searched %d times, want once", n)
	}
	if n := mappings.Load(); n != 0 {
		t.Fatalf("read the mapping %d times for a filter that does not depend on it", n)
	}
}

// A result the verification empties is still an answer: see the Elasticsearch
// engine's test of the same name. The caller must get the empty slice that
// says "no document holds that day" rather than nil, which would send it to
// scan the whole metadata set for a filter already answered.
func TestMetadataPushdownEmptiedByTheStoredValueIsDefinitive(t *testing.T) {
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
