//go:build integration

package elasticsearch

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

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

	const dateTenant, textTenant = "t-pd-date", "t-pd-text"
	db := pushdownIntegrationDB(t)
	for _, tenant := range []string{dateTenant, textTenant} {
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

	t.Run("a field no index holds matches nothing", func(t *testing.T) {
		// The clause is built and the search runs - the field is absent, not
		// of an unknown type - and it matches nothing. Zero hits are returned
		// as nil today, so the caller still filters in memory and also finds
		// nothing; the issue is #23514 and it is not this change's to fix.
		if got := pushdown([]string{"kb-date"}, []map[string]interface{}{
			{"key": "publication_date", "op": "=", "value": "2026-04-23"},
		}, "and"); len(got) != 0 {
			t.Errorf("doc IDs = %v, want nothing", got)
		}
	})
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
	} {
		if err := db.Create(kb).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}
