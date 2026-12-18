//go:build integration

package elasticsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"sort"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/engine/metafilter"
	"ragflow/internal/entity"
)

// Live proof of the rule the unit tests pin against a stub: the mapping is read
// only where it decides the answer, and a decisive field nobody can type
// declines rather than answering wrongly.
//
// The index is created from conf/doc_meta_es_mapping.json, the shipped one, so
// `meta_fields.date` is typed by dynamic detection from the first value written
// to it - which is how a real tenant's index gets its types. Verified here:
// that makes it an indexed `date` property, reported by _mapping under
// properties, not a runtime field.
//
// Run it with a cluster to talk to:
//
//	ES_HOST=http://127.0.0.1:9200 bash build.sh --test \
//	  ./internal/engine/elasticsearch/ -tags integration -run Pushdown -v
//
// A cluster whose disk is above the flood watermark leaves the new indices
// unassigned and every write hangs until it times out; on a throwaway
// container, start it with cluster.routing.allocation.disk.threshold_enabled
// set to false.
func TestMetadataPushdownOnDateFieldsIntegration(t *testing.T) {
	engine, err := NewEngine(t.Context(), getESTestConfig())
	if err != nil {
		t.Skipf("no Elasticsearch to talk to: %v", err)
	}

	const dateTenant, textTenant, listTenant = "t-pd-date", "t-pd-text", "t-pd-list"
	db := pushdownIntegrationDB(t)
	for _, tenant := range []string{dateTenant, textTenant, listTenant} {
		if err := engine.DropMetadataStore(t.Context(), tenant); err != nil {
			t.Fatalf("DropMetadataStore(%s): %v", tenant, err)
		}
		if err := engine.CreateMetadataStore(t.Context(), tenant); err != nil {
			t.Fatalf("CreateMetadataStore(%s): %v", tenant, err)
		}
		t.Cleanup(func() { _ = engine.DropMetadataStore(context.Background(), tenant) })
	}

	// The first value written decides the type: a day in the date tenant, a
	// word in the other, which is how two tenants end up typing one key
	// differently.
	seed := func(tenant, kbID string, rows ...map[string]interface{}) {
		t.Helper()
		docs := make([]map[string]interface{}, 0, len(rows))
		for _, row := range rows {
			docs = append(docs, map[string]interface{}{"id": row["id"], "kb_id": kbID, "meta_fields": row["meta"]})
		}
		if _, err := engine.InsertMetadata(t.Context(), docs, tenant); err != nil {
			t.Fatalf("InsertMetadata(%s): %v", tenant, err)
		}
	}
	seed(dateTenant, "kb-date",
		map[string]interface{}{"id": "doc-day", "meta": map[string]interface{}{"date": "2026-04-23", "author": "Ada"}},
		map[string]interface{}{"id": "doc-midnight", "meta": map[string]interface{}{"date": "2026-04-23T00:00:00", "author": "Ada"}},
		map[string]interface{}{"id": "doc-afternoon", "meta": map[string]interface{}{"date": "2026-04-23T15:00:00", "author": "Ada"}},
		map[string]interface{}{"id": "doc-next-day", "meta": map[string]interface{}{"date": "2026-04-24", "author": "Ada"}},
		map[string]interface{}{"id": "doc-no-date", "meta": map[string]interface{}{"author": "Alice"}},
	)
	seed(textTenant, "kb-text",
		map[string]interface{}{"id": "doc-text-first", "meta": map[string]interface{}{"date": "unknown", "author": "Luo"}},
		map[string]interface{}{"id": "doc-text-day", "meta": map[string]interface{}{"date": "2026-04-23", "author": "Luo"}},
	)
	// A metadata field can hold a list, and the first value written here is
	// one: this index types `date` from an array of ISO days. Its own tenant,
	// so the assertions above keep reading one document each.
	seed(listTenant, "kb-list",
		map[string]interface{}{"id": "doc-list-day", "meta": map[string]interface{}{"date": []interface{}{"2026-06-01", "2026-04-23"}, "author": "Bruno"}},
		map[string]interface{}{"id": "doc-list-other", "meta": map[string]interface{}{"date": []interface{}{"2026-06-02", "2026-06-03"}, "author": "Bruno"}},
		map[string]interface{}{"id": "doc-list-midnight", "meta": map[string]interface{}{"date": []interface{}{"2026-04-23T00:00:00"}, "author": "Bruno"}},
	)

	pushdown := func(kbIDs []string, conditions []map[string]interface{}, logic string) []string {
		got := engine.FilterDocIdsByMetaPushdown(t.Context(), db, kbIDs, conditions, logic)
		sort.Strings(got)
		return got
	}
	equals := []map[string]interface{}{{"key": "date", "op": "=", "value": "2026-04-23"}}

	t.Run("a day is the day, not the instants inside it", func(t *testing.T) {
		// Neither the afternoon nor midnight is the day. The range cannot tell
		// midnight from the day - the index holds both as the same instant -
		// so the stored value decides, and the push-down selects exactly what
		// the in-memory filter would.
		got := pushdown([]string{"kb-date"}, equals, "and")
		if !reflect.DeepEqual(got, []string{"doc-day"}) {
			t.Errorf("doc IDs = %v, want [doc-day]", got)
		}
	})

	t.Run("membership keeps the same unit", func(t *testing.T) {
		got := pushdown([]string{"kb-date"}, []map[string]interface{}{
			{"key": "date", "op": "in", "value": "2026-04-23,2026-05-01"},
		}, "and")
		if !reflect.DeepEqual(got, []string{"doc-day"}) {
			t.Errorf("doc IDs = %v, want [doc-day]", got)
		}
	})

	t.Run("a candidate another branch admitted stays", func(t *testing.T) {
		// doc-midnight is a candidate of the date branch that its stored value
		// does not really satisfy, and the author branch admits it anyway: the
		// correction is to one branch's verdict, not to the filter.
		got := pushdown([]string{"kb-date"}, []map[string]interface{}{
			{"key": "date", "op": "=", "value": "2026-04-24"},
			{"key": "author", "op": "=", "value": "Ada"},
		}, "or")
		if !reflect.DeepEqual(got, []string{"doc-afternoon", "doc-day", "doc-midnight", "doc-next-day"}) {
			t.Errorf("doc IDs = %v, want every document of Ada", got)
		}
	})

	t.Run("a field the tenants type differently declines", func(t *testing.T) {
		// One query serves both indices. A clause right for the date tenant
		// silently returns nothing from the text tenant - measured: the text
		// tenant's own 2026-04-23 is compared as text against the instant and
		// loses - so the push-down declines and the caller's in-memory filter,
		// which reads the stored values, answers for both.
		if got := pushdown([]string{"kb-date", "kb-text"}, equals, "and"); got != nil {
			t.Errorf("doc IDs = %v, want the fallback", got)
		}
	})

	t.Run("an ordinary filter does not depend on the mapping", func(t *testing.T) {
		got := pushdown([]string{"kb-date", "kb-text"}, []map[string]interface{}{
			{"key": "author", "op": "=", "value": "Alice"},
		}, "and")
		if len(got) != 1 || got[0] != "doc-no-date" {
			t.Errorf("doc IDs = %v, want [doc-no-date]: a text clause is right on both indices", got)
		}
	})

	t.Run("a day inside a list is the day", func(t *testing.T) {
		// Three things at once, and all three are measurements: an array of
		// ISO days makes the field a date property (a text one would send the
		// clause to `.keyword`, which matches nothing on this index and would
		// leave this empty), the pinned range selects the document, and the
		// stored array is read member by member the way the in-memory filter
		// reads it.
		got := pushdown([]string{"kb-list"}, equals, "and")
		if !reflect.DeepEqual(got, []string{"doc-list-day"}) {
			t.Errorf("doc IDs = %v, want [doc-list-day]", got)
		}
	})

	t.Run("a membership names the instant it also selects", func(t *testing.T) {
		// The day's range selects the stored midnight as well, and the
		// membership names it: the in-memory filter keeps that document for
		// that member, so the branch is satisfied and it stays.
		got := pushdown([]string{"kb-list"}, []map[string]interface{}{
			{"key": "date", "op": "in", "value": "2026-04-23,2026-04-23T00:00:00"},
		}, "and")
		if !reflect.DeepEqual(got, []string{"doc-list-day", "doc-list-midnight"}) {
			t.Errorf("doc IDs = %v, want the day and the midnight the membership names", got)
		}
	})

	t.Run("a field no index holds matches nothing", func(t *testing.T) {
		// The clause is built and the search runs - the field is absent, not
		// of an unknown type - and it matches nothing. That empty answer is
		// definitive: the query ran and no document holds the field, so the
		// caller is spared a metadata scan that would find nothing either.
		got := pushdown([]string{"kb-date"}, []map[string]interface{}{
			{"key": "publication_date", "op": "=", "value": "2026-04-23"},
		}, "and")
		if got == nil {
			t.Error("doc IDs = nil, want an empty slice: the search ran and answered")
		}
		if len(got) != 0 {
			t.Errorf("doc IDs = %v, want nothing", got)
		}
	})

	t.Run("a day on a field the index typed as text", func(t *testing.T) {
		// The shape a scraped corpus produces: the first document written to
		// the index had no day for the key, so the field was typed from a
		// word and every later ISO day is stored as text. One tenant, no
		// disagreement, nothing exotic - and the day filter still has to find
		// the document.
		//
		// The clause the mapping calls for is an exact term on `.keyword`,
		// which this index does have. The clause built from the operand's
		// shape alone is a term on the field itself, which is analysed: the
		// standard analyser splits 2026-04-23 into its parts, so the whole
		// day is not a term there and the search matches nothing.
		returned := pushdown([]string{"kb-text"}, equals, "and")
		t.Logf("text-typed field, returned IDs = %v", returned)
		if !reflect.DeepEqual(returned, []string{"doc-text-day"}) {
			t.Fatalf("returned IDs = %v, want [doc-text-day]", returned)
		}

		onTheFieldItself := map[string]interface{}{"query": map[string]interface{}{"bool": map[string]interface{}{"filter": []map[string]interface{}{
			{"terms": map[string]interface{}{"kb_id": []string{"kb-text"}}},
			{"term": map[string]interface{}{"meta_fields.date": "2026-04-23"}},
		}}}}
		shapeOnly := searchIDs(t, engine, "ragflow_doc_meta_t-pd-text", onTheFieldItself)
		t.Logf("same day as a term on the analysed field, returned IDs = %v", shapeOnly)
		if len(shapeOnly) != 0 {
			t.Fatalf("the analysed field matched %v: measure again, the premise of this test is wrong", shapeOnly)
		}
	})

	t.Run("the clause built without the mapping finds nothing on the same index", func(t *testing.T) {
		// The whole case for the change, on one index, in one run: what this
		// index answers to the clause built from the operand's shape alone,
		// and what it answers to the clause built from its mapping.
		//
		// A `.keyword` term is what an exact match falls back to. A date
		// property has no such sub-field, so the search is accepted and
		// matches nothing - and an empty answer is now definitive, so the
		// service reports no documents rather than filtering in memory.
		keywordTerm := map[string]interface{}{"query": map[string]interface{}{"bool": map[string]interface{}{"filter": []map[string]interface{}{
			{"terms": map[string]interface{}{"kb_id": []string{"kb-date"}}},
			{"term": map[string]interface{}{"meta_fields.date.keyword": map[string]interface{}{"value": "2026-04-23", "case_insensitive": true}}},
		}}}}
		withoutMapping := searchIDs(t, engine, "ragflow_doc_meta_t-pd-date", keywordTerm)
		t.Logf("clause without the mapping, returned IDs = %v", withoutMapping)
		if len(withoutMapping) != 0 {
			t.Fatalf("the keyword term returned %v: this index does not have that sub-field", withoutMapping)
		}

		// The clause built from the mapping: the day as the instant it names.
		// The index answers with every document stored inside that day, which
		// is more than the condition asks for, so the candidates are the ones
		// the stored value then decides between.
		pinned := map[string]interface{}{"query": map[string]interface{}{"bool": map[string]interface{}{"filter": []map[string]interface{}{
			{"terms": map[string]interface{}{"kb_id": []string{"kb-date"}}},
			{"range": map[string]interface{}{"meta_fields.date": map[string]interface{}{
				"gte": "2026-04-23T00:00:00.000", "lte": "2026-04-23T00:00:00.000", "format": "strict_date_optional_time",
			}}},
		}}}}
		candidates := searchIDs(t, engine, "ragflow_doc_meta_t-pd-date", pinned)
		sort.Strings(candidates)
		t.Logf("clause from the mapping, candidate IDs = %v", candidates)
		if !contains(candidates, "doc-day") || !contains(candidates, "doc-midnight") {
			t.Fatalf("candidate IDs = %v, want the day and the midnight the range cannot tell apart", candidates)
		}

		returned := pushdown([]string{"kb-date"}, equals, "and")
		t.Logf("after the stored value is read, returned IDs = %v", returned)
		if !reflect.DeepEqual(returned, []string{"doc-day"}) {
			t.Fatalf("returned IDs = %v, want [doc-day]", returned)
		}
	})
}

// searchIDs runs one query body against one index and returns the ids it
// matched, so a test can say what the index itself answers rather than what
// the push-down made of it.
func searchIDs(t *testing.T, engine *Engine, indexName string, body map[string]interface{}) []string {
	t.Helper()
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		t.Fatal(err)
	}
	res, err := engine.client.Search(
		engine.client.Search.WithContext(t.Context()),
		engine.client.Search.WithIndex(indexName),
		engine.client.Search.WithBody(&buf),
	)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	defer res.Body.Close()
	if res.IsError() {
		bodyBytes, _ := io.ReadAll(res.Body)
		t.Fatalf("search returned %s: %s", res.Status(), bodyBytes)
	}
	var decoded map[string]interface{}
	if err := json.NewDecoder(res.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	return metafilter.ExtractDocIDs(decoded)
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// pushdownIntegrationDB maps the two knowledge bases to the two tenant indices
// the push-down has to search.
func pushdownIntegrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&entity.Knowledgebase{}); err != nil {
		t.Fatal(err)
	}
	status := string(entity.StatusValid)
	for _, kb := range []*entity.Knowledgebase{
		{ID: "kb-date", TenantID: "t-pd-date", Status: &status},
		{ID: "kb-text", TenantID: "t-pd-text", Status: &status},
		{ID: "kb-list", TenantID: "t-pd-list", Status: &status},
	} {
		if err := db.Create(kb).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}
